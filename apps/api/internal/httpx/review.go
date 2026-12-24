package httpx

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/cloudinary"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/push"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// スタンダード（動画添削）の依頼。支払いのある環境（Stripe 設定済み）では誰でも依頼できる。

// 見てほしい点。並びは画面に出す順。
var reviewFocusOptions = []string{"start", "acceleration", "top-speed", "takeoff", "arm", "contact", "rhythm", "other"}

const (
	maxDailyCap = 20
)

// コーチ招待コード（coach_invite.go）に使う文字。読み違えやすい 0/O と 1/I は外す。
const demoCodeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// 添削を受け付ける種目。いまは100m・200m・400m（Web の reviewEvents と同じ種目・同じ並びにする）。
var reviewEvents = []string{"100m", "200m", "400m"}

// acceptsReviewEvent は、コーチの担当種目に添削を受け付ける種目が1つでも含まれるか。
// 含まれないコーチには誰も申し込めないため、公開面（一覧・詳細・特集）に出さない（点検 2026-12-22 M3）。
func acceptsReviewEvent(events []string) bool {
	for _, e := range events {
		if validReviewEvent(e) {
			return true
		}
	}
	return false
}

func validReviewEvent(event string) bool {
	return oneOf(event, reviewEvents)
}

// normalizeFocus は、重複を除いて画面と同じ順に並べ直す。知らない値があれば false。
func normalizeFocus(focus []string) ([]string, bool) {
	picked := map[string]bool{}
	for _, f := range focus {
		picked[f] = true
	}
	out := make([]string, 0, len(picked))
	for _, f := range reviewFocusOptions {
		if picked[f] {
			out = append(out, f)
			delete(picked, f)
		}
	}
	return out, len(picked) == 0
}

// reviewWaiting は、まだ返却を待っている状態か。
func reviewWaiting(status string) bool {
	return status == "queued" || status == "offered" || status == "in_review"
}

// newDemoCode は8文字のコードを作る。コーチ招待コード（coach_invite.go）が使う。
// 名前は旧デモ招待コード（本体 #1546 で撤去）の名残。
func newDemoCode() (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	out := make([]byte, len(buf))
	for i, b := range buf {
		out[i] = demoCodeAlphabet[int(b)%len(demoCodeAlphabet)]
	}
	return string(out), nil
}

// reviewRequestEvents は申込で選んだ全種目。events 列が空の既存行・旧経路は
// 単一 event の1件として正規化する（本体 #1882）。
func reviewRequestEvents(rr db.ReviewRequest) []string {
	if len(rr.Events) > 0 {
		return rr.Events
	}
	return []string{rr.Event}
}

func (s *Server) reviewRequestJSON(rr db.ReviewRequest) map[string]any {
	if rr.HealthHoldAt != nil {
		return heldReviewJSON(rr)
	}
	return reviewVisibility(map[string]any{
		"id":       rr.ID,
		"plan":     rr.Plan, // standard／premium（本体 #1053）
		"tier":     rr.Tier,
		"event":    rr.Event,
		"events":   reviewRequestEvents(rr),
		"focus":    rr.Focus,
		"question": rr.Question,
		// 申込で選手が任意で書いた選手情報（本体 #1013 補足）。未入力は null。
		"pb": rr.Pb, "goal_time": rr.GoalTime, "wind_speed": rr.WindSpeed, "body_condition": rr.BodyCondition,
		// 申込で選手が任意で書いた「意識していること」（本体 #1093）。未入力は null。
		"focus_note": rr.FocusNote,
		// 申込で選手が書いた「動画の中でどの選手か」（本体 #1175）。この欄より前の既存依頼は null。
		"subject_description": rr.SubjectDescription,
		"started_at":          rr.StartedAt,
		"canceled_at":         rr.CanceledAt,
		"status":              rr.Status,
		"due_at":              rr.DueAt,
		"created_at":          rr.CreatedAt,
		"requested_coach_id":  rr.RequestedCoachID, "requested_coach_name": rr.RequestedCoachName,
		"base_price_yen": rr.BasePriceYen, "use_tickets": rr.UseTickets,
		// 依頼の作成時に固定した追加項目のタイトル（本体 #1086）。指名コーチのいないスタンダード・プレミアムは空。
		"offer_items":     nonNilStrings(rr.OfferItems),
		"total_price_yen": rr.BasePriceYen, "cash_price_yen": reviewCashPrice(rr),
		// 適用したクーポンの割引額（運営負担。本体 #1031）。使っていなければ 0。
		"coupon_discount_yen": rr.CouponDiscountYen,
		"video_url":           reviewVideoURL(rr, s.coachingPlaybackURL),
		"thumbnail_url":       reviewVideoURL(rr, s.coachingThumbnailURL),
		"info_request":        infoRequestJSON(rr),
		"withdrawal":          withdrawalJSON(rr),
		// 依頼の動画と見本動画の削除が完了したか（本体 #1763）。
		"videos_purged": rr.VideosPurgedAt != nil,
		// 海外コーチとのやり取りの訳（本体 #916）。詳細の応答でだけ withReviewTranslations が入れ、それ以外は null。
		"question_en":     nil,
		"info_request_ja": nil,
	}, rr)
}

// reviewVideoURL は、依頼の動画の URL。保持期間を過ぎて消した後は nil。
func reviewVideoURL(rr db.ReviewRequest, url func(string) string) any {
	if rr.VideoPublicID == nil || rr.VideosPurgedAt != nil {
		return nil
	}
	return url(*rr.VideoPublicID)
}

type coachDutyReq struct {
	OnDuty   *bool `json:"on_duty"`
	DailyCap *int  `json:"daily_cap"`
}

// updateCoachDuty は、承認済みのコーチの「受付中」と1日の上限本数を変える。
// 依頼の打診は Web プッシュで届くので、通知を受け取れる端末がないと受付中にはできない。
func (s *Server) updateCoachDuty(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	var req coachDutyReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	current, err := s.q.GetCoachProfile(r.Context(), p.ID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && current.Status != "approved") {
		Error(w, http.StatusForbidden, "forbidden", "承認されたコーチだけが受付を設定できます")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	onDuty := current.OnDuty
	if req.OnDuty != nil {
		onDuty = *req.OnDuty
	}
	dailyCap := int(current.DailyCap)
	if req.DailyCap != nil {
		dailyCap = *req.DailyCap
	}
	if dailyCap < 1 || dailyCap > maxDailyCap {
		FieldError(w, map[string]string{"daily_cap": "1日の上限は1〜20本で選んでください"})
		return
	}
	if onDuty && !current.OnDuty && isForeignCoach(current.CountryCode) && !foreignCoachCountryGateAllows(current.CountryCode) {
		// 対象外の国は制度説明を用意するまで受付中にできない。
		// 身元登録の有無では止めない（#1739で住所ゲート撤去）。
		Error(w, http.StatusUnprocessableEntity, "coach_country_unsupported", "この国のコーチの受付はまだ始められません。運営へお問い合わせください")
		return
	}
	if onDuty && !current.OnDuty && !current.IsTest && !s.payoutsReady(s.refreshPayoutsEnabled(r.Context(), current)) {
		Error(w, http.StatusUnprocessableEntity, "payouts_required", payoutsNotReadyMessage)
		return
	}
	if onDuty && !current.OnDuty {
		// 登録の件数だけでは、届かない宛先でも受付中になれてしまう。通知を使えるときは、
		// 接続テストを送り、1台以上のプッシュサービスが受理したことを確かめる。
		var devices int64
		var err error
		if s.push.Configured() {
			var sent int
			sent, err = s.sendPush(r.Context(), p.ID, push.Message{
				Title: "依頼の通知テスト",
				Body:  "依頼の受付を始める前の接続テストです",
				URL:   "/coach",
				Tag:   "coach-duty-test",
			}, 10*time.Minute)
			devices = int64(sent)
		} else {
			devices, err = s.q.CountPushSubscriptions(r.Context(), p.ID)
		}
		if err != nil {
			MapDBError(w, err)
			return
		}
		if devices == 0 {
			Error(w, http.StatusUnprocessableEntity, "validation_error", "依頼は通知で届くので、先にこの端末で通知を受け取れるようにしてください")
			return
		}
	}
	c, err := s.q.UpdateCoachDuty(r.Context(), db.UpdateCoachDutyParams{OnDuty: onDuty, DailyCap: int16(dailyCap), ProfileID: p.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusForbidden, "forbidden", "承認されたコーチだけが受付を設定できます")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	if c.OnDuty && !current.OnDuty {
		s.pushQuietly(r.Context(), p.ID, notifyImportant, push.Message{
			Title: "依頼の受付を始めました",
			Body:  "依頼が届くと、この端末に通知します",
			URL:   "/coach",
			Tag:   "coach-duty",
		}, 10*time.Minute)
	}
	// 受付を始めたり上限を上げたりしたら、待っている依頼をすぐ回す。
	if c.OnDuty && (!current.OnDuty || c.DailyCap > current.DailyCap) {
		s.dispatchQueuedReviews(r.Context())
	}
	JSON(w, http.StatusOK, map[string]any{"application": s.coachProfileJSON(c)})
}

// optionalRequestText は、申込の任意入力を1つ確かめる。空白だけ・未入力は nil（NULL で保存）。
// 上限を超える・連絡先らしき文字列があるときは fields にその項目の誤りを入れる。
func optionalRequestText(fields map[string]string, key string, value *string, limit int) *string {
	if value == nil {
		return nil
	}
	v := strings.TrimSpace(*value)
	if v == "" {
		return nil
	}
	if utf8.RuneCountInString(v) > limit {
		fields[key] = fmt.Sprintf("%d文字以内で記入してください", limit)
	} else if looksLikeContact(v) {
		fields[key] = "URL・メールアドレス・電話番号・SNS の ID など、連絡先らしきものは書けません"
	}
	return &v
}

// maxSubjectDescriptionChars は、「動画の中でどの選手か」（本体 #1175）の上限。PB・目標タイムと同じ100字。
const maxSubjectDescriptionChars = 100

// requiredSubjectDescription は、申込の必須欄「動画の中でどの選手か」（本体 #1175）を1つ確かめる。
// 未入力・空白だけ・記号だけ（意味のある文字が0字）・上限超え・連絡先らしき文字列は fields にその項目の誤りを入れる。
// 最低文字数は設けない（「私だけ」「真ん中」のような短い特定も正しいため）。
func requiredSubjectDescription(fields map[string]string, key string, value *string) *string {
	v := ""
	if value != nil {
		v = strings.TrimSpace(*value)
	}
	switch {
	case v == "" || meaningfulRunes(v) == 0:
		fields[key] = "動画の中でどの選手かを記入してください"
	case utf8.RuneCountInString(v) > maxSubjectDescriptionChars:
		fields[key] = fmt.Sprintf("%d文字以内で記入してください", maxSubjectDescriptionChars)
	case looksLikeContact(v):
		fields[key] = "URL・メールアドレス・電話番号・SNS の ID など、連絡先らしきものは書けません"
	}
	return &v
}

// Only fixed campaign categories may reach storage. Never use referral codes or arbitrary URL data.
func purchaseSource(r *http.Request) string {
	values := r.Header.Values("X-TrackTalk-Source")
	if len(values) == 1 {
		switch values[0] {
		case "ad", "dm", "share":
			return values[0]
		}
	}
	return ""
}

type reviewRequestReq struct {
	Tier  string `json:"tier"`
	Event string `json:"event"`
	// プレミアムの種目複数選択（本体 #1882）。空なら単一 event を1件として扱う。スタンダードでは使わない。
	Events        []string `json:"events"`
	Focus         []string `json:"focus"`
	Question      *string  `json:"question"`
	VideoPublicID string   `json:"video_public_id"`
	// 支払い方法（reviewPaymentMethods のどれか。今は card のみ）。Stripe の鍵があるときだけ使う。
	Method string `json:"method"`
	// 廃止したチケット払いの指定（本体 #1909）。受け付けず明示拒否するためにだけ読む。
	UseTickets   bool   `json:"use_tickets"`
	TicketKind   string `json:"ticket_kind"`
	ReferralCode string `json:"referral_code"`
	// 紹介コードで初回購入20%割引を明示的に要求するか（#2088）。旧Webが
	// コードだけ送った申込みでは割引を黙って適用しない。
	ReferralDiscount bool `json:"referral_discount"`
	// 紹介特典のクーポンを1枚使うか。coupon_id を指定したらその1枚、なければ割引額が最大の枚（同額なら期限が早いもの）。
	UseCoupon bool       `json:"use_coupon"`
	CouponID  *uuid.UUID `json:"coupon_id"`
	// 選手が選んだコーチ。おまかせ(REVIEW_RANDOM_ASSIGN_ENABLED)を止めている間は必須。
	RequestedCoachID *uuid.UUID `json:"requested_coach_id"`
	// 選手が任意で書ける選手情報（本体 #1013 補足）。空白だけ・未入力は NULL で保存する。
	PB            *string `json:"pb"`
	GoalTime      *string `json:"goal_time"`
	WindSpeed     *string `json:"wind_speed"`
	BodyCondition *string `json:"body_condition"`
	// いま意識して取り組んでいること（本体 #1093）。任意・300字まで。空白だけ・未入力は NULL。
	FocusNote *string `json:"focus_note"`
	// 動画の中でどの選手か（本体 #1175）。必須・100字まで。相談内容の経路・動画のみの経路のどちらでも必須。
	SubjectDescription *string `json:"subject_description"`
	// プラン（standard／premium。空はスタンダード）。プレミアム新規申込みは動画単位の videos（本体 #2285）。
	// groups は旧形式で、新規申込みでは欄エラーにするためだけに読む。スタンダードではどちらも使わない。
	Plan        string                    `json:"plan"`
	Groups      []premiumGroupReq         `json:"groups"`
	Videos      []premiumVideoUnitReq     `json:"videos"`
	USDCheckout *usdReviewCheckoutRequest `json:"usd_checkout"`
	// 18歳未満が自分で払うときの、購入のたびの宣言（minor_purchase.go）。
	minorDeclarationReq
	// 海外コーチ指名のときの特定同意（foreign_provision.go、本体 #1557）。国内指名・指名なしでは使わない。
	foreignCoachConsentReq
	// 言語が異なるコーチへの申込みでの翻訳同意（translation_consent.go、本体 #2023）。同じ言語では使わない。
	translationConsentReq
	// 米国居住の申込での US 規約・プライバシー・CHDPP への同意（us_consent.go、US配線 A03）。
	usConsentReq
}

type standardReviewContent struct {
	Focus              []string `json:"focus"`
	Question           string   `json:"question"`
	PB                 *string  `json:"pb,omitempty"`
	GoalTime           *string  `json:"goal_time,omitempty"`
	WindSpeed          *string  `json:"wind_speed,omitempty"`
	BodyCondition      *string  `json:"body_condition,omitempty"`
	FocusNote          *string  `json:"focus_note,omitempty"`
	SubjectDescription *string  `json:"subject_description"`
}

func validateStandardReviewContent(fields map[string]string, req reviewRequestReq) standardReviewContent {
	focus := []string{}
	question := ""
	if req.Question != nil || req.VideoPublicID == "" {
		if req.Question != nil {
			question = strings.TrimSpace(*req.Question)
		}
		if question == "" {
			fields["question"] = "相談内容を記入してください"
		}
		if utf8.RuneCountInString(question) > 1000 {
			fields["question"] = "1000文字以内で記入してください"
		} else if looksLikeContact(question) {
			// 外部の連絡先への誘導を防ぐため、相談内容にも他の接点と同じ判定をかける（本体 #485）。
			fields["question"] = "URL・メールアドレス・電話番号・SNS の ID など、連絡先らしきものは書けません"
		}
	} else {
		var known bool
		focus, known = normalizeFocus(req.Focus)
		if !known || len(focus) == 0 {
			fields["focus"] = "見てほしい点を1つ以上選んでください"
		}
	}
	// 選手情報は、相談内容の経路・動画のみの経路のどちらでも、値があれば長さと連絡先だけを確かめる。
	pb := optionalRequestText(fields, "pb", req.PB, 100)
	goalTime := optionalRequestText(fields, "goal_time", req.GoalTime, 100)
	windSpeed := optionalRequestText(fields, "wind_speed", req.WindSpeed, 50)
	bodyCondition := optionalRequestText(fields, "body_condition", req.BodyCondition, 300)
	focusNote := optionalRequestText(fields, "focus_note", req.FocusNote, 300)
	subjectDescription := requiredSubjectDescription(fields, "subject_description", req.SubjectDescription)
	// 申込には動画が必須（#1036）。動画なしの依頼は新しく作れない（過去の動画なし依頼の閲覧・返答は変えない）。
	if req.VideoPublicID == "" || !cloudinary.ValidCoachingPublicID(req.VideoPublicID) {
		fields["video_public_id"] = "動画を選んでください"
	}
	return standardReviewContent{
		Focus: focus, Question: question, PB: pb, GoalTime: goalTime, WindSpeed: windSpeed,
		BodyCondition: bodyCondition, FocusNote: focusNote, SubjectDescription: subjectDescription,
	}
}

func (s *Server) createReviewRequest(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	// 支払いがある環境では、正規の購入で誰でも申し込める（本体 #569）。
	// Stripe 未設定の環境では申し込めない（デモ招待コードは本体 #1546 で撤去）。
	if !s.reviewOpenTo(p) {
		Error(w, http.StatusForbidden, "forbidden", "スタンダードは準備中です")
		return
	}
	// 購入資格（居住国・州・年齢・米国購入スイッチ）。スタンダード・プレミアム共通の入口で、
	// クーポンで現金支払いが無い申込みも新規購入として同じ判定を通す（US配線 A02）。
	if err := s.requireReviewPurchaseEligible(r.Context(), p.ID); err != nil {
		writeCheckoutError(w, err)
		return
	}
	// 13歳未満はプラン・コーチを問わず申し込めない。保護者許可チェックや確定まで進ませず、
	// 入口で正しい理由を返す（本体 #2090）。
	if err := requireNotUnder13(p, time.Now()); err != nil {
		writeCheckoutError(w, err)
		return
	}
	var req reviewRequestReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	// チケット制度は完全廃止（本体 #1909）。スタンダード・プレミアム・USD のどれでも、
	// チケット指定は依頼を作らず・課金せず明示拒否する。
	if ticketPaymentRequested(req) {
		writeTicketsAbolished(w, r, p.Locale)
		return
	}
	// コーチ本人による自分の添削の申込み（件数・実績の水増し）を止める（本体 #2194）。
	// 国内スタンダード・プレミアム・米国（USD）のどの経路でもここを通るので、入口でまとめて断る。
	// 指名候補の検索（ListReviewNominees・PickCoachForRequest）も申込者本人を外しているが、
	// SQL の条件だけに頼らず、理由の分かる応答で明示的に止める。同一人物の別アカウントは判定できない。
	if req.RequestedCoachID != nil && *req.RequestedCoachID == p.ID {
		Error(w, http.StatusUnprocessableEntity, "self_purchase_not_allowed", "ご自身の添削には申し込めません")
		return
	}
	// 米国居住の申込では US 同意のチェックと版を確かめる（スタンダード・プレミアム共通）。
	// 未同意・版不一致では申込を作らない。
	country, err := residenceCountry(r.Context(), s.q, p.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	usConsentFields := map[string]string{}
	validateUSConsent(usConsentFields, country, req.usConsentReq)
	if len(usConsentFields) > 0 {
		FieldError(w, usConsentFields)
		return
	}
	if country == "US" {
		s.createUSDReviewCheckout(w, r, p, req)
		return
	}
	if req.USDCheckout != nil {
		Error(w, http.StatusUnprocessableEntity, "residence_not_us", "米国居住の方のみご利用いただけます")
		return
	}
	switch req.Plan {
	case planPremium:
		s.createPremiumReviewRequest(w, r, p, req, country)
		return
	case "", planStandard:
	default:
		FieldError(w, map[string]string{"plan": "プランを選び直してください"})
		return
	}
	fields := map[string]string{}
	if !validCoachTier(req.Tier) {
		fields["tier"] = "枠を選んでください"
	}
	if !validReviewEvent(req.Event) {
		fields["event"] = "いまは100m・200m・400mだけ受け付けています"
	}
	content := validateStandardReviewContent(fields, req)
	focus, question := content.Focus, content.Question
	pb, goalTime, windSpeed := content.PB, content.GoalTime, content.WindSpeed
	bodyCondition, focusNote, subjectDescription := content.BodyCondition, content.FocusNote, content.SubjectDescription
	// #1891: 自由記述で健康情報を検知したら、伏せて保存せず書き直しを求める。
	healthOutcome := detectHealthFields(map[string]*string{
		"question": &question, "body_condition": bodyCondition,
		"focus_note": focusNote, "subject_description": subjectDescription,
		"pb": pb, "goal_time": goalTime, "wind_speed": windSpeed,
	})
	if healthOutcome.detected() {
		writeHealthDetectedError(w, healthOutcome)
		return
	}
	useCoupon := req.UseCoupon || req.CouponID != nil
	if req.RequestedCoachID == nil && !s.cfg.ReviewRandomAssign {
		fields["requested_coach_id"] = "コーチを選んでください"
	}
	coachName := ""
	coachCountry := ""
	if req.RequestedCoachID != nil && len(fields) == 0 {
		nominees, err := s.reviewNominees(r.Context(), s.q, p.ID, req.Event, req.RequestedCoachID)
		if err != nil {
			MapDBError(w, err)
			return
		}
		if len(nominees) != 1 {
			FieldError(w, map[string]string{"requested_coach_id": "このコーチはいま依頼を受け付けていません。別のコーチを選んでください"})
			return
		}
		coachName = nominees[0].Name
		coachCountry = nominees[0].CountryCode
		// 未成年（の可能性がある人）は海外コーチに申し込めない（本体 #2090）。
		// 同意チェックの不足より先に、正しい理由で止める。
		if err := requireCoachAgeEligible(p, coachCountry, time.Now()); err != nil {
			writeCheckoutError(w, err)
			return
		}
		// 海外コーチ指名では担当コーチを特定した同意が必須（本体 #1557）。決済へ進ませない。
		validateForeignCoachConsent(fields, coachCountry, req.foreignCoachConsentReq)
		// 言語が異なるコーチへの申込みは、この申込みの翻訳同意チェックが必須（本体 #2023）。
		s.validateTranslationConsent(r.Context(), fields, p.ID, *req.RequestedCoachID, req.translationConsentReq)
	}
	// 料金は指名したコーチのいま有効な基準価格から算出する。未確定は販売しない。
	// クーポンを使うときは価格から額面を引いた額を払う（0円になれば支払いはない。本体 #1031）。
	basePrice := reviewPriceYen
	if len(fields) == 0 {
		price, err := s.coachStandardPriceYen(r.Context(), s.q, req.RequestedCoachID)
		if errors.Is(err, errCoachPriceUnconfirmed) {
			FieldError(w, map[string]string{"requested_coach_id": "価格未確定のため、このコーチには申し込めません"})
			return
		}
		if err != nil {
			MapDBError(w, err)
			return
		}
		basePrice = price
	}
	// 添削の追加項目（本体 #1086）。指名したコーチのいま有効なタイトルを依頼に固定する。
	// コーチ未定の依頼（ReviewRandomAssign）は空のまま（回答の欄は固定の4項目だけ）。
	offerItems := []string{}
	if req.RequestedCoachID != nil && len(fields) == 0 {
		items, err := s.coachOfferItemsFor(r.Context(), req.RequestedCoachID)
		if err != nil {
			MapDBError(w, err)
			return
		}
		offerItems = items
	}
	cashPrice := int32(0)
	couponYen := int32(0)
	var referralReferrer *uuid.UUID
	var referralCodeSnap *string
	if useCoupon && req.ReferralDiscount {
		writeCheckoutError(w, stackingError())
		return
	}
	if req.ReferralDiscount && len(fields) == 0 {
		referrer, code, err := resolveReferralDiscount(r.Context(), s.q, p.ID, req.ReferralCode)
		if err != nil {
			writeCheckoutError(w, err)
			return
		}
		referralReferrer, referralCodeSnap = &referrer, &code
		couponYen = int32(int64(basePrice) * int64(referralDiscountPercent) / 100)
	}
	if useCoupon && len(fields) == 0 {
		_, discount, err := couponForOrder(r.Context(), s.q, p.ID, req.CouponID, basePrice)
		if err != nil {
			var rule *ticketRuleError
			if errors.As(err, &rule) && rule.message == couponMinPriceMessage {
				FieldError(w, map[string]string{"use_coupon": couponMinPriceMessage})
				return
			}
			writeCheckoutError(w, err)
			return
		}
		couponYen = discount
	}
	cashPrice = couponCashPrice(basePrice, couponYen)
	payments := reviewNeedsPayment(s.stripe.Configured(), cashPrice)
	if payments && !validReviewPayMethod(req.Method) {
		fields["method"] = "支払い方法を選んでください"
	}
	if len(fields) > 0 {
		FieldError(w, fields)
		return
	}
	if err := requireMinorPurchaseAmount(p, cashPrice, time.Now()); err != nil {
		writeCheckoutError(w, err)
		return
	}
	if err := requireMinorMonthlyCumulative(r.Context(), s.pool, p, cashPrice, time.Now(), nil, nil); err != nil {
		writeCheckoutError(w, err)
		return
	}
	// 購入前チェックは、未成年（の可能性がある人）の支払いだけで求める（本体 #1045）。
	if err := requireReviewDeclaration(r.Context(), p, payments, req.minorDeclarationReq); err != nil {
		writeCheckoutError(w, err)
		return
	}
	var video *string
	if req.VideoPublicID != "" {
		if !s.uploadIssuedToMe(w, r, p.ID, req.VideoPublicID, "video_public_id", "動画") {
			return
		}
		if err := s.cloud.CoachingVideoReady(r.Context(), req.VideoPublicID); err != nil {
			writeAssetReadyError(w, err, "動画")
			return
		}
		video = &req.VideoPublicID
	}
	// 目安は送る画面に出したものと同じ計算で決め、依頼に保存する。これを過ぎたら expired になる。
	due, _, err := s.estimateReviewDue(r.Context(), p.ID, req.Tier, req.Event, time.Now())
	if err != nil {
		MapDBError(w, err)
		return
	}
	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	defer tx.Rollback(r.Context())
	q := s.q.WithTx(tx)
	if req.RequestedCoachID != nil {
		if err := q.LockReviewAssignment(r.Context()); err != nil {
			MapDBError(w, err)
			return
		}
		nominees, err := s.reviewNominees(r.Context(), q, p.ID, req.Event, req.RequestedCoachID)
		if err != nil {
			MapDBError(w, err)
			return
		}
		if len(nominees) != 1 {
			Error(w, http.StatusConflict, "nomination_changed", "このコーチの受付状況が変わりました。別のコーチを選んでください")
			return
		}
	}
	if useCoupon || req.ReferralDiscount {
		// 同時に送られた2本が、どちらも「まだ0本」と読んで作られないように、ロックを取ってから確かめ直す。
		if err := q.LockReviewRequester(r.Context(), p.ID); err != nil {
			MapDBError(w, err)
			return
		}
	}
	if req.ReferralDiscount {
		// 本人ロック内で初回購入・重複を再判定し、並行申込の二重割引を防ぐ。
		if _, _, err := resolveReferralDiscount(r.Context(), q, p.ID, req.ReferralCode); err != nil {
			writeCheckoutError(w, err)
			return
		}
	}
	if payments {
		if !requireUnpaidReviewRoom(w, r, q, p.ID, useCoupon || req.ReferralDiscount) {
			return
		}
	}
	if err := lockUnusedCoachingVideo(r.Context(), q, video, nil); err != nil {
		var rule *ticketRuleError
		if errors.As(err, &rule) {
			Error(w, 409, "conflict", rule.message)
		} else {
			MapDBError(w, err)
		}
		return
	}
	rr, err := q.CreateReviewRequest(r.Context(), db.CreateReviewRequestParams{
		ID:               uuid.New(),
		RequesterID:      p.ID,
		Tier:             req.Tier,
		Event:            req.Event,
		Focus:            focus,
		Question:         question,
		RequestedCoachID: req.RequestedCoachID, RequestedCoachName: coachName,
		BasePriceYen: basePrice, UseTickets: false, CouponDiscountYen: couponYen,
		Events: []string{req.Event},
		Pb:     pb, GoalTime: goalTime, WindSpeed: windSpeed, BodyCondition: bodyCondition,
		FocusNote:          focusNote,
		SubjectDescription: subjectDescription,
		VideoPublicID:      video,
		DueAt:              due,
		// 支払いがあるときは、支払いが届いてから割り当てを始める。
		Status: map[bool]string{true: "awaiting_payment", false: "queued"}[payments],
		Plan:   planStandard,
		// スタンダードの最低文字数は版1のまま（本体 #2285 の版2はプレミアム動画単位だけ）。
		AnswerMinLengthVersion: 1,
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		Error(w, http.StatusConflict, "conflict", "この動画はもう送っています（お支払いがまだなら、送った依頼の一覧から払えます）")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	if len(offerItems) > 0 {
		if err := q.SetReviewRequestOfferItems(r.Context(), db.SetReviewRequestOfferItemsParams{ID: rr.ID, Items: offerItems}); err != nil {
			MapDBError(w, err)
			return
		}
		rr.OfferItems = offerItems
	}
	// 特定同意の記録は申込作成と同一トランザクションで作る（国内コーチでは何もしない）。
	if req.RequestedCoachID != nil {
		if err := recordForeignProvisionConsent(r.Context(), q, p.ID, p.ID, *req.RequestedCoachID, coachName, coachCountry, "review", rr.ID, foreignProvisionStandardItems); err != nil {
			MapDBError(w, err)
			return
		}
		// 翻訳同意の申込単位の記録も同一トランザクションで作る（同じ言語では何もしない）。
		if err := s.recordTranslationConsent(r.Context(), q, p.ID, *req.RequestedCoachID, translationConsentRef{translationRefReview, rr.ID}, req.translationConsentReq); err != nil {
			MapDBError(w, err)
			return
		}
	}
	// US 同意は注文ID付きで同意ログに記録する（申込作成と同一トランザクション）。
	if country == "US" {
		if err := recordUSConsents(r.Context(), q, p.ID, req.USConsentLanguage, rr.ID.String()); err != nil {
			MapDBError(w, err)
			return
		}
	}
	if req.ReferralDiscount {
		pct := referralDiscountPercent
		if err := q.SetReviewDiscountSnapshot(r.Context(), rr.ID, "referral_code", &pct, couponYen, 0, referralReferrer, referralCodeSnap); err != nil {
			MapDBError(w, err)
			return
		}
	}
	if useCoupon {
		if err := reserveReviewCoupon(r.Context(), q, p.ID, req.CouponID, rr); err != nil {
			writeCheckoutError(w, err)
			return
		}
	}
	if payments {
		if err := q.RecordReviewSource(r.Context(), rr.ID, purchaseSource(r)); err != nil {
			MapDBError(w, err)
			return
		}
	}
	if !payments {
		rr, err = s.assignReview(r.Context(), q, rr)
		if err != nil {
			MapDBError(w, err)
			return
		}
	}
	if err := tx.Commit(r.Context()); err != nil {
		MapDBError(w, err)
		return
	}
	s.finishReviewRequestCreate(w, r, p, rr, payments, req)
}

// finishReviewRequestCreate は、作った依頼の支払い画面を作る（払うものがなければ通知と訳を済ませる）までを行い、応答を書く。
// スタンダードとプレミアム（本体 #1053）の両方がここを通る。
func (s *Server) finishReviewRequestCreate(w http.ResponseWriter, r *http.Request, p db.Profile, rr db.ReviewRequest, payments bool, req reviewRequestReq) {
	if payments {
		url, err := s.reviewCheckoutFor(r.Context(), rr, p, req.Method, req.ReferralCode, req.minorDeclarationReq)
		if err != nil {
			// 支払い画面を作れなかったら、同じ動画で送り直せるように依頼を消す。
			if derr := s.tx(r.Context(), func(q *db.Queries) error {
				if e := releaseReviewCouponFor(r.Context(), q, rr.ID); e != nil {
					return e
				}
				return q.DeleteAwaitingReviewRequest(r.Context(), rr.ID)
			}); derr != nil {
				slog.Warn("delete unpaid review request", "err", derr)
			}
			writeCheckoutError(w, err)
			return
		}
		out := s.reviewRequestJSON(rr)
		out["checkout_url"] = url
		if err := s.withPremium(r.Context(), s.q, out, rr, true); err != nil {
			MapDBError(w, err)
			return
		}
		JSON(w, http.StatusCreated, out)
		return
	}
	s.sendPendingOutbox(r.Context(), pushOutboxBatch)
	// 指名でコーチが決まった依頼は、ここで相談文を訳す（海外コーチのときだけ。失敗しても依頼は成功のまま）。
	if rr.CoachID != nil {
		s.translateReviewAfterWrite(r.Context(), rr)
	}
	out := s.reviewRequestJSON(rr)
	// プレミアム（本体 #1053）のグループの記入欄を足してから、訳を付ける（本体 #916・#1565）。
	if err := s.withPremium(r.Context(), s.q, out, rr, true); err != nil {
		MapDBError(w, err)
		return
	}
	s.withReviewTranslations(r.Context(), out, rr)
	JSON(w, http.StatusCreated, out)
}

func (s *Server) listMyReviewRequests(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	page, per, offset := s.queryPage(r)
	total, err := s.q.CountMyReviewRequests(r.Context(), p.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	rows, err := s.q.ListMyReviewRequests(r.Context(), db.ListMyReviewRequestsParams{RequesterID: p.ID, Limit: per, Offset: offset})
	if err != nil {
		MapDBError(w, err)
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, rr := range rows {
		out = append(out, myReviewRequestListItemJSON(rr))
	}
	w.Header().Set("Cache-Control", "no-store")
	JSON(w, http.StatusOK, map[string]any{"requests": out, "meta": meta{Page: int(page), PerPage: int(per), Total: total}})
}

// myReviewRequestListItemJSON は、選手の依頼一覧の1行。一覧ページが使う項目だけを返す（本体 #1072）。
// 6項目に、プレミアムの印に使う plan（本体 #1053）、全種目 events（本体 #1882）、
// 回答を開いた印 athlete_opened_at（本体 #2095、一覧の「開封済み」）を加えた9項目。
// 詳細と作成の応答は reviewRequestJSON のまま全項目を返す。
func myReviewRequestListItemJSON(rr db.ReviewRequest) map[string]any {
	return reviewVisibility(map[string]any{
		"id":                rr.ID,
		"plan":              rr.Plan,
		"event":             rr.Event,
		"events":            reviewRequestEvents(rr),
		"status":            rr.Status,
		"canceled_at":       rr.CanceledAt,
		"withdrawal":        withdrawalJSON(rr),
		"created_at":        rr.CreatedAt,
		"athlete_opened_at": rr.AthleteOpenedAt,
	}, rr)
}

// getReviewRequest は、依頼した本人にだけ依頼を見せる（他の人には無いものとして返す）。
func (s *Server) getReviewRequest(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	rr, err := s.q.GetReviewRequest(r.Context(), id)
	if err == nil && rr.RequesterID != p.ID {
		err = pgx.ErrNoRows
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	// tick が遅れていても、目安を過ぎた依頼は開いた時点で期限切れにする。
	// 返金や報酬の記録まで含む tick 全体はここでは回さない（Scheduler の tick と重ならないように）。
	// 開いた人が通信を切っても途中で止まらないよう、リクエストの取り消しは引き継がない。
	overdue := reviewWaiting(rr.Status) && !time.Now().Before(rr.DueAt)
	// 再提出期限を過ぎた差し戻しも、開いた時点で終える。
	unresubmitted := rr.Status == "needs_info" && rr.ResubmitBy != nil && !time.Now().Before(*rr.ResubmitBy)
	if unresubmitted {
		if _, err := s.expireUnresubmittedReviews(context.WithoutCancel(r.Context())); err != nil {
			slog.Warn("expire unresubmitted reviews on read", "err", err)
		} else if fresh, err := s.q.GetReviewRequest(context.WithoutCancel(r.Context()), id); err == nil {
			rr = fresh
		}
	}
	if overdue {
		ctx := context.WithoutCancel(r.Context())
		if overdue, err := s.expireOverdueReviews(ctx); err != nil {
			slog.Warn("expire overdue reviews on read", "err", err)
		} else {
			for _, o := range overdue {
				s.notifyReviewExpired(ctx, o)
			}
			if fresh, err := s.q.GetReviewRequest(ctx, id); err == nil {
				rr = fresh
			}
		}
	}
	// 回答の届いた詳細を選手本人が開いた印を付ける（本体 #2095、一覧の「開封済み」）。
	// 印付けに失敗しても詳細は返す（表示の印なので、閲覧を止めない）。
	if (rr.Status == "returned" || rr.Status == "clarifying") && rr.AthleteOpenedAt == nil {
		if err := s.q.MarkReviewAthleteOpened(r.Context(), db.MarkReviewAthleteOpenedParams{ID: id, RequesterID: p.ID}); err != nil {
			slog.Warn("mark review athlete opened", "err", err)
		}
	}
	w, read := s.coachingReadOnSuccess(w, r, p.ID, "player", &id, "/coaching/requests/"+id.String())
	defer read()
	s.writeRequesterReview(w, r, rr)
}
