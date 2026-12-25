package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/commerce"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/push"
	"github.com/jackc/pgx/v5"
)

// 添削の返答・評価。確認質問と補足（本体 #1181）は review_clarify.go。
// コーチは回答の型（本体 #1067）どおり、良い点1つ・改善点（fix_points、UIは1つ・APIは1〜2つ）・おすすめのドリル・
// コーチなら明日から何をするか（hitokoto 列を流用）の4項目（各1000字・必須、版1以上の依頼は文字数下限つき）と、任意で見本動画を返す。
// キュー・成功の目安・次に撮る動画（本体 #1013 の型）は任意。旧 Web からの送信の互換のため、値があるときだけ検証して保存し、
// 無い・空のときは NULL で保存する。
// ★の評価と、7日後の「役に立ちましたか」も扱う。

const maxResponseChars = 300

// スタンダード4項目の上限（本体 #1924）。英語の下限（改善点55 words・合計170 words、本体 #2093）が
// 300字上限では届かないため、4項目だけ1000字へ上げる。追加項目・見どころ・任意欄は300字のまま。
const maxStandardResponseChars = 1000

var helpfulAnswers = []string{"yes", "some", "no"}

func oneOf(v string, options []string) bool {
	for _, o := range options {
		if o == v {
			return true
		}
	}
	return false
}

// responseTextError は、返答の1項目の文字数と連絡先らしき文字列を確かめる。問題がなければ空。
func responseTextError(label, value string) string {
	return responseTextErrorMax(label, value, maxResponseChars)
}

func responseTextErrorMax(label, value string, maxChars int) string {
	if value == "" {
		return label + "を入力してください"
	}
	if utf8.RuneCountInString(value) > maxChars {
		if maxChars == maxStandardResponseChars {
			return label + "は1000文字以内で入力してください"
		}
		return label + "は300文字以内で入力してください"
	}
	if looksLikeContact(value) {
		return "URL・メールアドレス・電話番号・SNS の ID など、連絡先らしきものは書けません"
	}
	return ""
}

// rejectDemoVideo は、回答に見本動画・見どころを付けようとした送信を断る（本体 #2052 で注釈写真に置き換えて廃止）。
// 古い画面から送られても黙って捨てず、どこが使えなくなったかを欄ごとに返す。既存の回答の見本動画・見どころは表示に残す。
func rejectDemoVideo(fields map[string]string, publicID, note string) {
	if strings.TrimSpace(publicID) != "" {
		fields["demo_video_public_id"] = "回答に見本動画は付けられなくなりました。注釈写真を使ってください"
	}
	if strings.TrimSpace(note) != "" {
		fields["demo_video_note"] = "見本動画の見どころは書けなくなりました"
	}
}

// reviewResponseJSON は、返答を見せる形。運営が隠した返答は中身を出さない。
func (s *Server) reviewResponseJSON(rs db.ReviewResponse) map[string]any {
	if rs.HiddenAt != nil {
		return map[string]any{"hidden": true, "created_at": rs.CreatedAt}
	}
	out := map[string]any{
		"hidden": false,
		// スタンダードの型の3欄。プレミアム（本体 #1053）では null で、代わりにグループごとの sections と summary を出す。
		"good_point": stringOrNil(rs.GoodPoint),
		"fix_points": rs.FixPoints,
		"drill":      stringOrNil(rs.Drill),
		"hitokoto":   rs.Hitokoto,
		// プレミアムの最後のまとめ（本体 #1053 補足）。スタンダードでは null。
		"summary": rs.Summary,
		// 回答の新しい型の3欄（本体 #1013）。000191 より前の返答は null で、表示側で節ごと隠す。訳は付けない。
		"cue":                  rs.Cue,
		"success_criteria":     rs.SuccessCriteria,
		"next_video":           rs.NextVideo,
		"created_at":           rs.CreatedAt,
		"clarify_reason":       rs.ClarifyReason,
		"clarify_body":         rs.ClarifyBody,
		"clarify_requested_at": rs.ClarifyRequestedAt,
		"clarification":        rs.Clarification,
		"clarified_at":         rs.ClarifiedAt,
		"helpful_asked":        rs.HelpfulAskedAt != nil,
		"demo_video_url":       nil,
		// 見本動画の見どころ（本体 #1177）。000207 より前の返答と動画なしの返答は null。
		"demo_video_note": rs.DemoVideoNote,
		// 依頼に固定した追加項目の回答（本体 #1086、タイトル＋本文）。withResponse・返却の応答が入れる。
		"offer_items": []map[string]any{},
		// 注釈写真（本体 #2052）。withAnnotationPhotos が入れる。
		"annotation_photos": []map[string]any{},
	}
	// 海外コーチの回答の訳（本体 #916、項目単位の状態管理は #1565）。withReviewTranslations が入れ、無い・古い・対象外のときは null。
	setResponseTranslationKeys(out)
	if rs.DemoVideoPublicID != nil {
		out["demo_video_url"] = s.coachingPlaybackURL(*rs.DemoVideoPublicID)
	}
	return out
}

// withResponse は、依頼の JSON に返答と評価を足す。
func (s *Server) withResponse(ctx context.Context, out map[string]any, requestID uuid.UUID) error {
	out["response"] = nil
	out["rating"] = nil
	rs, err := s.q.GetReviewResponse(ctx, requestID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	resp := s.reviewResponseJSON(rs)
	// 追加項目（本体 #1086）。固定項目のあとにタイトル付きで出す。訳は付けない（原文のまま）。運営が隠した返答には出さない。
	if rs.HiddenAt == nil {
		items, err := reviewResponseItemsByRequest(ctx, s.q, []uuid.UUID{requestID})
		if err != nil {
			return err
		}
		resp["offer_items"] = responseItemsJSON(items[requestID])
	}
	if err := s.withAnnotationPhotos(ctx, s.pool, resp, requestID); err != nil {
		return err
	}
	// 動画ファイルを消した後は、コーチの見本動画・注釈写真も出さない。
	if out["videos_purged"] == true {
		resp["demo_video_url"] = nil
		expireAnnotationPhotos(resp, nil)
	}
	out["response"] = resp
	rating, err := s.q.GetReviewRating(ctx, requestID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	out["rating"] = map[string]any{"stars": rating.Stars, "helpful": rating.Helpful}
	return nil
}

// requesterReview は、依頼した本人の依頼を返す。他の人には無いものとして返す。
func (s *Server) requesterReview(w http.ResponseWriter, r *http.Request) (db.ReviewRequest, bool) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return db.ReviewRequest{}, false
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return db.ReviewRequest{}, false
	}
	rr, err := s.q.GetReviewRequest(r.Context(), id)
	if err == nil && rr.RequesterID != p.ID {
		err = pgx.ErrNoRows
	}
	if err != nil {
		MapDBError(w, err)
		return db.ReviewRequest{}, false
	}
	return rr, true
}

func (s *Server) notifyReview(ctx context.Context, to, requestID uuid.UUID, kind string, msg push.Message) {
	if err := insertReviewNotification(ctx, s.q, to, kind, requestID); err != nil {
		slog.Warn("review notification", "kind", kind, "err", err)
	}
	s.pushQuietly(ctx, to, notifyReview, msg, 24*time.Hour)
}

// addCoachAthleteInfo は、申込で選手が任意で書いた選手情報をコーチ向け応答に足す。
// 詳細取得と回答送信の応答で同じ項目を返す。送信応答に無いと、送信直後の画面で
// PB・目標などが消えて見える（本体 #2286）。
func addCoachAthleteInfo(out map[string]any, rr db.ReviewRequest) {
	out["pb"], out["goal_time"], out["wind_speed"], out["body_condition"] = rr.Pb, rr.GoalTime, rr.WindSpeed, rr.BodyCondition
	out["focus_note"] = rr.FocusNote                   // 意識していること（本体 #1093）
	out["subject_description"] = rr.SubjectDescription // 動画の中でどの選手か（本体 #1175）。既存依頼は null
}

// getCoachReviewRequest は、引き受けたコーチに依頼と自分の返答を見せる。
func (s *Server) getCoachReviewRequest(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireApprovedReviewCoach(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	rr, err := s.q.GetCoachReviewRequest(r.Context(), db.GetCoachReviewRequestParams{ID: id, CoachID: p.ID})
	if err != nil {
		MapDBError(w, err)
		return
	}
	if rr.HealthHoldAt != nil {
		w.Header().Set("Cache-Control", "no-store")
		JSON(w, 200, heldReviewJSON(rr))
		return
	}
	out := s.coachRequestJSON(rr, coachSeesVideo(rr))
	// ドルの依頼は円の報酬を外し、ドル建ての報酬記録の額を出す（本体 #2487）。
	if err := s.attachCoachUSDReward(r.Context(), s.q, out); err != nil {
		MapDBError(w, err)
		return
	}
	// 申込で選手が任意で書いた選手情報（本体 #1013 補足）。相談内容と並べて詳細で見せる。未入力は null。
	addCoachAthleteInfo(out, rr)
	athlete, err := s.q.GetProfileByID(r.Context(), rr.RequesterID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		MapDBError(w, err)
		return
	}
	out["athlete_minor"] = purchaseNoticeRequired(athlete, time.Now())
	if err := s.withResponse(r.Context(), out, rr.ID); err != nil {
		MapDBError(w, err)
		return
	}
	// プレミアム（本体 #1053 補足）は、グループごとの動画（意識・目的とレースの入力つき）と返却のグループごとの記入・まとめを足す。
	if err := s.withPremium(r.Context(), s.q, out, rr, coachSeesVideo(rr)); err != nil {
		MapDBError(w, err)
		return
	}
	// 訳は、回答（offer_items・sections）と premium_groups を足した最後に付ける（本体 #916・#1565）。
	if err := s.filterReviewPlayback(r.Context(), out, rr.ID, "coach"); err != nil {
		MapDBError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	s.withReviewTranslations(r.Context(), out, rr)
	delete(out, "rating")
	// 引き受けた時に書き留めた取引条件。引き受ける前の版のコードで受けた依頼には無い。
	wo, err := s.q.GetReviewWorkOrder(r.Context(), db.GetReviewWorkOrderParams{ReviewRequestID: &rr.ID, CoachID: &p.ID})
	if err == nil {
		order, err := workOrderWithDelivery(r.Context(), s.q, wo)
		if err != nil {
			MapDBError(w, err)
			return
		}
		out["work_order"] = order
	} else if !errors.Is(err, pgx.ErrNoRows) {
		MapDBError(w, err)
		return
	}
	w, read := s.coachingReadOnSuccess(w, r, p.ID, "coach", &id, "/coach/requests/"+id.String())
	defer read()
	JSON(w, http.StatusOK, out)
}

type reviewResponseReq struct {
	GoodPoint       string   `json:"good_point"`
	FixPoints       []string `json:"fix_points"`
	Drill           string   `json:"drill"`
	Hitokoto        string   `json:"hitokoto"`
	Cue             string   `json:"cue"`
	SuccessCriteria string   `json:"success_criteria"`
	NextVideo       string   `json:"next_video"`
	// 見本動画と見どころ（本体 #1177）は本体 #2052 で廃止。送られたら 422 にする（rejectDemoVideo）。
	DemoVideoPublicID string `json:"demo_video_public_id"`
	DemoVideoNote     string `json:"demo_video_note"`
	// スタンダードの注釈写真（本体 #2052）。uploadAnnotationPhoto で置いた写真の ID、2枚まで。プレミアムは sections に付ける。
	AnnotationPhotoIDs []string `json:"annotation_photo_ids"`
	// プレミアムの返却（本体 #1053 補足）：グループごとの記入と最後のまとめ。スタンダードでは使わない。
	Sections []premiumSectionReq `json:"sections"`
	Summary  string              `json:"summary"`
	// 依頼に固定した追加項目の本文（本体 #1086）。依頼の offer_items と同じ順・同じ数。
	OfferItems []string `json:"offer_items"`
}

// submitReviewResponse は、引き受けたコーチが返答を送る。返却目安を過ぎたら送れない。
func (s *Server) submitReviewResponse(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireApprovedReviewCoach(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	var req reviewResponseReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	// プレミアム（本体 #1053 補足）はグループごとの記入＋最後のまとめで返す。担当でない依頼は従来どおり下の返却で 409 になる。
	current, err := s.q.GetCoachReviewRequest(r.Context(), db.GetCoachReviewRequestParams{ID: id, CoachID: p.ID})
	if err == nil && current.HealthHoldAt != nil {
		Error(w, 409, "conflict", "運営確認中です")
		return
	}
	if err == nil && current.Plan == planPremium {
		s.submitPremiumReviewResponse(w, r, p, current, req)
		return
	} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		MapDBError(w, err)
		return
	}
	good := strings.TrimSpace(req.GoodPoint)
	drill := strings.TrimSpace(req.Drill)
	hitokoto := strings.TrimSpace(req.Hitokoto)
	cue := strings.TrimSpace(req.Cue)
	success := strings.TrimSpace(req.SuccessCriteria)
	nextVideo := strings.TrimSpace(req.NextVideo)
	fixes := []string{}
	for _, f := range req.FixPoints {
		if f = strings.TrimSpace(f); f != "" {
			fixes = append(fixes, f)
		}
	}
	fields := map[string]string{}
	if e := responseTextErrorMax("良い点", good, maxStandardResponseChars); e != "" {
		fields["good_point"] = e
	}
	switch {
	case len(fixes) == 0:
		fields["fix_points"] = "改善点を入力してください"
	case len(fixes) > 2:
		fields["fix_points"] = "改善点は2つまでです"
	default:
		for _, f := range fixes {
			if e := responseTextErrorMax("改善点", f, maxStandardResponseChars); e != "" {
				fields["fix_points"] = e
				break
			}
		}
	}
	if e := responseTextErrorMax("ドリル", drill, maxStandardResponseChars); e != "" {
		fields["drill"] = e
	}
	if e := responseTextErrorMax("コーチなら明日から何をするか", hitokoto, maxStandardResponseChars); e != "" {
		fields["hitokoto"] = e
	}
	// 文字数下限（本体 #1924）。版1以上の依頼にだけ掛ける。
	if current.AnswerMinLengthVersion >= 1 {
		validateAnswerMinLength(fields, "response_total", "回答全体で330文字以上で入力してください", "回答全体で170 words以上で入力してください", standardTotalMinJP, standardTotalMinEN, p.Locale, []answerMinField{
			{key: "good_point", message: "良い点は50文字以上で入力してください", messageEN: "良い点は30 words以上で入力してください", value: good, minJP: standardGoodMinJP, minEN: standardGoodMinEN},
			{key: "fix_points", message: "改善点は100文字以上で入力してください", messageEN: "改善点は55 words以上で入力してください", value: strings.Join(fixes, "\n"), minJP: standardFixMinJP, minEN: standardFixMinEN},
			{key: "drill", message: "ドリルは50文字以上で入力してください", messageEN: "ドリルは30 words以上で入力してください", value: drill, minJP: standardDrillMinJP, minEN: standardDrillMinEN},
			{key: "hitokoto", message: "コーチなら明日から何をするかは50文字以上で入力してください", messageEN: "コーチなら明日から何をするかは30 words以上で入力してください", value: hitokoto, minJP: standardNextMinJP, minEN: standardNextMinEN},
		})
	}
	// キュー・成功の目安・次に撮る動画は任意（本体 #1067）。値があるときだけ従来どおり確かめる。
	if cue != "" {
		if e := responseTextError("キュー", cue); e != "" {
			fields["cue"] = e
		}
	}
	if success != "" {
		if e := responseTextError("成功の目安", success); e != "" {
			fields["success_criteria"] = e
		}
	}
	if nextVideo != "" {
		if e := responseTextError("次に撮る動画", nextVideo); e != "" {
			fields["next_video"] = e
		}
	}
	// 追加項目（本体 #1086）は、依頼に固定したタイトルごとに固定項目と同じ検証（300字・必須・連絡先ガード）をかける。
	// 担当でない依頼（current が取れない）は、下の返却で 409 になる。
	offerTitles := current.OfferItems
	offerBodies := make([]string, len(offerTitles))
	for i, title := range offerTitles {
		body := ""
		if i < len(req.OfferItems) {
			body = strings.TrimSpace(req.OfferItems[i])
		}
		if e := responseTextError("「"+title+"」", body); e != "" {
			fields[offerItemField(i)] = e
		}
		offerBodies[i] = body
	}
	if len(req.OfferItems) > len(offerTitles) {
		fields["offer_items"] = "この依頼にない項目が含まれています。画面を読み込み直してください"
	}
	rejectDemoVideo(fields, req.DemoVideoPublicID, req.DemoVideoNote)
	photos := annotationPhotoIDs(fields, "annotation_photo_ids", req.AnnotationPhotoIDs)
	if len(fields) > 0 {
		FieldError(w, fields)
		return
	}
	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	defer tx.Rollback(r.Context())
	q := s.q.WithTx(tx)
	rr, err := q.MarkReviewReturned(r.Context(), db.MarkReviewReturnedParams{ID: id, CoachID: &p.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusConflict, "conflict", "この依頼にはもう返答できません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	// 代金の仮押さえが切れた依頼は返却させない（本体 B-1）。返却すると代金を受け取れず、報酬も付かない。
	// 依頼は tick（または payment_intent.canceled の Webhook）が終了にして選手・コーチに知らせる。
	if lapsed, err := q.ReviewPaymentLapsed(r.Context(), rr.ID); err != nil {
		MapDBError(w, err)
		return
	} else if lapsed {
		Error(w, http.StatusConflict, "conflict", errReviewPaymentLapsedMessage)
		return
	}
	rs, err := q.CreateReviewResponse(r.Context(), db.CreateReviewResponseParams{
		RequestID:       rr.ID,
		CoachID:         &p.ID,
		GoodPoint:       &good,
		FixPoints:       fixes,
		Drill:           &drill,
		Hitokoto:        &hitokoto,
		Cue:             optionalText(cue),
		SuccessCriteria: optionalText(success),
		NextVideo:       optionalText(nextVideo),
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	if err := attachAnnotationPhotos(r.Context(), tx, rr.ID, p.ID, 0, photos); err != nil {
		writeAnnotationAttachError(w, err, "annotation_photo_ids")
		return
	}
	// 依頼に固定した順に、追加項目の本文を残す。返却の時点の依頼（rr）の固定タイトルと突き合わせる。
	if !slices.Equal(rr.OfferItems, offerTitles) {
		Error(w, http.StatusConflict, "conflict", "この依頼の添削項目が読み込んだ時と違います。画面を読み込み直してください")
		return
	}
	responseItems := make([]db.ReviewResponseItem, 0, len(offerTitles))
	for i, title := range offerTitles {
		item := db.CreateReviewResponseItemParams{RequestID: rr.ID, Position: int16(i), Title: title, Body: offerBodies[i]}
		if err := q.CreateReviewResponseItem(r.Context(), item); err != nil {
			MapDBError(w, err)
			return
		}
		responseItems = append(responseItems, db.ReviewResponseItem{RequestID: rr.ID, Position: item.Position, Title: title, Body: item.Body})
	}
	// 健康情報の検知は記録と運営への通知だけ。回答は書き換えず、返却も止めない（表示停止は運営が判断する）。
	detection, err := recordHealthDetection(r.Context(), q, rr.ID, healthDetectionAnswer, healthDetectionStandardResponse,
		detectStandardResponseHealth(good, drill, hitokoto, cue, success, nextVideo, fixes, offerBodies), time.Now())
	if err != nil {
		MapDBError(w, err)
		return
	}
	// 確保していたクーポンを使用済にする（本体 #1031）。支払いが0円の依頼の報酬もここで記録する。
	returnedAt := *rr.ReturnedAt
	if err := s.markUSDOrderProvidedQ(r.Context(), q, rr.ID, returnedAt, p.ID); err != nil {
		if errors.Is(err, commerce.ErrContract) {
			Error(w, http.StatusConflict, "conflict", "この依頼は返金手続き中のため、回答を返却できません")
		} else {
			MapDBError(w, err)
		}
		return
	}
	s.standardRewardAutoAccrueTx(r.Context(), tx, rr.ID, p.ID, returnedAt)
	if err := consumeReviewCoupon(r.Context(), q, rr.ID); err != nil {
		MapDBError(w, err)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		MapDBError(w, err)
		return
	}
	s.notifyHealthDetection(r.Context(), detection)
	// 返却したので、仮押さえしていた代金を確定する。
	s.captureReturnedReview(r.Context(), rr.ID)
	// 同じコーチの過去の回答とよく似ていないかを記録する（#2185、記録だけで返却には影響しない）。
	s.recordAnswerSimilarity(r.Context(), rr.ID, p.ID)
	if err := insertReviewNotification(r.Context(), s.q, rr.RequesterID, "review_returned", rr.ID); err != nil {
		slog.Warn("review notification", "kind", "review_returned", "err", err)
	}
	// 返却の Push は待ちに入れて送り、送れなかったら tick が送り直す（本体 #421 F04）。有効期限は24時間。
	s.queuePush(r.Context(), rr.RequesterID, notifyReview, push.Message{
		Title: "スタンダードの返答が届きました",
		Body:  "コーチからのアドバイスを見てみましょう",
		URL:   "/coaching/requests/" + rr.ID.String(),
		Tag:   "review-" + rr.ID.String(),
	}, 24*time.Hour, time.Now().Add(24*time.Hour), "review_returned:"+rr.ID.String())
	// 返却した回答を訳す（海外コーチのときだけ。失敗しても返却は成功のまま）。
	s.translateReviewAfterWrite(r.Context(), rr)
	out := s.coachRequestJSON(rr, true)
	s.attachCoachUSDRewardAfterWrite(r.Context(), out)
	addCoachAthleteInfo(out, rr)
	resp := s.reviewResponseJSON(rs)
	resp["offer_items"] = responseItemsJSON(responseItems)
	if err := s.withAnnotationPhotos(r.Context(), s.pool, resp, rr.ID); err != nil {
		MapDBError(w, err)
		return
	}
	out["response"] = resp
	s.withReviewTranslations(r.Context(), out, rr)
	if err := s.filterReviewPlayback(r.Context(), out, rr.ID, "coach"); err != nil {
		MapDBError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	JSON(w, http.StatusOK, out)
}

type reviewRatingReq struct {
	Stars   *int    `json:"stars"`
	Helpful *string `json:"helpful"`
}

// rateReview は、返答に★をつける。何度でもつけ直せる。
func (s *Server) rateReview(w http.ResponseWriter, r *http.Request) {
	rr, ok := s.requesterReview(w, r)
	if !ok {
		return
	}
	var req reviewRatingReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	if req.Stars == nil || *req.Stars < 1 || *req.Stars > 5 {
		FieldError(w, map[string]string{"stars": "★を1〜5で選んでください"})
		return
	}
	if !s.reviewAnswered(w, rr) {
		return
	}
	if _, err := s.q.SaveReviewStars(r.Context(), db.SaveReviewStarsParams{RequestID: rr.ID, Stars: int16(*req.Stars)}); err != nil {
		MapDBError(w, err)
		return
	}
	s.writeRequesterReview(w, r, rr)
}

// answerHelpful は、7日後の「アドバイスは役に立ちましたか」に答える。
func (s *Server) answerHelpful(w http.ResponseWriter, r *http.Request) {
	rr, ok := s.requesterReview(w, r)
	if !ok {
		return
	}
	var req reviewRatingReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	if req.Helpful == nil || !oneOf(*req.Helpful, helpfulAnswers) {
		FieldError(w, map[string]string{"helpful": "役に立ったかどうかを選んでください"})
		return
	}
	if !s.reviewAnswered(w, rr) {
		return
	}
	if _, err := s.q.SaveReviewHelpful(r.Context(), db.SaveReviewHelpfulParams{RequestID: rr.ID, Helpful: *req.Helpful}); err != nil {
		MapDBError(w, err)
		return
	}
	s.writeRequesterReview(w, r, rr)
}

// reviewAnswered は、返答が届いている依頼かを確かめる。まだなら 409 を書いて false。
// 表示停止中（health hold）は、中身を伏せているので評価も受け付けない（本体 H-1）。
func (s *Server) reviewAnswered(w http.ResponseWriter, rr db.ReviewRequest) bool {
	if rr.HealthHoldAt != nil {
		Error(w, http.StatusConflict, "conflict", "運営確認中です")
		return false
	}
	if rr.Status != "returned" && rr.Status != "clarifying" {
		Error(w, http.StatusConflict, "conflict", "返答が届いてから評価できます")
		return false
	}
	return true
}

func (s *Server) writeRequesterReview(w http.ResponseWriter, r *http.Request, rr db.ReviewRequest) {
	if rr.HealthHoldAt != nil {
		w.Header().Set("Cache-Control", "no-store")
		JSON(w, 200, heldReviewJSON(rr))
		return
	}
	out := s.reviewRequestJSON(rr)
	reported, err := s.q.ReportExists(r.Context(), db.ReportExistsParams{
		ReporterID: rr.RequesterID,
		ByGuardian: false,
		TargetType: "review_response",
		TargetID:   rr.ID,
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	out["response_reported"] = reported
	if err := s.withResponse(r.Context(), out, rr.ID); err != nil {
		MapDBError(w, err)
		return
	}
	// プレミアム（本体 #1053 補足）は、グループごとの動画と返却のグループごとの記入・まとめを足す。
	if err := s.withPremium(r.Context(), s.q, out, rr, true); err != nil {
		MapDBError(w, err)
		return
	}
	// 訳は、回答（offer_items・sections）と premium_groups を足した最後に付ける（本体 #916・#1565）。
	if err := s.filterReviewPlayback(r.Context(), out, rr.ID, "player"); err != nil {
		MapDBError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	s.withReviewTranslations(r.Context(), out, rr)
	coach, err := s.reviewCoachJSON(r.Context(), out, rr)
	if err != nil {
		MapDBError(w, err)
		return
	}
	out["coach"] = coach
	if err := s.attachReviewPaymentAndUSD(r.Context(), out, rr.ID); err != nil {
		MapDBError(w, err)
		return
	}
	if err := s.attachFeedbackSubmitted(r.Context(), out, rr.ID); err != nil {
		MapDBError(w, err)
		return
	}
	// 進行中で翻訳同意の記録が無い申込みへの同意取得口（本体 #2023）。選手本人にだけ出す。
	out["translation_consent_prompt"] = nil
	if viewer, ok := UserID(r.Context()); ok {
		if prompt := s.translationConsentPrompt(r.Context(), viewer, &rr.RequesterID, rr.CoachID, rr.Status,
			translationConsentRef{translationRefReview, rr.ID}, reviewConsentRefs(rr.ID)); prompt != nil {
			out["translation_consent_prompt"] = prompt
		}
	}
	JSON(w, http.StatusOK, out)
}

// reviewCoachJSON は、返答と一緒に利用者へ見せるコーチのプロフィール。
// 返答が届いてから見せ、運営が返答を隠したときやコーチが退会したときは出さない。
func (s *Server) reviewCoachJSON(ctx context.Context, out map[string]any, rr db.ReviewRequest) (map[string]any, error) {
	resp, _ := out["response"].(map[string]any)
	if resp == nil || resp["hidden"] == true || rr.CoachID == nil {
		return nil, nil
	}
	c, err := s.q.GetReviewCoach(ctx, *rr.CoachID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"id":           *rr.CoachID,
		"name":         c.Name,
		"photo_url":    s.coachPhotoURL(c.PhotoPublicID),
		"tier":         c.Tier,
		"events":       c.Events,
		"best_record":  c.BestRecord,
		"achievements": c.Achievements,
		"years":        c.Years,
		"sns_urls":     nonNilStrings(c.SnsUrls),
	}, nil
}

// askHelpful は、返却から7日たった返答の利用者に「役に立ちましたか」を聞く。tick から呼ぶ。
func (s *Server) askHelpful(ctx context.Context) (int, error) {
	rows, err := s.q.MarkHelpfulAsksDue(ctx)
	if err != nil {
		return 0, err
	}
	for _, row := range rows {
		s.notifyReview(ctx, row.RequesterID, row.ID, "review_helpful_ask", push.Message{
			Title: "アドバイスは役に立ちましたか",
			Body:  "1週間前のスタンダードについて教えてください",
			URL:   "/coaching/requests/" + row.ID.String(),
			Tag:   "review-" + row.ID.String(),
		})
	}
	return len(rows), nil
}

func (s *Server) hideReviewResponse(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	n, err := s.q.HideReviewResponse(r.Context(), id)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if n == 0 {
		Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// listCoachProbation は、各コーチの最初の10本の返答（試用期間）を運営に見せる。
func (s *Server) listCoachProbation(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	rows, err := s.q.ListCoachProbation(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	if rows == nil {
		rows = []db.ListCoachProbationRow{}
	}
	// 回答の追加項目（本体 #1086 補足 S8）も、タイトル＋本文で運営に見せる。
	ids := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.RequestID)
	}
	items, err := reviewResponseItemsByRequest(r.Context(), s.q, ids)
	if err != nil {
		MapDBError(w, err)
		return
	}
	// プレミアムの返答は、スタンダードの欄（null）ではなくグループごとの記入で返す（本体 #1288）。
	// まとめは行の summary をそのまま出す。形は依頼詳細の応答（withPremium）と同じ。
	sections := map[uuid.UUID][]map[string]any{}
	for _, row := range rows {
		if row.Plan != planPremium {
			continue
		}
		secs, err := s.q.ListReviewResponseSections(r.Context(), row.RequestID)
		if err != nil {
			MapDBError(w, err)
			return
		}
		groups, err := s.q.ListReviewRequestVideoGroups(r.Context(), row.RequestID)
		if err != nil {
			MapDBError(w, err)
			return
		}
		titles := map[int16]string{}
		for _, g := range groups {
			titles[g.Position] = g.Title
		}
		list := make([]map[string]any, 0, len(secs))
		for _, sec := range secs {
			list = append(list, map[string]any{"group_position": sec.GroupPosition, "title": titles[sec.GroupPosition], "body": sec.Body})
		}
		sections[row.RequestID] = list
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		b, err := json.Marshal(row)
		if err != nil {
			MapDBError(w, err)
			return
		}
		item := map[string]any{}
		if err := json.Unmarshal(b, &item); err != nil {
			MapDBError(w, err)
			return
		}
		item["offer_items"] = responseItemsJSON(items[row.RequestID])
		if list, ok := sections[row.RequestID]; ok {
			item["sections"] = list
		}
		out = append(out, item)
	}
	JSON(w, http.StatusOK, map[string]any{"responses": out})
}
