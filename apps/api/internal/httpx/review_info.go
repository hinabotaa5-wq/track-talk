package httpx

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/hinata/track-talk/apps/api/internal/cloudinary"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/push"
	"github.com/jackc/pgx/v5"
)

// 補足返却は、動画を確認できるものの相談内容が不明瞭な場合に使う。
const (
	// 依頼者が再提出できる時間。差し戻しから数え、夜間も止めない。
	reviewResubmitWindow = 24 * time.Hour
	// 差し戻しの質問の長さ。「意味が分からない」だけでは差し戻せないよう、短すぎる質問は断る。
	minInfoRequestChars = 15
	maxInfoRequestChars = 1000
)

// 差し戻しの種類。並びは画面に出す順。
var infoReasons = []string{"focus", "scene", "goal", "other"}

// meaningfulRunes は、空白と記号を除いた文字数。「？？？？」のような水増しを数えない。
func meaningfulRunes(s string) int {
	n := 0
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			n++
		}
	}
	return n
}

// infoRequestError は、差し戻しの質問の中身を確かめる。問題がなければ空。
func infoRequestError(body string) string {
	if body == "" {
		return "どこが・何が分からないかを書いてください"
	}
	if utf8.RuneCountInString(body) > maxInfoRequestChars {
		return "1000文字以内で書いてください"
	}
	if meaningfulRunes(body) < minInfoRequestChars {
		return "「意味が分からない」だけでは差し戻せません。どこが・何が分からないかを具体的に書いてください（15文字以上）"
	}
	if looksLikeContact(body) {
		return "URL・メールアドレス・電話番号・SNS の ID など、連絡先らしきものは書けません"
	}
	return ""
}

// coachSeesVideo は、コーチに動画を見せてよいか。動画は引き受けたあとにだけ見せる。
// 引受前に差し戻した依頼は、再提出されて引き受けるまで見せない。
func coachSeesVideo(rr db.ReviewRequest) bool {
	if rr.Status == "offered" || rr.Status == "queued" || rr.Status == "awaiting_payment" {
		return false
	}
	return !(rr.Status == "needs_info" && rr.InfoFromStatus != nil && *rr.InfoFromStatus == "offered")
}

// infoRequestJSON は、依頼に付ける差し戻しの履歴。差し戻していなければ nil。
func infoRequestJSON(rr db.ReviewRequest) map[string]any {
	if rr.InfoRequestedAt == nil {
		return nil
	}
	return map[string]any{
		"body":              rr.InfoRequest,
		"reason":            rr.InfoReason,
		"requested_at":      rr.InfoRequestedAt,
		"from_status":       rr.InfoFromStatus,
		"resubmit_by":       rr.ResubmitBy,
		"original_question": rr.OriginalQuestion,
		"video_replaced":    rr.VideoReplaced,
		"resubmitted_at":    rr.ResubmittedAt,
	}
}

type infoRequestReq struct {
	Body   string  `json:"body"`
	Reason *string `json:"reason"`
}

// requestReviewInfo は、担当のコーチが内容確認のために依頼を1回だけ差し戻す。
func (s *Server) requestReviewInfo(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireApprovedReviewCoach(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	var req infoRequestReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	body := strings.TrimSpace(req.Body)
	healthOutcome := scanHealthTextField("body", &body)
	fields := map[string]string{}
	if e := infoRequestError(body); e != "" {
		fields["body"] = e
	}
	var reason *string
	if req.Reason != nil && *req.Reason != "" {
		if !oneOf(*req.Reason, infoReasons) {
			fields["reason"] = "種類を選び直してください"
		}
		reason = req.Reason
	}
	if len(fields) > 0 {
		FieldError(w, fields)
		return
	}
	now := time.Now()
	resubmitBy := now.Add(reviewResubmitWindow)
	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	defer tx.Rollback(r.Context())
	q := s.q.WithTx(tx)
	current, err := q.GetReviewRequest(r.Context(), id)
	if err == nil && (current.CoachID == nil || *current.CoachID != p.ID) {
		err = pgx.ErrNoRows
	}
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "not_found", "依頼が見つかりません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	if current.InfoRequestedAt != nil {
		Error(w, http.StatusConflict, "info_already_requested", "この依頼はもう差し戻しています。差し戻しは1回だけです")
		return
	}
	rr, err := q.RequestReviewInfo(r.Context(), db.RequestReviewInfoParams{Body: body, Reason: reason, ResubmitBy: resubmitBy, ID: id, CoachID: p.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusConflict, "conflict", "この依頼はいま差し戻せません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	var detection *db.HealthDetection
	if healthOutcome.detected() {
		if _, err := quarantineHealthText(r.Context(), q, "clarification", rr.ID.String(), rr.ID.String(), p.ID, healthOutcome, time.Now()); err != nil {
			MapDBError(w, err)
			return
		}
		if detection, err = recordHealthDetection(r.Context(), q, rr.ID, healthDetectionAnswer, healthDetectionInfoRequest, healthOutcome, time.Now()); err != nil {
			MapDBError(w, err)
			return
		}
	}
	if err := tx.Commit(r.Context()); err != nil {
		MapDBError(w, err)
		return
	}
	if healthOutcome.detected() {
		s.notifyHealthDetection(r.Context(), detection)
	} else {
		s.notifyReview(r.Context(), rr.RequesterID, rr.ID, "review_info_request", push.Message{
			Title: "コーチから依頼内容の確認が届きました",
			URL:   "/coaching/requests/" + rr.ID.String(),
			Tag:   "review-" + rr.ID.String(),
		})
	}
	// 差し戻しの質問を訳す（海外コーチのときだけ。失敗しても差し戻しは成功のまま）。
	// 審査中は翻訳へ渡さない。
	if !healthOutcome.detected() {
		s.translateReviewAfterWrite(r.Context(), rr)
	}
	out := s.coachRequestJSON(rr, coachSeesVideo(rr))
	s.attachCoachUSDRewardAfterWrite(r.Context(), out)
	s.withReviewTranslations(r.Context(), out, rr)
	JSON(w, http.StatusOK, out)
}

type resubmitReq struct {
	Question *string `json:"question"`
	// 差し替える動画。空なら今の動画のまま。
	VideoPublicID string `json:"video_public_id"`
}

// resubmitReviewRequest は、差し戻された依頼を依頼者が直して再提出する。
func (s *Server) resubmitReviewRequest(w http.ResponseWriter, r *http.Request) {
	rr, ok := s.requesterReview(w, r)
	if !ok {
		return
	}
	var req resubmitReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	if rr.HealthHoldAt != nil || rr.Status != "needs_info" {
		Error(w, http.StatusConflict, "conflict", "この依頼はいま再提出できません")
		return
	}
	now := time.Now()
	if rr.ResubmitBy == nil || !now.Before(*rr.ResubmitBy) {
		Error(w, http.StatusConflict, "resubmit_expired", "再提出の期限が過ぎました")
		return
	}
	question := ""
	if req.Question != nil {
		question = strings.TrimSpace(*req.Question)
	}
	healthOutcome := scanHealthTextField("question", &question)
	video := strings.TrimSpace(req.VideoPublicID)
	replace := video != "" && (rr.VideoPublicID == nil || video != *rr.VideoPublicID)
	fields := map[string]string{}
	switch {
	case question == "":
		fields["question"] = "相談内容を記入してください"
	case utf8.RuneCountInString(question) > 1000:
		fields["question"] = "1000文字以内で記入してください"
	case question == strings.TrimSpace(rr.Question) && !replace:
		fields["question"] = "コーチの質問に答えるように、相談内容を直してください"
	case looksLikeContact(question):
		// 作成時と同じく、再提出の相談内容にも連絡先の判定をかける（本体 #485）。
		fields["question"] = "URL・メールアドレス・電話番号・SNS の ID など、連絡先らしきものは書けません"
	}
	if replace && rr.Plan == planPremium {
		// プレミアムの動画はグループごとに複数あるので、再提出では差し替えない（文章で答える。本体 #1053）。
		fields["video_public_id"] = "プレミアムでは動画を差し替えられません。文章でコーチの質問に答えてください"
	} else if replace && !cloudinary.ValidCoachingPublicID(video) {
		fields["video_public_id"] = "動画を選び直してください"
	}
	if len(fields) > 0 {
		FieldError(w, fields)
		return
	}
	var replacement *string
	if replace {
		if !s.uploadIssuedToMe(w, r, rr.RequesterID, video, "video_public_id", "動画") {
			return
		}
		if err := s.cloud.CoachingVideoReady(r.Context(), video); err != nil {
			writeAssetReadyError(w, err, "動画")
			return
		}
		replacement = &video
	}
	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	defer tx.Rollback(r.Context())
	q := s.q.WithTx(tx)
	if replace {
		if err := lockUnusedCoachingVideo(r.Context(), q, replacement, nil); err != nil {
			var rule *ticketRuleError
			if errors.As(err, &rule) {
				Error(w, http.StatusConflict, "conflict", rule.message)
			} else {
				MapDBError(w, err)
			}
			return
		}
	}
	updated, err := q.ResubmitReviewRequest(r.Context(), db.ResubmitReviewRequestParams{
		Question: question, VideoPublicID: replacement, ID: rr.ID, RequesterID: rr.RequesterID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusConflict, "resubmit_expired", "再提出の期限が過ぎました")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	// 補足（再提出）は元の申込の同意の範囲内。最終提供だけ進める（本体 #1557）。
	if updated.CoachID != nil {
		if err := q.TouchForeignProvision(r.Context(), db.TouchForeignProvisionParams{
			RefType: "review", RefID: rr.ID, CoachID: *updated.CoachID, DataItems: []string{"supplement_text"},
		}); err != nil {
			MapDBError(w, err)
			return
		}
	}
	var detection *db.HealthDetection
	if healthOutcome.detected() {
		if _, err := quarantineHealthText(r.Context(), q, "review_request", rr.ID.String(), rr.ID.String(), rr.RequesterID, healthOutcome, time.Now()); err != nil {
			MapDBError(w, err)
			return
		}
		if detection, err = recordHealthDetection(r.Context(), q, rr.ID, healthDetectionApplication, healthDetectionResubmission, healthOutcome, time.Now()); err != nil {
			MapDBError(w, err)
			return
		}
	}
	// 再明示は期限と支払日だけ。初回の取引条件・交付記録は変更しない。
	var notice push.Message
	if updated.CoachID != nil {
		coach, err := q.GetCoachProfile(r.Context(), *updated.CoachID)
		if err != nil {
			MapDBError(w, err)
			return
		}
		notice = resubmissionNotice(updated, isForeignCoach(coach.CountryCode))
		if err := q.InsertResubmissionNotice(r.Context(), *updated.CoachID, updated.ID, notice.Title, notice.Body, notice.URL); err != nil {
			MapDBError(w, err)
			return
		}
	}
	if err := tx.Commit(r.Context()); err != nil {
		MapDBError(w, err)
		return
	}
	s.notifyHealthDetection(r.Context(), detection)
	if replace && rr.VideoPublicID != nil {
		// 差し替える前の動画は、この依頼だけが使っていた。残しても見る人がいないので消す。
		s.purgeCoachingVideos([]string{*rr.VideoPublicID})
	}
	if updated.CoachID != nil && !healthOutcome.detected() {
		s.pushQuietly(r.Context(), *updated.CoachID, notifyReview, notice, 24*time.Hour)
		// 選手の補足（直した相談文）を訳し直す（海外コーチのときだけ。失敗しても再提出は成功のまま）。
		s.translateReviewAfterWrite(r.Context(), updated)
	}
	s.writeRequesterReview(w, r, updated)
}

func resubmissionNotice(rr db.ReviewRequest, english bool) push.Message {
	msg := push.Message{
		Title: "差し戻した依頼が再提出されました",
		Body:  "変更後の返却期限は" + jstDateTime(rr.DueAt) + "（日本時間）。支払は" + domesticPaymentDates(rr.DueAt) + "。",
		URL:   "/coach/requests/" + rr.ID.String() + "#work-order",
		Tag:   "review-" + rr.ID.String(),
	}
	if english {
		msg.Title = "Request resubmitted"
		msg.Body = "New response deadline: " + jstEnglishDateTime(rr.DueAt) + ". Payment no later than " + overseasPayoutDate(rr.DueAt).Format("2006-01-02") + " (JST)."
	}
	return msg
}

// expireUnresubmittedReviews は、再提出期限を過ぎた差し戻しを終える。支払いの取り消し・返金は tick の既存の処理が行う。
func (s *Server) expireUnresubmittedReviews(ctx context.Context) (int, error) {
	ended, err := s.q.ExpireUnresubmittedReviewRequests(ctx)
	if err != nil {
		return 0, err
	}
	for _, rr := range ended {
		s.notifyUnresubmitted(ctx, rr)
	}
	return len(ended), nil
}

func (s *Server) notifyUnresubmitted(ctx context.Context, rr db.ExpireUnresubmittedReviewRequestsRow) {
	if err := insertReviewNotification(ctx, s.q, rr.RequesterID, "review_expired", rr.ID); err != nil {
		slog.Warn("review unresubmitted notification", "err", err)
	}
	// 文面は表題1行だけにし、終了の理由とお支払いの扱いは依頼の画面で見せる（本体 #609）。
	s.pushQuietly(ctx, rr.RequesterID, notifyReview, push.Message{
		Title: "スタンダードの依頼が終了しました",
		URL:   "/coaching/requests/" + rr.ID.String(),
		Tag:   "review-" + rr.ID.String(),
	}, 24*time.Hour)
	if rr.CoachID != nil {
		s.notify(ctx, *rr.CoachID, notifyReview, push.Message{
			Title: "差し戻した依頼が終了しました",
			URL:   "/coach",
			Tag:   "review-" + rr.ID.String(),
		}, 24*time.Hour)
	}
}
