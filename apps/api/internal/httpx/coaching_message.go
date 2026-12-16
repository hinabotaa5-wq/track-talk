package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/cloudinary"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/jst"
	"github.com/hinata/track-talk/apps/api/internal/push"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// パーソナル指導のやりとり欄。申し込んだ人とコーチが読み書きし、18歳未満のときは保護者がリンクから読む（送信はできない）。
// 送信は契約中だけ。終了後は、対象の文章とメニューを選手・コーチの履歴に表示し、選手は動画の保持期限まで読み取れる（本体 #1763・#1765）。
// 期間中、選手とコーチは文章とメニューを書き出せる。
// 通報・紛争の対応中（未対応の通報、異議の申立ての再審査待ち、運営の保全ホールド）は閉じずに保全する。
// リアルタイムにはせず、送ったら相手に Web Push で知らせる。
// 文章とメニューは、利用者からもコーチからも連絡先らしい文字を止める。止めた文章は保存せず、回数だけ数える。

const maxMessageRunes = 2000

type planMenuDay struct {
	Day     string `json:"day"`
	Content string `json:"content"`
}

// planMenu は、コーチが送る練習メニュー。見直すときは新しいメニューを送り直し、前のものは履歴として残す。
// Period は対象期間（例: 12/1〜12/7）、Note は全体への一言（今週の狙いなど）。どちらも任意。
type planMenu struct {
	Title  string        `json:"title"`
	Period string        `json:"period,omitempty"`
	Note   string        `json:"note,omitempty"`
	Days   []planMenuDay `json:"days"`
}

func (m *planMenu) normalize() string {
	m.Title = strings.TrimSpace(m.Title)
	if e := coachTextError("メニューの名前", m.Title, 60); e != "" {
		return e
	}
	m.Period, m.Note = strings.TrimSpace(m.Period), strings.TrimSpace(m.Note)
	if m.Period != "" {
		if e := coachTextError("対象期間", m.Period, 40); e != "" {
			return e
		}
	}
	if m.Note != "" {
		if e := coachTextError("全体への一言", m.Note, 300); e != "" {
			return e
		}
	}
	if len(m.Days) == 0 || len(m.Days) > 14 {
		return "メニューは1〜14日分にしてください"
	}
	for i := range m.Days {
		m.Days[i].Day = strings.TrimSpace(m.Days[i].Day)
		m.Days[i].Content = strings.TrimSpace(m.Days[i].Content)
		if e := coachTextError("日付や曜日", m.Days[i].Day, 20); e != "" {
			return e
		}
		if e := coachTextError("メニューの中身", m.Days[i].Content, 300); e != "" {
			return e
		}
	}
	return ""
}

func (m planMenu) text() string {
	var b strings.Builder
	b.WriteString(m.Title)
	if m.Period != "" {
		b.WriteString("\n" + m.Period)
	}
	if m.Note != "" {
		b.WriteString("\n" + m.Note)
	}
	for _, d := range m.Days {
		b.WriteString("\n" + d.Day + "\n" + d.Content)
	}
	return b.String()
}

// contractCoachForbidden は、承認を取り消されたコーチが担当の申し込みを開こうとしたときの文言。
const contractCoachForbidden = "承認されたコーチだけが申し込みのやりとりを操作できます"

// contractParty は、ログインしている人がこの申し込みの本人かコーチかを確かめる。違えば 404。
func (s *Server) contractParty(w http.ResponseWriter, r *http.Request) (db.Profile, db.CoachingContract, string, bool) {
	me, ok := s.requireProfile(w, r)
	if !ok {
		return db.Profile{}, db.CoachingContract{}, "", false
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return db.Profile{}, db.CoachingContract{}, "", false
	}
	ct, err := s.q.GetCoachingContract(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && ct.RequesterID != me.ID && ct.CoachID != me.ID) {
		Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
		return db.Profile{}, db.CoachingContract{}, "", false
	}
	if err != nil {
		MapDBError(w, err)
		return db.Profile{}, db.CoachingContract{}, "", false
	}
	role := "requester"
	if ct.CoachID == me.ID {
		role = "coach"
		if !s.requireCurrentCoach(w, r, me.ID, contractCoachForbidden) {
			return db.Profile{}, db.CoachingContract{}, "", false
		}
	}
	return me, ct, role, true
}

// coachingMessageJSON は1通を返す。viewerRole が guardian のときは、保護者が送ったものを mine にする。
func (s *Server) coachingMessageJSON(m db.CoachingMessage, viewer uuid.UUID, viewerRole string) map[string]any {
	mine := m.SenderID != nil && *m.SenderID == viewer
	if viewerRole == "guardian" {
		mine = m.SenderRole == "guardian"
	}
	out := map[string]any{
		"id":          m.ID,
		"sender_role": m.SenderRole,
		"mine":        mine,
		// 送った人が退会していれば false。保護者はアカウントを持たないので常に true。
		"sender_active":        m.SenderID != nil || m.SenderRole == "guardian",
		"body":                 m.Body,
		"video_url":            nil,
		"thumbnail_url":        nil,
		"menu":                 nil,
		"created_at":           m.CreatedAt,
		"review_submission_id": m.ReviewSubmissionID,
		// 海外コーチとのやり取りの訳（本体 #916）。withCoachingMessageTranslations が入れ、無い・古い・対象外のときは null。
		"body_en": nil,
		"body_ja": nil,
		"menu_ja": nil,
		// システムメッセージの種別（R-13）。表示側の言語別組み立てに使う。
		"system_kind": m.SystemKind,
	}
	if m.VideoPublicID != nil {
		out["video_url"] = s.coachingPlaybackURL(*m.VideoPublicID)
		out["thumbnail_url"] = s.coachingThumbnailURL(*m.VideoPublicID)
	}
	if len(m.Menu) > 0 {
		out["menu"] = json.RawMessage(m.Menu)
	}
	return out
}

// chatClosesAt は、やりとり欄が見られなくなる時刻（契約が終わる時刻）。期間が決まっていなければ nil。
// 期間中は終わる予定の時刻、終わった契約は終わった時刻（途中で終えたときは、その時）。
func chatClosesAt(ct db.CoachingContract) *time.Time {
	switch ct.Status {
	case "active", "ended", "refunded":
		return ct.EndsAt
	}
	return nil
}

// chatEnded は、契約が終わったか。終わった印（ended・refunded）が付く前でも、期間中の契約は終わる時刻を過ぎたら終わりとみなす
// （期限の処理は tick で数分おきに回るため）。止めている契約は、再開で期間を延ばすので時刻では閉じない。
func chatEnded(ct db.CoachingContract, now time.Time) bool {
	switch ct.Status {
	case "ended", "refunded":
		return true
	case "active":
		return ct.EndsAt != nil && !now.Before(*ct.EndsAt)
	}
	return false
}

// withoutPurgedVideo は、表示できない動画の再生URLとサムネイルURLを外す。
func withoutPurgedVideo(m map[string]any, purged bool) map[string]any {
	if purged {
		if _, ok := m["video_url"]; ok {
			m["video_url"] = nil
			m["thumbnail_url"] = nil
			m["video_purged"] = true
		}
	}
	return m
}

// messagesVisible は、やりとり欄を読める状態か。止めている間も、それまでのものは読める。
// 終わったら閉じる。通報・紛争の対応中は閉じない（保全）。
func (s *Server) messagesVisible(ctx context.Context, ct db.CoachingContract, role string, now time.Time) (bool, error) {
	switch ct.Status {
	case "active", "suspended", "ended", "refunded":
	default:
		return false, nil
	}
	if !chatEnded(ct, now) {
		return true, nil
	}
	root, err := getRetentionRoot(ctx, s.pool, "contract", ct.ID)
	if err != nil {
		return false, err
	}
	if root.Held {
		return true, nil
	}
	if role != "requester" || root.AccessClosed || ct.MessagesPurgedAt != nil {
		return false, nil
	}
	deadline := latestRetentionDate(root.effectiveUntil("player"), root.effectiveUntil("coach"))
	if deadline == nil && ct.EndsAt != nil {
		deadline = retentionAfter(*ct.EndsAt, retentionDefaultDays*retentionDay)
	}
	return deadline != nil && !now.After(*deadline), nil
}

func (s *Server) writeCoachingMessages(w http.ResponseWriter, r *http.Request, ct db.CoachingContract, viewer uuid.UUID, viewerRole string) {
	now := s.retentionNow()
	visible, err := s.messagesVisible(r.Context(), ct, viewerRole, now)
	if err != nil {
		MapDBError(w, err)
		return
	}
	historyOnly := false
	if !visible && viewerRole != "guardian" && chatEnded(ct, now) && ct.MessagesPurgedAt == nil {
		visible, err = s.endedTextVisible(r.Context(), ct.TextRetentionPolicy, ct.EndsAt)
		if err != nil {
			MapDBError(w, err)
			return
		}
		historyOnly = visible
	}
	if !visible {
		JSON(w, http.StatusOK, map[string]any{"messages": []any{}, "view_closed": chatEnded(ct, now), "view_until": chatClosesAt(ct)})
		return
	}
	msgs, err := s.q.ListCoachingMessages(r.Context(), ct.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	root, blocked, err := s.retentionPlayback(r.Context(), "contract", ct.ID, viewerRole)
	if err != nil {
		MapDBError(w, err)
		return
	}
	// A14: 審査中のメッセージは状態だけを示す（本文はマスキング後だけが保存されている）。
	quarantined := map[string]bool{}
	if len(msgs) > 0 {
		ids := make([]string, 0, len(msgs))
		for _, m := range msgs {
			ids = append(ids, m.ID.String())
		}
		if rows, err := s.q.ListQuarantinedHealthSourceIDs(r.Context(), db.ListQuarantinedHealthSourceIDsParams{
			SourceKind: "coaching_message", SourceIds: ids,
		}); err == nil {
			for _, id := range rows {
				quarantined[id] = true
			}
		}
	}
	out := make([]map[string]any, 0, len(msgs))
	visibleMessages := make([]db.CoachingMessage, 0, len(msgs))
	for _, m := range msgs {
		if historyOnly {
			if m.Body == "" && len(m.Menu) == 0 {
				continue
			}
			m.VideoPublicID = nil
		}
		visibleMessages = append(visibleMessages, m)
		item := withoutPurgedVideo(s.coachingMessageJSON(m, viewer, viewerRole), historyOnly || blocked[m.ID.String()])
		if quarantined[m.ID.String()] {
			item["health_review"] = map[string]any{"status": "quarantined"}
		}
		out = append(out, item)
	}
	s.withCoachingMessageTranslations(r.Context(), ct, visibleMessages, out)
	canExport, err := s.coachingTextExportAllowed(r.Context(), ct, viewerRole)
	if err != nil {
		MapDBError(w, err)
		return
	}
	deadline := chatClosesAt(ct)
	readOnly := chatEnded(ct, now)
	if readOnly && viewerRole == "requester" && deadline != nil && !historyOnly {
		deadline = latestRetentionDate(retentionAfter(*deadline, retentionDefaultDays*retentionDay),
			latestRetentionDate(root.effectiveUntil("player"), root.effectiveUntil("coach")))
	}
	w.Header().Set("Cache-Control", "no-store")
	JSON(w, http.StatusOK, map[string]any{"messages": out, "view_closed": false, "view_until": deadline, "can_export": canExport, "read_only": readOnly, "retention_held": root.Held})
}

func (s *Server) listCoachingMessages(w http.ResponseWriter, r *http.Request) {
	me, ct, role, ok := s.contractParty(w, r)
	if !ok {
		return
	}
	s.writeCoachingMessages(w, r, ct, me.ID, role)
}

type coachingMessageReq struct {
	ReviewSubmissionID *uuid.UUID `json:"review_submission_id"`
	Body               string     `json:"body"`
	VideoPublicID      string     `json:"video_public_id"`
	Menu               *planMenu  `json:"menu"`
}

func (s *Server) createCoachingMessage(w http.ResponseWriter, r *http.Request) {
	me, ct, role, ok := s.contractParty(w, r)
	if !ok {
		return
	}
	s.sendCoachingMessage(w, r, ct, &me.ID, role)
}

// sendCoachingMessage は1通を送る。送れるのは申し込んだ本人とコーチだけ（保護者は読むだけ）。
func (s *Server) sendCoachingMessage(w http.ResponseWriter, r *http.Request, ct db.CoachingContract, sender *uuid.UUID, role string) {
	if role != "requester" && role != "coach" || sender == nil {
		Error(w, http.StatusForbidden, "forbidden", "保護者のページからは、やりとりを見ることだけができます")
		return
	}
	switch {
	case ct.Status == "active" && !chatEnded(ct, time.Now()):
	case ct.Status == "suspended":
		Error(w, http.StatusConflict, "conflict", "運営が確認のため、やりとりを止めています")
		return
	default:
		Error(w, http.StatusConflict, "conflict", "期間中だけ送れます。契約が終わると、やりとりは見られなくなります")
		return
	}
	var req coachingMessageReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	req.Body = strings.TrimSpace(req.Body)
	fields := map[string]string{}
	if n := len([]rune(req.Body)); n > maxMessageRunes {
		fields["body"] = "2000文字以内で入力してください"
	}
	if req.Menu != nil {
		if role != "coach" {
			fields["menu"] = "メニューはコーチだけが送れます"
		} else if e := req.Menu.normalize(); e != "" {
			fields["menu"] = e
		}
	}
	if req.VideoPublicID != "" {
		if role == "guardian" {
			fields["video_public_id"] = "保護者のページからは動画を送れません"
		} else if !cloudinary.ValidCoachingPublicID(req.VideoPublicID) {
			fields["video_public_id"] = "動画を選び直してください"
		}
	}
	if req.Body == "" && req.VideoPublicID == "" && req.Menu == nil {
		fields["body"] = "メッセージを入力してください"
	}
	if len(fields) > 0 {
		FieldError(w, fields)
		return
	}
	text := req.Body
	if req.Menu != nil {
		text += "\n" + req.Menu.text()
	}
	if looksLikeContact(text) {
		// 回数はアカウントごとに数える。保護者はアカウントがないので数えない。
		if sender != nil {
			if err := s.q.CountBlockedContact(r.Context(), db.CountBlockedContactParams{ContractID: ct.ID, ProfileID: *sender}); err != nil {
				MapDBError(w, err)
				return
			}
		}
		Error(w, http.StatusUnprocessableEntity, "contact_blocked", "連絡先（URL・メールアドレス・SNS の ID・電話番号など）は送れません。TrackTalk の外でのやりとりは規約で禁止されています")
		return
	}
	// A14: 本文は健康情報フィルタを通し、検知時はマスキング後だけを保存する。
	healthOutcome := scanHealthTextField("body", &req.Body)
	var videoID *string
	if req.VideoPublicID != "" {
		if !s.coachingVideoFree(w, r, req.VideoPublicID, "video_public_id") {
			return
		}
		if sender == nil || !s.uploadIssuedToMe(w, r, *sender, req.VideoPublicID, "video_public_id", "動画") {
			if sender == nil {
				FieldError(w, map[string]string{"video_public_id": "動画を選び直してください"})
			}
			return
		}
		if err := s.cloud.CoachingVideoReady(r.Context(), req.VideoPublicID); err != nil {
			writeAssetReadyError(w, err, "動画")
			return
		}
		videoID = &req.VideoPublicID
	}
	var menu []byte
	if req.Menu != nil {
		var err error
		if menu, err = json.Marshal(req.Menu); err != nil {
			Error(w, http.StatusInternalServerError, "internal_error", "サーバーエラーが発生しました")
			return
		}
	}
	var m db.CoachingMessage
	err := s.tx(r.Context(), func(q *db.Queries) error {
		current, err := q.LockConsultationContract(r.Context(), ct.ID)
		if err != nil {
			return err
		}
		if current.Status != "active" {
			return &ticketRuleError{"contract_closed", "期間中だけ送れます"}
		}
		support := current.FulfillmentVersion == 1
		if support {
			if err := supportWritable(current, false); err != nil {
				return err
			}
			if current.StartsAt != nil && time.Now().Before(*current.StartsAt) {
				return &ticketRuleError{"support_not_started", "支援開始日からメッセージを送れます"}
			}
			if req.ReviewSubmissionID != nil && (role != "coach" || req.Body == "" && videoID == nil) {
				return &ticketRuleError{"invalid_review_answer", "動画への回答は担当コーチが文章または動画で送ってください"}
			}
		} else if req.ReviewSubmissionID != nil {
			return &ticketRuleError{"invalid_review_answer", "この契約は動画ごとの回答管理に対応していません"}
		}
		if role == "requester" && videoID != nil && current.ServiceType != nil && current.VideoReviews != nil && *current.VideoReviews > 0 {
			used, err := q.CountContractVideoSubmissions(r.Context(), ct.ID)
			if err != nil {
				return err
			}
			if used >= int32(*current.VideoReviews) {
				return &ticketRuleError{"video_limit", "プランの動画への回答回数を使い切りました。追加相談から送信できます"}
			}
		}
		if err := lockUnusedCoachingVideo(r.Context(), q, videoID, nil); err != nil {
			return err
		}
		m, err = q.CreateCoachingMessage(r.Context(), db.CreateCoachingMessageParams{
			ID:            uuid.New(),
			ContractID:    ct.ID,
			SenderID:      sender,
			SenderRole:    role,
			Body:          req.Body,
			VideoPublicID: videoID,
			Menu:          menu,
		})
		if err == nil && support {
			if role == "requester" && videoID != nil {
				err = q.CreateSupportVideo(r.Context(), db.CreateSupportVideoParams{QuestionID: m.ID, ContractID: ct.ID})
			}
			if err == nil && req.ReviewSubmissionID != nil {
				n, e := q.AnswerSupportVideo(r.Context(), db.AnswerSupportVideoParams{QuestionID: *req.ReviewSubmissionID, ContractID: ct.ID, AnswerID: &m.ID})
				if e != nil {
					return e
				}
				if n != 1 {
					return &ticketRuleError{"review_already_answered", "この動画は回答済みか、別の契約の動画です"}
				}
				err = q.SetMessageReviewSubmission(r.Context(), db.SetMessageReviewSubmissionParams{ID: m.ID, ReviewSubmissionID: req.ReviewSubmissionID})
				m.ReviewSubmissionID = req.ReviewSubmissionID
			}
		}
		if err != nil {
			return err
		}
		if healthOutcome.detected() && sender != nil {
			if _, err := quarantineHealthText(r.Context(), q, "coaching_message", m.ID.String(), ct.ID.String(), *sender, healthOutcome, time.Now()); err != nil {
				return err
			}
		}
		// 選手発チャットは契約申込時の同意の範囲内。最終提供だけ進める（本体 #1557。
		// 国内コーチでは記録が無いので何もしない）。
		if role == "requester" {
			if err := q.TouchForeignProvision(r.Context(), db.TouchForeignProvisionParams{
				RefType: "contract", RefID: ct.ID, CoachID: ct.CoachID, DataItems: []string{"chat_messages"},
			}); err != nil {
				return err
			}
		}
		if role != "requester" || videoID == nil || !ct.StartOnFirstVideo {
			return nil
		}
		// 最初の動画から数えるプランは、利用者の最初の動画が届いた時から期間を数え直す。
		return q.StartCoachingClock(r.Context(), ct.ID)
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		Error(w, http.StatusConflict, "conflict", "この動画はもう送っています")
		return
	}
	if err != nil {
		writeCheckoutError(w, err)
		return
	}
	// 中身は通知に載せない。保護者にはメッセージごとの通知はしない。
	body := "「" + ct.PlanTitle + "」のやりとり欄を開いてください"
	tag := "contract-msg-" + ct.ID.String()
	toRequester := push.Message{Title: "コーチからメッセージが届きました", Body: body, URL: "/coaching/personal/" + ct.ID.String(), Tag: tag}
	toCoach := push.Message{Title: "パーソナル指導に新しいメッセージ", Body: body, URL: "/coaching/personal/" + ct.ID.String(), Tag: tag}
	if healthOutcome.detected() {
		// 審査中は相手へ通知せず、運営へ内容なしで知らせる。
		s.notifyAdminsHealthReview(r.Context(), healthOutcome.Level)
	}
	switch role {
	case "requester":
		if !healthOutcome.detected() {
			s.notify(r.Context(), ct.CoachID, notifyCoaching, toCoach, 24*time.Hour)
		}
	case "coach":
		if !healthOutcome.detected() {
			s.notify(r.Context(), ct.RequesterID, notifyCoaching, toRequester, 24*time.Hour)
		}
	case "guardian":
		toRequester.Title = "保護者がメッセージを送りました"
		toCoach.Title = "保護者からメッセージが届きました"
		s.notify(r.Context(), ct.RequesterID, notifyCoaching, toRequester, 24*time.Hour)
		s.notify(r.Context(), ct.CoachID, notifyCoaching, toCoach, 24*time.Hour)
	}
	viewer := uuid.Nil
	if sender != nil {
		viewer = *sender
	}
	// 送った文とメニューを訳す（海外コーチのときだけ。失敗しても送信は成功のまま）。
	// 審査中は翻訳へ渡さない。
	if !healthOutcome.detected() {
		s.translateCoachingMessageAfterWrite(r.Context(), ct, m)
	}
	out := s.coachingMessageJSON(m, viewer, role)
	if healthOutcome.detected() {
		out["health_review"] = map[string]any{"status": "quarantined", "level": string(healthOutcome.Level)}
	}
	s.withCoachingMessageTranslations(r.Context(), ct, []db.CoachingMessage{m}, []map[string]any{out})
	JSON(w, http.StatusCreated, map[string]any{"message": out})
}

func (s *Server) rateCoachingContract(w http.ResponseWriter, r *http.Request) {
	me, ct, role, ok := s.contractParty(w, r)
	if !ok {
		return
	}
	if role != "requester" {
		Error(w, http.StatusForbidden, "forbidden", "申し込んだ人だけが評価できます")
		return
	}
	var req struct {
		Stars int `json:"stars"`
	}
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	if req.Stars < 1 || req.Stars > 5 {
		FieldError(w, map[string]string{"stars": "★を1〜5で選んでください"})
		return
	}
	rt, err := s.q.RateCoachingContract(r.Context(), db.RateCoachingContractParams{Stars: int16(req.Stars), ContractID: ct.ID, RequesterID: me.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusConflict, "conflict", "期間が終わったあとに1回だけ評価できます")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"rating": map[string]any{"stars": rt.Stars, "rated_at": rt.RatedAt}})
}

// coachingVideoFree は、非公開動画の ID がまだどこにも使われていないかを見る。使われていたらエラーを書いて false を返す。
// アップロードした本人しか知らない ID だけを受け付け、他人の動画の流用を防ぐ。
func (s *Server) coachingVideoFree(w http.ResponseWriter, r *http.Request, publicID, field string) bool {
	inUse, err := coachingVideoInUse(r.Context(), s.q, publicID)
	if err != nil {
		MapDBError(w, err)
		return false
	}
	if inUse {
		FieldError(w, map[string]string{field: "この動画は使えません。動画を選び直してください"})
		return false
	}
	return true
}

func coachingVideoInUse(ctx context.Context, q *db.Queries, publicID string) (bool, error) {
	used, err := q.CoachingVideoInUse(ctx, publicID)
	if err != nil || used {
		return used, err
	}
	return q.USDCheckoutUsesVideo(ctx, publicID)
}

// 動画は複数の種類の会話に同時利用させない。参照確認と保存を同じロック内で行う。
func lockUnusedCoachingVideo(ctx context.Context, q *db.Queries, id, retained *string) error {
	if id == nil {
		return nil
	}
	if err := q.LockCoachingVideo(ctx, *id); err != nil {
		return err
	}
	if retained != nil && *retained == *id {
		return nil
	}
	used, err := coachingVideoInUse(ctx, q, *id)
	if err != nil {
		return err
	}
	if used {
		return &ticketRuleError{"video_in_use", "この動画は使用済みです。別の動画を選んでください"}
	}
	return nil
}

// exportCoachingMessages は、閲覧できるやりとりの文章とメニューをテキストで渡す。
func (s *Server) exportCoachingMessages(w http.ResponseWriter, r *http.Request) {
	_, ct, role, ok := s.contractParty(w, r)
	if !ok {
		return
	}
	allowed, err := s.coachingTextExportAllowed(r.Context(), ct, role)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if !allowed {
		Error(w, http.StatusForbidden, "forbidden", "このやりとりはダウンロードできません")
		return
	}
	now := time.Now()
	visible, err := s.messagesVisible(r.Context(), ct, role, now)
	if err == nil && !visible && chatEnded(ct, now) && ct.MessagesPurgedAt == nil {
		visible, err = s.endedTextVisible(r.Context(), ct.TextRetentionPolicy, ct.EndsAt)
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	ended := chatEnded(ct, now)
	consultations, err := s.contractTextConsultations(r.Context(), ct.ID, ct.RequesterID, ct.EndsAt, ended, role)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if !visible && len(consultations) == 0 {
		Error(w, http.StatusConflict, "conflict", "このやりとりはもう見られません")
		return
	}
	var msgs []db.CoachingMessage
	if visible && r.URL.Query().Get("scope") != "consultations" {
		msgs, err = s.q.ListCoachingMessages(r.Context(), ct.ID)
		if err != nil {
			MapDBError(w, err)
			return
		}
		for i := range msgs {
			if ended {
				msgs[i].VideoPublicID = nil
			}
		}
	}
	for _, consultation := range consultations {
		msgs = appendConsultationText(msgs, consultation)
	}
	writeCoachingTextExport(w, r, ct.ID, ct.PlanTitle, ct.EndsAt, msgs)
}

func writeCoachingTextExport(w http.ResponseWriter, r *http.Request, id uuid.UUID, title string, endsAt *time.Time, msgs []db.CoachingMessage) {
	// 枠組み（見出し・発言者ラベル・日時・マーカー）だけを表示言語に合わせる（本体 #1295）。
	// Web が lang=en を渡したときだけ英語にし、本文・メニュー本文などの利用者が書いた内容は原文のまま。
	en := r.URL.Query().Get("lang") == "en"
	labels := map[string]string{"requester": "選手", "coach": "コーチ", "guardian": "保護者"}
	dateTime := jstDateTime
	header := "TrackTalk やりとりの記録\n"
	untilLabel := "契約終了: "
	videoMark := "［動画］\n"
	menuMark := "［メニュー］"
	if en {
		labels = map[string]string{"requester": "Player", "coach": "Coach", "guardian": "Guardian"}
		dateTime = func(t time.Time) string { return t.In(jst.Zone).Format("Jan 2, 2006, 3:04 PM") }
		header = "TrackTalk conversation record\n"
		untilLabel = "Contract end: "
		videoMark = "[Video]\n"
		menuMark = "[Menu] "
	}
	sort.SliceStable(msgs, func(i, j int) bool { return msgs[i].CreatedAt.Before(msgs[j].CreatedAt) })
	var b strings.Builder
	b.WriteString(header + title + "\n")
	if endsAt != nil {
		b.WriteString(untilLabel + dateTime(*endsAt) + "\n")
	}
	for _, m := range msgs {
		if m.Body == "" && m.VideoPublicID == nil && len(m.Menu) == 0 {
			continue
		}
		b.WriteString("\n---\n" + dateTime(m.CreatedAt) + " " + labels[m.SenderRole] + "\n")
		if m.Body != "" {
			b.WriteString(m.Body + "\n")
		}
		if m.VideoPublicID != nil {
			b.WriteString(videoMark)
		}
		if len(m.Menu) > 0 {
			var menu planMenu
			if json.Unmarshal(m.Menu, &menu) == nil {
				b.WriteString(menuMark + menu.text() + "\n")
			}
		}
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="tracktalk-chat-`+id.String()[:8]+`.txt"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(b.String()))
}
