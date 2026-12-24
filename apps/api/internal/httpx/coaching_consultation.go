package httpx

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/cloudinary"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/push"
	"github.com/jackc/pgx/v5"
)

type consultationRoom struct {
	id       uuid.UUID
	review   *db.ReviewRequest
	contract *db.CoachingContract
	owner    uuid.UUID
	coach    *uuid.UUID
	minor    bool
}

func (room consultationRoom) path(coach bool) string {
	if room.contract != nil {
		return "/coaching/personal/" + room.id.String()
	}
	if coach {
		return "/coach/requests/" + room.id.String()
	}
	return "/coaching/requests/" + room.id.String()
}
func consultationParent(c db.CoachingConsultation) (uuid.UUID, bool) {
	if c.ReviewRequestID != nil {
		return *c.ReviewRequestID, true
	}
	if c.ContractID != nil {
		return *c.ContractID, false
	}
	return uuid.Nil, false
}
func (s *Server) consultationRoot(ctx context.Context, q *db.Queries, id uuid.UUID, review bool) (consultationRoom, error) {
	room := consultationRoom{id: id}
	if review {
		r, err := q.GetReviewRequest(ctx, id)
		if err != nil {
			return room, err
		}
		room.review = &r
		room.owner = r.RequesterID
		room.coach = r.CoachID
	} else {
		c, err := q.GetCoachingContract(ctx, id)
		if err != nil {
			return room, err
		}
		room.contract = &c
		room.owner = c.RequesterID
		room.coach = &c.CoachID
		room.minor = c.Minor
	}
	return room, nil
}

// フォーム添削の追加質問は都度払いのみ（funding は常に "cash"）。
// 18歳未満の都度払いは本人が自分で払い、送る時と支払い画面を作る時に購入のたびの宣言を確かめる（minor_purchase.go）。
func (s *Server) consultationRoomAccess(w http.ResponseWriter, r *http.Request) (consultationRoom, string, bool) {
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return consultationRoom{}, "", false
	}
	review := strings.Contains(r.URL.Path, "/requests/") || strings.Contains(r.URL.Path, "/reviews/")
	room, err := s.consultationRoot(r.Context(), s.q, id, review)
	if err != nil {
		MapDBError(w, err)
		return room, "", false
	}
	if chi.URLParam(r, "token") != "" {
		minor, ok := s.guardianMinor(w, r)
		if !ok {
			return room, "", false
		}
		if room.review != nil {
			records, err := s.q.ListRoomConsultations(r.Context(), db.ListRoomConsultationsParams{ReviewRequestID: &room.id})
			if err != nil {
				MapDBError(w, err)
				return room, "", false
			}
			for _, record := range records {
				if record.Minor {
					room.minor = true
					break
				}
			}
		}
		if room.owner != minor || !room.minor {
			Error(w, 404, "not_found", "見つかりませんでした")
			return room, "", false
		}
		return room, "guardian", true
	}
	p, ok := s.requireProfile(w, r)
	if !ok {
		return room, "", false
	}
	if p.ID == room.owner {
		return room, "requester", true
	}
	if room.coach != nil && *room.coach == p.ID {
		// 担当であっても、いまも承認済みのコーチでなければ部屋は見せない（依頼・契約のやりとりと同じ確認）。
		if !s.requireCurrentCoach(w, r, p.ID, "承認されたコーチだけが追加質問を確認できます") {
			return room, "", false
		}
		return room, "coach", true
	}
	Error(w, 404, "not_found", "見つかりませんでした")
	return room, "", false
}

// consultationReachedCoach は、この追加質問・追加相談がコーチに届いたことがあるか。
// コーチに見せるのは、支払い（都度払い）が一度でも成立したものだけ。いまの状態だけで決めると、
// 下書きや支払い待ちのまま取り下げた・期限が切れたもの（cancelled／expired）までコーチに見えてしまう。
// 支払いが成立すると respond_by が入る（MarkConsultationPaid）ので、それを印にする。
func consultationReachedCoach(c db.CoachingConsultation) bool {
	switch c.Status {
	case "draft", "awaiting_payment":
		return false
	case "cancelled":
		return c.RespondBy != nil
	case "expired":
		// 期限切れでも、コーチに届いた後の期限切れだけを見せる。支払いが期限の後に届いて、そのまま返金で
		// 終わったものはコーチに届いていないので見せない。試行回数の判定（reviewConsultationAttempted）と
		// 同じ基準を使って、2つの判定が将来ずれないようにする。
		return consultationDeliveredThenExpired(c)
	}
	return true
}

func (s *Server) consultationParty(w http.ResponseWriter, r *http.Request) (db.CoachingConsultation, string, bool) {
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return db.CoachingConsultation{}, "", false
	}
	c, err := s.q.GetConsultation(r.Context(), id)
	if err != nil {
		MapDBError(w, err)
		return c, "", false
	}
	if chi.URLParam(r, "token") != "" {
		owner, ok := s.guardianMinor(w, r)
		if !ok {
			return c, "", false
		}
		if c.RequesterID == nil || *c.RequesterID != owner || !c.Minor {
			Error(w, 404, "not_found", "見つかりませんでした")
			return c, "", false
		}
		return c, "guardian", true
	}
	p, ok := s.requireProfile(w, r)
	if !ok {
		return c, "", false
	}
	if c.RequesterID == nil {
		Error(w, 404, "not_found", "見つかりませんでした")
		return c, "", false
	}
	if *c.RequesterID == p.ID {
		return c, "requester", true
	}
	if c.CoachID != nil && *c.CoachID == p.ID && consultationReachedCoach(c) {
		return c, "coach", true
	}
	Error(w, 404, "not_found", "見つかりませんでした")
	return c, "", false
}

// consultationSendOpen は、この追加質問・追加相談の送信系（質問の送信・支払い・コーチの回答）を開けているか。
// 動画添削のあとの追加質問は一方通行の単発の相談なので専用の CoachingConsultation で、契約の相談は
// 有料の1対1のやりとりとして CoachingMessaging で切り替える。
func (s *Server) consultationSendOpen(c db.CoachingConsultation) bool {
	if c.ReviewRequestID != nil {
		return s.cfg.CoachingConsultation
	}
	return s.cfg.CoachingMessaging
}
func (s *Server) requireConsultationSend(w http.ResponseWriter, c db.CoachingConsultation) bool {
	if s.consultationSendOpen(c) {
		return true
	}
	if c.ReviewRequestID != nil {
		Error(w, http.StatusConflict, "consultation_closed_for_now", "追加質問の受付は準備中です")
	} else {
		Error(w, http.StatusConflict, "messaging_closed", "メッセージのやりとりは準備中です")
	}
	return false
}

// consultationDeliveredThenExpired は、期限切れがコーチに届いた後のものかを保存済みの実績で判定する。
// 都度払いは MarkConsultationPaid が paid_at を保存する。期限後の入金では同じ SQL・同じ now() で
// closed_at も保存するので両者が等しい。通常の送達後の終了は paid_at より後になる。
// 廃止前のチケット払いの過去記録（funding='ticket'）は、送信が成功した場合だけ respond_by が入る。
// 期限からの逆算をしないため、旧48時間・新24時間の行で同じ判定になり、保存済み期限も変えない。
func consultationDeliveredThenExpired(c db.CoachingConsultation) bool {
	if c.RespondBy == nil || c.ClosedAt == nil {
		return false
	}
	if c.Funding == "ticket" {
		return true
	}
	return c.PaidAt != nil && c.ClosedAt.After(*c.PaidAt)
}

// reviewConsultationAttempted は、動画添削のあとの追加質問が「試行」に数えるものか。
// 支払いを終えてコーチに届いたものだけを数え、下書き・支払い前の取り下げや期限切れは数えない。
// 期限切れのうち、届いた後の受諾・回答の期限切れは数える。支払いが期限の後に届いて、そのまま返金で終わったもの
// （届けた時刻と終了の時刻が同じ）はコーチに届いていないので数えない。
func reviewConsultationAttempted(c db.CoachingConsultation) bool {
	switch c.Status {
	case "offered", "in_review", "answered", "declined":
		return true
	case "expired":
		return consultationDeliveredThenExpired(c)
	}
	return false
}

// reviewConsultationLimit は、動画添削のあとの追加質問の回数の上限を確かめる。1つの添削につき1回（質問1回と回答1回）。
// 回答に至らず終わった（辞退・期限切れで返金した）ときだけ、もう1回まで買い直せる。回答が1件でもあれば買えない。
// 部屋の表示・下書きの保存・送信のどれも consultationOffer を通るので、ここで3か所とも同じ判定になる。
func reviewConsultationLimit(ctx context.Context, q *db.Queries, reviewID uuid.UUID) error {
	rows, err := q.ListRoomConsultations(ctx, db.ListRoomConsultationsParams{ReviewRequestID: &reviewID})
	if err != nil {
		return err
	}
	attempts := 0
	for _, c := range rows {
		if c.Status == "answered" {
			return &ticketRuleError{"consultation_limit", "この添削の追加質問は回答済みです。追加質問は1つの添削につき1回までです"}
		}
		if reviewConsultationAttempted(c) {
			attempts++
		}
	}
	if attempts >= 2 {
		return &ticketRuleError{"consultation_limit", "この添削の追加質問は、買い直しの1回を含めて上限に達しました"}
	}
	return nil
}

const contractConsultationSalesEnded = "継続プランの追加相談は販売を終了しました"

func (s *Server) requireContractConsultationSales(w http.ResponseWriter, contract bool) bool {
	if contract && !s.cfg.ContractConsultationSales {
		writeCheckoutError(w, &ticketRuleError{"consultation_sales_ended", contractConsultationSalesEnded})
		return false
	}
	return true
}

// 販売終了前の契約では、期間内の含有分を通常チャットで使っていた。
func (s *Server) consultationOffer(ctx context.Context, q *db.Queries, room consultationRoom) (int32, int16, bool, error) {
	if room.contract != nil && !s.cfg.ContractConsultationSales {
		return 0, 0, false, &ticketRuleError{"consultation_sales_ended", contractConsultationSalesEnded}
	}
	if room.review != nil && !s.cfg.ReviewConsultationSales {
		// 1回プランの追加質問は販売を終了した（本体 #984）。
		return 0, 0, false, &ticketRuleError{"consultation_sales_ended", "スタンダードの追加質問は販売を終了しました"}
	}
	if room.review != nil {
		if err := reviewConsultationLimit(ctx, q, room.id); err != nil {
			return 0, 0, false, err
		}
	}
	if room.coach == nil {
		return 0, 0, false, &ticketRuleError{"coach_unavailable", "担当コーチがいないため追加相談は購入できません"}
	}
	cp, err := q.GetCoachProfile(ctx, *room.coach)
	if err != nil {
		return 0, 0, false, err
	}
	if cp.Status != "approved" || !s.payoutsReady(cp) {
		return 0, 0, false, &ticketRuleError{"coach_unavailable", "このコーチは追加相談を受け付けていません"}
	}
	if room.review != nil {
		rr := room.review
		if rr.Status != "returned" {
			return 0, 0, false, &ticketRuleError{"consultation_unavailable", "添削の返却・補足回答を待ってから相談できます"}
		}
		if !cp.OnDuty {
			return 0, 0, false, &ticketRuleError{"coach_unavailable", "このコーチは現在受付を停止しています"}
		}
		rs, err := q.GetReviewResponse(ctx, rr.ID)
		if err != nil {
			return 0, 0, false, err
		}
		if rr.Status != "returned" || rs.HiddenAt != nil {
			return 0, 0, false, &ticketRuleError{"consultation_unavailable", "添削の返却・補足回答を待ってから相談できます"}
		}
		return reviewConsultationPriceYen, reviewSharePercent, false, nil
	}
	c := room.contract
	if c.MessagesPurgedAt != nil || c.Status == "refunded" || c.Status == "suspended" {
		return 0, 0, false, &ticketRuleError{"consultation_unavailable", "この契約では追加相談を購入できません"}
	}
	if c.ServiceType != nil && *c.ServiceType == "competition_support" {
		return 0, 0, false, &ticketRuleError{"consultation_unavailable", "1ヶ月プランに追加相談はありません。期間中のやりとりは通常のチャットをご利用ください"}
	}
	if c.AdditionalConsultationPriceYen == nil {
		return 0, 0, false, &ticketRuleError{"consultation_unavailable", "この契約には追加相談の料金が設定されていません"}
	}
	plan, err := q.GetCoachingPlan(ctx, db.GetCoachingPlanParams{ID: c.PlanID, CoachID: c.CoachID})
	if err != nil {
		return 0, 0, false, err
	}
	if !plan.Published {
		return 0, 0, false, &ticketRuleError{"coach_unavailable", "このコーチはこのプランの受付を停止しています"}
	}
	requiresVideo := false
	switch c.Status {
	case "ended":
	case "active":
		if c.ServiceType == nil || c.VideoReviews == nil || *c.VideoReviews == 0 {
			return 0, 0, false, &ticketRuleError{"included_in_plan", "期間内の相談は通常のチャットをご利用ください"}
		}
		used, err := q.CountContractVideoSubmissions(ctx, c.ID)
		if err != nil {
			return 0, 0, false, err
		}
		if used < int32(*c.VideoReviews) {
			return 0, 0, false, &ticketRuleError{"included_in_plan", "プランに含まれる動画への回答が残っています。通常のチャットをご利用ください"}
		}
		requiresVideo = true
	default:
		return 0, 0, false, &ticketRuleError{"consultation_unavailable", "指導開始後または終了後に相談できます"}
	}
	return *c.AdditionalConsultationPriceYen, 100 - personalFeePercent, requiresVideo, nil
}
func (s *Server) consultationJSON(c db.CoachingConsultation) map[string]any {
	out := map[string]any{"id": c.ID, "request_key": c.RequestKey, "status": c.Status, "funding": c.Funding, "price_yen": c.PriceYen, "payment_state": c.PaymentState, "refunded_yen": c.RefundedYen, "payer": consultationPayer(c),
		"minor": c.Minor, "question": c.Question, "answer": c.Answer, "video_public_id": c.VideoPublicID, "video_url": nil, "answer_video_url": nil,
		"clarify_body": c.ClarifyBody, "clarification": c.Clarification, "clarify_requested_at": c.ClarifyRequestedAt, "clarified_at": c.ClarifiedAt,
		"respond_by": c.RespondBy, "answer_by": c.AnswerBy, "answered_at": c.AnsweredAt, "created_at": c.CreatedAt, "expires_at": c.ExpiresAt,
		"purged": c.PurgedAt != nil, "hidden": c.HiddenAt != nil, "videos_purged": c.VideosPurgedAt != nil}
	// 海外コーチとのやり取りの訳（本体 #916）。withConsultationTranslations が入れ、無い・古い・対象外のときは null。
	setConsultationTranslationKeys(out)
	if c.HiddenAt != nil || c.PurgedAt != nil {
		out["question"] = ""
		out["answer"] = ""
		out["video_public_id"] = nil
		out["clarify_body"] = nil
		out["clarification"] = nil
		return out
	}
	if c.VideosPurgedAt != nil {
		return out
	}
	if c.VideoPublicID != nil {
		out["video_url"] = s.coachingPlaybackURL(*c.VideoPublicID)
	}
	if c.AnswerVideoPublicID != nil {
		out["answer_video_url"] = s.coachingPlaybackURL(*c.AnswerVideoPublicID)
	}
	return out
}

// consultationJSONFor は、見る人の役割に合わせた応答。コーチには支払いの状態・支払う人・重複防止のキー・未成年かどうかを見せない
// （コーチの対応に使わない項目）。選手・保護者・管理側の応答は変えない。
func (s *Server) consultationJSONFor(c db.CoachingConsultation, role string) map[string]any {
	out := s.consultationJSON(c)
	if role == "coach" {
		for _, k := range []string{"payer", "payment_state", "refunded_yen", "request_key", "minor"} {
			delete(out, k)
		}
	}
	return out
}

// consultationOut は、1件の追加質問を見る人の役割に合わせて返し、訳を足す。
func (s *Server) consultationOut(ctx context.Context, c db.CoachingConsultation, role string) map[string]any {
	out := s.consultationJSONFor(c, role)
	if err := s.filterConsultationPlayback(ctx, out, c.ID, role); err != nil {
		out["video_url"], out["answer_video_url"], out["video_public_id"] = nil, nil, nil
	}
	s.withConsultationTranslations(ctx, []db.CoachingConsultation{c}, []map[string]any{out})
	return out
}

func (s *Server) listConsultationRoom(w http.ResponseWriter, r *http.Request) {
	room, role, ok := s.consultationRoomAccess(w, r)
	if !ok {
		return
	}
	// 表示停止中の依頼の追加質問は、本文・動画・訳を選手・コーチ・保護者のだれにも見せない（依頼本体の
	// heldReviewJSON と同じ扱い）。一覧は空で返し、購入もできない形にする。
	held := consultationRoomHeld(room)
	if held {
		w.Header().Set("Cache-Control", "no-store")
		out := map[string]any{"consultations": []map[string]any{}, "role": role, "price_yen": 0, "can_purchase": false,
			"block_reason": heldConsultationReason, "requires_video": false, "coach_id": nil, "funding": "cash",
			"sales_ended": false, "health_hold": true, "translation_consent_prompt": nil}
		if role != "coach" {
			out["minor"] = room.minor
		}
		JSON(w, 200, out)
		return
	}
	params := db.ListRoomConsultationsParams{}
	if room.review != nil {
		params.ReviewRequestID = &room.id
	} else {
		params.ContractID = &room.id
	}
	rows, err := s.q.ListRoomConsultations(r.Context(), params)
	if err != nil {
		MapDBError(w, err)
		return
	}
	items := []map[string]any{}
	kept := []db.CoachingConsultation{}
	for _, c := range rows {
		if c.RequesterID == nil {
			continue
		}
		historyOnly := room.contract != nil && chatEnded(*room.contract, time.Now())
		if historyOnly {
			visible, err := s.endedTextVisible(r.Context(), c.TextRetentionPolicy, room.contract.EndsAt)
			if err != nil {
				MapDBError(w, err)
				return
			}
			if !visible {
				continue
			}
		}
		if role != "requester" && c.Status == "draft" {
			continue
		}
		if role == "coach" && !consultationReachedCoach(c) {
			continue
		}
		if role == "guardian" && !c.Minor {
			continue
		}
		item := s.consultationJSONFor(c, role)
		if err := s.filterConsultationPlayback(r.Context(), item, c.ID, role); err != nil {
			MapDBError(w, err)
			return
		}
		// フォーム添削の追加質問は運営者がコーチに委託するので、コーチには取引条件を見せる。
		if role == "coach" && room.review != nil && c.CoachID != nil {
			if err := s.attachConsultationWorkOrder(r.Context(), item, c); err != nil {
				MapDBError(w, err)
				return
			}
		}
		items = append(items, item)
		kept = append(kept, c)
	}
	s.withConsultationTranslations(r.Context(), kept, items)
	price, _, requiresVideo, offerErr := s.consultationOffer(r.Context(), s.q, room)
	funding := "cash"
	reason := ""
	if offerErr != nil {
		var ruleErr *ticketRuleError
		if errors.As(offerErr, &ruleErr) {
			reason = ruleErr.message
		} else {
			MapDBError(w, offerErr)
			return
		}
	}
	var coachID any
	if room.coach != nil {
		coachID = *room.coach
	}
	out := map[string]any{"consultations": items, "role": role, "price_yen": price, "can_purchase": offerErr == nil && role == "requester",
		"block_reason": reason, "requires_video": requiresVideo, "coach_id": coachID, "funding": funding,
		"sales_ended": room.contract != nil && !s.cfg.ContractConsultationSales,
		// 依頼した本人が18歳未満か。動画添削のあとの相談をその場で払うときは、購入のたびの宣言が要る。
		"minor": room.minor}
	if role == "coach" {
		// コーチの対応には使わないので載せない。
		delete(out, "minor")
	} else if room.coach != nil {
		// 海外コーチへの特定同意の表示に使う担当コーチの表示名と所在国（本体 #1557）。
		if name, country, err := coachDisplayNameFor(r.Context(), s.q, *room.coach); err == nil {
			out["coach_display_name"] = name
			out["coach_country_code"] = country
		}
		// 翻訳同意の黄色枠を出すかの判定材料（本体 #2023）。
		out["coach_locale"] = s.coachLocaleValue(r.Context(), *room.coach)
	}
	// 進行中の相談で翻訳同意の記録が無いもののうち、最も古い1件への同意取得口（本体 #2023）。
	out["translation_consent_prompt"] = nil
	if role == "requester" {
		var oldest *db.CoachingConsultation
		var prompt map[string]any
		for i := range kept {
			c := kept[i]
			p := s.translationConsentPrompt(r.Context(), room.owner, c.RequesterID, c.CoachID, c.Status,
				translationConsentRef{translationRefConsultation, c.ID}, consultationConsentRefs(c))
			if p != nil && (oldest == nil || c.CreatedAt.Before(oldest.CreatedAt)) {
				oldest, prompt = &kept[i], p
			}
		}
		if prompt != nil {
			out["translation_consent_prompt"] = prompt
		}
	}
	JSON(w, 200, out)
}

func (s *Server) validateConsultationContent(w http.ResponseWriter, r *http.Request, body, video string, owner uuid.UUID, existing *string) (*string, bool) {
	if utf8.RuneCountInString(body) > 2000 || strings.TrimSpace(body) == "" && video == "" {
		FieldError(w, map[string]string{"body": "質問または動画を入力してください（文章は2000文字まで）"})
		return nil, false
	}
	if looksLikeContact(body) {
		Error(w, 422, "contact_blocked", "外部の連絡先は送れません")
		return nil, false
	}
	if video == "" {
		return nil, true
	}
	if !cloudinary.ValidCoachingPublicID(video) {
		FieldError(w, map[string]string{"video_public_id": "動画を選び直してください"})
		return nil, false
	}
	if existing == nil || *existing != video {
		if !s.coachingVideoFree(w, r, video, "video_public_id") {
			return nil, false
		}
	}
	if !s.uploadIssuedToMe(w, r, owner, video, "video_public_id", "動画") {
		return nil, false
	}
	if err := s.cloud.CoachingVideoReady(r.Context(), video); err != nil {
		writeAssetReadyError(w, err, "動画")
		return nil, false
	}
	return &video, true
}
func (s *Server) saveConsultationDraft(w http.ResponseWriter, r *http.Request) {
	room, role, ok := s.consultationRoomAccess(w, r)
	if !ok {
		return
	}
	if role != "requester" {
		Error(w, 403, "forbidden", "相談する本人だけが下書きを保存できます")
		return
	}
	if consultationRoomHeld(room) {
		Error(w, http.StatusConflict, "conflict", heldConsultationReason)
		return
	}
	if !s.requireContractConsultationSales(w, room.contract != nil) {
		return
	}
	var req struct {
		RequestKey    uuid.UUID `json:"request_key"`
		Body          string    `json:"body"`
		VideoPublicID string    `json:"video_public_id"`
		// 海外コーチのときの特定同意（本体 #1557）。下書き保存時に同意があれば記録を作り、
		// 無ければ送信時に求める。下書きの間はコーチに見えないので提供扱いにしない。
		foreignCoachConsentReq
		// 言語が異なるコーチのときの翻訳同意（本体 #2023）。海外コーチ同意と同じ形。
		translationConsentReq
	}
	if err := DecodeJSON(r, &req); err != nil || req.RequestKey == uuid.Nil {
		FieldError(w, map[string]string{"body": "質問を保存し直してください"})
		return
	}
	req.Body = strings.TrimSpace(req.Body)
	previous, prevErr := s.q.GetConsultationByKey(r.Context(), db.GetConsultationByKeyParams{RequesterID: &room.owner, RequestKey: req.RequestKey})
	if prevErr != nil && !errors.Is(prevErr, pgx.ErrNoRows) {
		MapDBError(w, prevErr)
		return
	}
	var existing *string
	if prevErr == nil {
		existing = previous.VideoPublicID
	}
	video, ok := s.validateConsultationContent(w, r, req.Body, req.VideoPublicID, room.owner, existing)
	if !ok {
		return
	}
	var saved db.CoachingConsultation
	err := s.tx(r.Context(), func(q *db.Queries) error {
		if err := q.LockReviewRequester(r.Context(), room.owner); err != nil {
			return err
		}
		if err := q.LockConsultationRoot(r.Context(), room.id); err != nil {
			return err
		}
		fresh, err := s.consultationRoot(r.Context(), q, room.id, room.review != nil)
		if err != nil {
			return err
		}
		price, share, requiresVideo, err := s.consultationOffer(r.Context(), q, fresh)
		if err != nil {
			return err
		}
		if requiresVideo && video == nil {
			return &ticketRuleError{"video_required", "期間内の文章での確認は通常チャットで無料です。追加の動画を選んでください"}
		}
		owner, err := q.GetProfileByID(r.Context(), room.owner)
		if err != nil {
			return err
		}
		if err := s.consultationEligibility(r.Context(), q, owner, fresh.review != nil); err != nil {
			return err
		}
		old, err := q.GetConsultationByKey(r.Context(), db.GetConsultationByKeyParams{RequesterID: &room.owner, RequestKey: req.RequestKey})
		if err == nil {
			parent, _ := consultationParent(old)
			if parent != room.id {
				return &ticketRuleError{"draft_conflict", "別の相談の操作IDは使えません"}
			}
			if old.Status != "draft" {
				sameVideo := old.VideoPublicID == nil && video == nil || old.VideoPublicID != nil && video != nil && *old.VideoPublicID == *video
				if old.Question != req.Body || !sameVideo {
					return &ticketRuleError{"already_submitted", "送信済みの質問は変更できません。部屋を読み直してください"}
				}
				saved = old
				return nil
			}
			if err := lockUnusedCoachingVideo(r.Context(), q, video, old.VideoPublicID); err != nil {
				return err
			}
			saved, err = q.UpdateConsultationDraft(r.Context(), db.UpdateConsultationDraftParams{ID: old.ID, Question: req.Body, VideoPublicID: video})
			if err != nil {
				return err
			}
			if err := s.recordConsultationForeignConsent(r.Context(), q, saved, req.foreignCoachConsentReq); err != nil {
				return err
			}
			return s.recordConsultationTranslationConsent(r.Context(), q, saved, req.translationConsentReq)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err := lockUnusedCoachingVideo(r.Context(), q, video, nil); err != nil {
			return err
		}
		params := db.CreateConsultationDraftParams{ID: uuid.New(), RequesterID: &room.owner, CoachID: fresh.coach, RequestKey: req.RequestKey, Minor: fresh.minor,
			Funding: "cash", PriceYen: price, SharePercent: share, Question: req.Body, VideoPublicID: video}
		if room.review != nil {
			params.ReviewRequestID = &room.id
		} else {
			params.ContractID = &room.id
		}
		saved, err = q.CreateConsultationDraft(r.Context(), params)
		if err != nil {
			return err
		}
		if err := s.recordConsultationForeignConsent(r.Context(), q, saved, req.foreignCoachConsentReq); err != nil {
			return err
		}
		return s.recordConsultationTranslationConsent(r.Context(), q, saved, req.translationConsentReq)
	})
	if err != nil {
		writeCheckoutError(w, err)
		return
	}
	JSON(w, 200, map[string]any{"consultation": s.consultationJSON(saved)})
}

// すべての状態変更は親→相談の順にロックする。購入側は先に本人の支出ロックを取得する。
// errConsultationReviewHeld は、追加質問の元の依頼が表示停止中で、追加質問の操作もできないこと。
var errConsultationReviewHeld = errors.New("consultation review is on health hold")

// heldConsultationReason は、表示停止中に追加質問を開こうとしたときの文言。依頼本体の 409 と同じ。
const heldConsultationReason = "運営確認中です"

// consultationRoomHeld は、部屋が表示停止中の依頼のものか。契約の追加相談は表示停止の対象外。
func consultationRoomHeld(room consultationRoom) bool {
	return room.review != nil && room.review.HealthHoldAt != nil
}

func (s *Server) lockConsultation(ctx context.Context, q *db.Queries, c db.CoachingConsultation) (db.CoachingConsultation, consultationRoom, error) {
	id, review := consultationParent(c)
	if err := q.LockConsultationRoot(ctx, id); err != nil {
		return c, consultationRoom{}, err
	}
	room, err := s.consultationRoot(ctx, q, id, review)
	if err != nil {
		return c, room, err
	}
	// 表示停止中の依頼（health hold）の追加質問は、送信・支払い・回答・受諾・辞退・取り消しを止める。
	// 依頼本体の操作を止めているのと同じ扱いにする（本体 A-2/H-1）。
	if consultationRoomHeld(room) {
		return c, room, errConsultationReviewHeld
	}
	if room.contract != nil {
		ct, err := q.LockConsultationContract(ctx, id)
		if err != nil {
			return c, room, err
		}
		room.contract = &ct
		if ct.Status == "suspended" || ct.Status == "refunded" {
			return c, room, &ticketRuleError{"consultation_unavailable", "この契約は追加のやりとりが停止されています"}
		}
	}
	locked, err := q.LockConsultation(ctx, c.ID)
	return locked, room, err
}
func (s *Server) submitConsultation(w http.ResponseWriter, r *http.Request) {
	c, role, ok := s.consultationParty(w, r)
	if !ok {
		return
	}
	if role != "requester" {
		Error(w, 403, "forbidden", "相談する本人だけが送信できます")
		return
	}
	if !s.requireContractConsultationSales(w, c.ContractID != nil) {
		return
	}
	if !s.requireConsultationSend(w, c) {
		return
	}
	var submitReq struct {
		minorDeclarationReq
		foreignCoachConsentReq
		translationConsentReq
	}
	if err := DecodeJSON(r, &submitReq); err != nil && !errors.Is(err, io.EOF) {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	declared := submitReq.minorDeclarationReq
	var saved db.CoachingConsultation
	err := s.tx(r.Context(), func(q *db.Queries) error {
		if err := q.LockReviewRequester(r.Context(), *c.RequesterID); err != nil {
			return err
		}
		current, room, err := s.lockConsultation(r.Context(), q, c)
		if err != nil {
			return err
		}
		saved = current
		if current.Status != "draft" {
			if current.Status == "awaiting_payment" || current.Status == "offered" || current.Status == "in_review" || current.Status == "answered" {
				return nil
			}
			return &ticketRuleError{"consultation_closed", "この相談は終了しています"}
		}
		// 下書きの送信が新規購入（US配線 A02）。
		// 廃止前のチケット払いの下書き（funding='ticket'）は送信できず明示拒否する（本体 #1909）。
		if current.Funding == "ticket" {
			return errTicketsAbolished
		}
		if err := s.requirePurchaseEligibleQ(r.Context(), q, *current.RequesterID); err != nil {
			return err
		}
		_, _, videoRequired, err := s.consultationOffer(r.Context(), q, room)
		if err != nil {
			return err
		}
		if videoRequired && current.VideoPublicID == nil {
			return &ticketRuleError{"video_required", "追加の動画を選んでください"}
		}
		// 海外コーチへは特定同意の記録があるときだけ送る（本体 #1557）。下書き保存時に
		// 記録が無ければ、送信時の同意でここで作る。どちらも無ければ送らせない。
		if err := s.requireConsultationForeignConsent(r.Context(), q, current, submitReq.foreignCoachConsentReq); err != nil {
			return err
		}
		// 言語が異なるコーチへは、この相談の翻訳同意の記録があるときだけ送る（本体 #2023）。
		if err := s.requireConsultationTranslationConsent(r.Context(), q, current, submitReq.translationConsentReq); err != nil {
			return err
		}
		owner, err := q.GetProfileByID(r.Context(), *current.RequesterID)
		if err != nil {
			return err
		}
		if err := s.consultationEligibility(r.Context(), q, owner, room.review != nil); err != nil {
			return err
		}
		if !s.stripe.Configured() {
			return &ticketRuleError{"payment_unavailable", "追加質問の決済は準備中です"}
		}
		if current.ContractID == nil {
			// フォーム添削のあとの追加質問も、未成年（の可能性がある人）には購入前チェックを求める（本体 #1045）。
			if err := requirePurchaseNotice(purchaseNoticeRequired(owner, time.Now()), declared.GuardianPermission); err != nil {
				return err
			}
		} else if current.Minor {
			msg, err := s.coachingMonthlyBlock(r.Context(), q, *current.RequesterID, uuid.Nil, uuid.Nil, current.PriceYen, current.ID)
			if err != nil {
				return err
			}
			if msg != "" {
				return &ticketRuleError{"monthly_limit", msg}
			}
		}
		saved, err = q.StartCashConsultationPayment(r.Context(), current.ID)
		return err
	})
	if err != nil {
		if errors.Is(err, errTicketsAbolished) {
			writeTicketsAbolished(w, r, s.recipientLocale(r.Context(), *c.RequesterID))
			return
		}
		writeCheckoutError(w, err)
		return
	}
	if saved.Funding == "cash" && saved.Status == "awaiting_payment" && consultationPayer(saved) == "requester" {
		url, err := s.consultationCheckout(r.Context(), saved, declared)
		if err != nil {
			writeCheckoutError(w, err)
			return
		}
		// 送信した質問を訳す（海外コーチのときだけ。失敗しても送信は成功のまま）。下書き保存では訳さない。
		s.translateConsultationAfterWrite(r.Context(), saved)
		JSON(w, 200, map[string]any{"consultation": s.consultationOut(r.Context(), saved, "requester"), "checkout_url": url})
		return
	}
	if saved.Status == "offered" {
		s.notifyConsultation(r.Context(), saved, true, "追加質問が届きました")
	}
	s.translateConsultationAfterWrite(r.Context(), saved)
	JSON(w, 200, map[string]any{"consultation": s.consultationOut(r.Context(), saved, "requester")})
}
func consultationNoticePath(c db.CoachingConsultation, toCoach bool) string {
	parent, review := consultationParent(c)
	room := consultationRoom{id: parent}
	if !review {
		room.contract = &db.CoachingContract{}
	}
	return room.path(toCoach)
}

func (s *Server) notifyConsultation(ctx context.Context, c db.CoachingConsultation, toCoach bool, title string) {
	target := c.RequesterID
	if toCoach {
		target = c.CoachID
	}
	if target == nil {
		return
	}
	s.notify(ctx, *target, notifyCoaching, push.Message{Title: title, URL: consultationNoticePath(c, toCoach), Tag: "consultation-" + c.ID.String()}, 24*time.Hour)
}
func (s *Server) actConsultation(w http.ResponseWriter, r *http.Request) {
	action := chi.URLParam(r, "action")
	c, role, ok := s.consultationParty(w, r)
	if !ok {
		return
	}
	clarifying := action == "clarify" || action == "clarification"
	// 動画添削のあとの追加質問は質問1回・回答1回の一方通行なので、回答への確認・補足はない。
	if clarifying && c.ReviewRequestID != nil {
		Error(w, http.StatusConflict, "clarify_unavailable", "スタンダードの追加質問には、回答への確認・補足はありません")
		return
	}
	// 回答・確認・補足は送信にあたるので、ゲートが閉じている間は止める。受諾・辞退・取り消しは止めない。
	if (action == "answer" || clarifying) && !s.requireConsultationSend(w, c) {
		return
	}
	ownerAction := action == "clarify" || action == "cancel"
	if ownerAction && role != "requester" || !ownerAction && role != "coach" {
		Error(w, 403, "forbidden", "この操作はできません")
		return
	}
	var req struct {
		Body          string `json:"body"`
		VideoPublicID string `json:"video_public_id"`
	}
	if action == "answer" || action == "clarify" || action == "clarification" {
		if err := DecodeJSON(r, &req); err != nil {
			Error(w, 400, "validation_error", "JSONが不正です")
			return
		}
		req.Body = strings.TrimSpace(req.Body)
	}
	var video *string
	if action == "answer" {
		var valid bool
		video, valid = s.validateConsultationContent(w, r, req.Body, req.VideoPublicID, *c.CoachID, nil)
		if !valid {
			return
		}
	}
	if action == "clarify" || action == "clarification" {
		if req.Body == "" || utf8.RuneCountInString(req.Body) > 2000 || looksLikeContact(req.Body) {
			FieldError(w, map[string]string{"body": "連絡先を含まない文章を1〜2000文字で入力してください"})
			return
		}
	}
	var saved db.CoachingConsultation
	err := s.tx(r.Context(), func(q *db.Queries) error {
		current, room, err := s.lockConsultation(r.Context(), q, c)
		if err != nil {
			return err
		}
		if current.HiddenAt != nil || current.PurgedAt != nil {
			return &ticketRuleError{"consultation_closed", "この相談は利用できません"}
		}
		if role == "coach" {
			cp, err := q.GetCoachProfile(r.Context(), *current.CoachID)
			if err != nil {
				return err
			}
			if cp.Status != "approved" || !s.payoutsReady(cp) {
				return &ticketRuleError{"coach_unavailable", "承認済みのコーチだけが対応できます"}
			}
		}
		switch action {
		case "accept":
			saved, err = q.AcceptConsultation(r.Context(), db.AcceptConsultationParams{ID: c.ID, CoachID: c.CoachID})
			// フォーム添削の追加質問は、引き受けた時点の取引条件を書き留める(フリーランス保護法3条の明示)。
			// サポートプランの追加相談はコーチが販売者なので、要否は弁護士の回答(Q9)を待つ。
			if err == nil && saved.ReviewRequestID != nil {
				err = saveWorkOrder(r.Context(), q, "consultation", nil, &saved.ID, *saved.CoachID, *saved.ReviewRequestID, s.consultationWorkOrderTermsForCoach(r.Context(), q, saved, time.Now()))
			}
		case "decline":
			if current.Status != "offered" {
				return &ticketRuleError{"invalid_state", "受諾前の相談だけ辞退できます"}
			}
			saved, err = q.CloseConsultation(r.Context(), db.CloseConsultationParams{ID: c.ID, Status: "declined"})
			if err == nil {
				err = s.releaseConsultationFunding(r.Context(), q, saved)
			}
		case "cancel":
			if current.Status != "draft" && current.Status != "awaiting_payment" {
				return &ticketRuleError{"invalid_state", "送信済みの相談は取り下げられません"}
			}
			saved, err = q.CloseConsultation(r.Context(), db.CloseConsultationParams{ID: c.ID, Status: "cancelled"})
		case "answer":
			if err := lockUnusedCoachingVideo(r.Context(), q, video, nil); err != nil {
				return err
			}
			saved, err = q.AnswerConsultation(r.Context(), db.AnswerConsultationParams{ID: c.ID, Answer: req.Body, AnswerVideoPublicID: video})
			if err == nil {
				err = q.RecordConsultationEarnings(r.Context(), current.ID)
			}
		case "clarify":
			owner, profileErr := q.GetProfileByID(r.Context(), room.owner)
			if profileErr != nil {
				return profileErr
			}
			if err := s.consultationEligibility(r.Context(), q, owner, room.review != nil); err != nil {
				return err
			}
			saved, err = q.RequestConsultationClarification(r.Context(), db.RequestConsultationClarificationParams{ID: c.ID, ClarifyBody: &req.Body})
			if err == nil && saved.CoachID != nil {
				// 回答への確認は元の同意の範囲内。最終提供だけ進める（本体 #1557）。
				err = q.TouchForeignProvision(r.Context(), db.TouchForeignProvisionParams{
					RefType: "consultation", RefID: saved.ID, CoachID: *saved.CoachID, DataItems: []string{"clarify_text"},
				})
			}
		case "clarification":
			saved, err = q.AnswerConsultationClarification(r.Context(), db.AnswerConsultationClarificationParams{ID: c.ID, Clarification: &req.Body})
		default:
			return &ticketRuleError{"invalid_action", "操作が不正です"}
		}
		return err
	})
	if err != nil {
		writeCheckoutError(w, err)
		return
	}
	if action == "answer" || action == "clarification" || action == "decline" {
		title := "追加相談が更新されました"
		if saved.ReviewRequestID != nil {
			title = "追加質問が更新されました"
		}
		s.notifyConsultation(r.Context(), saved, false, title)
	}
	if action == "clarify" {
		s.notifyConsultation(r.Context(), saved, true, "回答への確認質問が届きました")
	}
	// コーチの回答・確認文と選手の補足回答を訳す（海外コーチのときだけ。失敗しても操作は成功のまま）。
	switch action {
	case "answer", "clarify", "clarification":
		s.translateConsultationAfterWrite(r.Context(), saved)
	}
	JSON(w, 200, map[string]any{"consultation": s.consultationOut(r.Context(), saved, role)})
}
func (s *Server) coachConsultations(w http.ResponseWriter, r *http.Request) {
	cp, ok := s.approvedCoach(w, r)
	if !ok {
		return
	}
	rows, err := s.q.ListCoachConsultations(r.Context(), &cp.ProfileID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if rows == nil {
		rows = []db.ListCoachConsultationsRow{}
	}
	JSON(w, 200, map[string]any{"consultations": rows})
}
