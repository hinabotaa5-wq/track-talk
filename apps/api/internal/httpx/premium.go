package httpx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/cloudinary"
	"github.com/hinata/track-talk/apps/api/internal/commerce"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/push"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// プレミアム（本体 #1053、補足 7231984993・補足2 7231991592 の再設計）。選手が動画をテーマごとのグループに分けて
// 申込全体で1〜5本を送り、コーチがグループごとの自由記入＋最後の「まとめ」で返す。制限は合計5本・5グループまでで、
// グループごとの本数に制限はない（練習の動画だけ・1グループに5本全部でもよい）。上限は新規申込みのみで、既存の6本依頼の閲覧・回答は壊さない。
// 決済・クーポン・未成年チェック・返却期限・対応中の扱いはスタンダードと同じ仕組みを通す。
// プレミアムで申し込めるのは、プレミアム価格（価格申請制で有効になった価格）があるコーチだけ。

// プランの値は価格申請制（本体 #1052）と同じ standard／premium を使う。
const (
	planStandard = coachPlanStandard
	planPremium  = coachPlanPremium

	maxPremiumVideos = 5
	maxPremiumGroups = 5
	// グループのテーマ名と、グループごとの「何を意識して取り組んでいるか・何が目的か」の上限。
	maxPremiumGroupTitleChars = 30
	maxPremiumFocusNoteChars  = 300
	// 返却のグループごとの記入と、最後のまとめの上限。
	maxPremiumSectionChars = 2000
	maxPremiumSummaryChars = 2000
)

// premiumKinds は、新しく選べるグループのテーマのテンプレ（レース／スタート／後半／トレーニング）。並びは選ぶ画面の順。
// 全部を埋める義務はなく、同じテンプレのグループを何個作ってもよい。
// 本体 #2053 で4枠にした。「その他」（other）は新しく選べないが、既存の依頼のグループは読めるようにラベルを残す。
// 「トレーニング」の内部値は既存データと CHECK 制約（migration 000199）に合わせて practice のまま据え置く。
var premiumKinds = []string{"race", "start", "second_half", "practice"}

var premiumKindLabels = map[string]string{
	"race": "レース", "start": "スタート", "second_half": "後半", "practice": "トレーニング", "other": "その他",
}

// premiumKindLegacyLabels は、#2053 より前の既定のテーマ名。既存のグループの title に残っている。
var premiumKindLegacyLabels = map[string]string{"race": "レース全体", "practice": "練習"}

// isPremiumTemplateTitle は、グループの title がテンプレの既定名（今の名前か #2053 より前の名前）のままか。
func isPremiumTemplateTitle(kind, title string) bool {
	return title == premiumKindLabels[kind] || (premiumKindLegacyLabels[kind] != "" && title == premiumKindLegacyLabels[kind])
}

func validPremiumKind(kind string) bool {
	return oneOf(kind, premiumKinds)
}

func stringOrNil(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

// premiumVideoReq は、グループの中の動画1本。この時のタイム・風速・その時の体のコンディションは任意で、
// レース（race）のグループの動画にだけ書ける。
type premiumVideoReq struct {
	VideoPublicID string `json:"video_public_id"`
	// 動画の中でどの選手か（本体 #1175）。グループの種別を問わず動画1本ごとに必須。
	SubjectDescription *string `json:"subject_description"`
	RaceTime           *string `json:"race_time"`
	WindSpeed          *string `json:"wind_speed"`
	BodyCondition      *string `json:"body_condition"`
}

// premiumGroupReq は、動画のグループ1つ。kind はテーマのテンプレ、title はテーマ名（空ならテンプレ名）、
// focus_note は何を意識して取り組んでいるか・何が目的か・何を見てほしいか（必須、全グループ共通の欄。本体 #1269）。
type premiumGroupReq struct {
	Kind      string            `json:"kind"`
	Title     *string           `json:"title"`
	FocusNote *string           `json:"focus_note"`
	Videos    []premiumVideoReq `json:"videos"`
}

type premiumVideo struct {
	publicID                           string
	subjectDescription                 *string
	raceTime, windSpeed, bodyCondition *string
}

type premiumGroup struct {
	kind, title string
	focusNote   *string
	videos      []premiumVideo
}

// validatePremiumGroups は、グループ（テンプレ・テーマ名・意識と目的）と動画（本数・ID・レースの入力）を確かめる。誤りは fields に入れる。
func validatePremiumGroups(fields map[string]string, groups []premiumGroupReq) []premiumGroup {
	total := 0
	for _, g := range groups {
		total += len(g.Videos)
	}
	switch {
	case len(groups) > maxPremiumGroups:
		fields["groups"] = "グループは5つまでです"
		return nil
	case total == 0:
		fields["videos"] = "動画を1本以上追加してください"
		return nil
	case total > maxPremiumVideos:
		fields["videos"] = fmt.Sprintf("動画は全部で%d本までです", maxPremiumVideos)
		return nil
	}
	seenVideo := map[string]bool{}
	seenTitle := map[string]bool{}
	out := make([]premiumGroup, 0, len(groups))
	for i, g := range groups {
		key := fmt.Sprintf("groups.%d", i)
		if !validPremiumKind(g.Kind) {
			fields[key+".kind"] = "テーマを選んでください"
			continue
		}
		if len(g.Videos) == 0 {
			fields[key+".videos"] = "グループに動画を1本以上入れてください"
			continue
		}
		title := premiumKindLabels[g.Kind]
		if g.Title != nil && strings.TrimSpace(*g.Title) != "" {
			title = strings.TrimSpace(*g.Title)
		}
		switch {
		case utf8.RuneCountInString(title) > maxPremiumGroupTitleChars:
			fields[key+".title"] = fmt.Sprintf("テーマ名は%d文字以内で記入してください", maxPremiumGroupTitleChars)
		case looksLikeContact(title):
			fields[key+".title"] = "URL・メールアドレス・電話番号・SNS の ID など、連絡先らしきものは書けません"
		}
		seenTitle[title] = true
		pg := premiumGroup{kind: g.Kind, title: title, focusNote: requiredPremiumFocusNote(fields, key+".focus_note", g.FocusNote)}
		for j, v := range g.Videos {
			vkey := fmt.Sprintf("%s.videos.%d", key, j)
			if v.VideoPublicID == "" || !cloudinary.ValidCoachingPublicID(v.VideoPublicID) {
				fields[vkey+".video_public_id"] = "動画を選んでください"
				continue
			}
			if seenVideo[v.VideoPublicID] {
				fields[vkey+".video_public_id"] = "同じ動画は1回だけ追加できます"
				continue
			}
			seenVideo[v.VideoPublicID] = true
			pv := premiumVideo{publicID: v.VideoPublicID, subjectDescription: requiredSubjectDescription(fields, vkey+".subject_description", v.SubjectDescription)}
			if g.Kind == "race" {
				pv.raceTime = optionalRequestText(fields, vkey+".race_time", v.RaceTime, 100)
				pv.windSpeed = optionalRequestText(fields, vkey+".wind_speed", v.WindSpeed, 50)
				pv.bodyCondition = optionalRequestText(fields, vkey+".body_condition", v.BodyCondition, 300)
			} else if optionalRequestText(map[string]string{}, "", v.RaceTime, 100) != nil ||
				optionalRequestText(map[string]string{}, "", v.WindSpeed, 50) != nil ||
				optionalRequestText(map[string]string{}, "", v.BodyCondition, 300) != nil {
				fields[vkey+".race_time"] = "この時のタイム・風速・コンディションは、レースのグループの動画にだけ書けます"
			}
			pg.videos = append(pg.videos, pv)
		}
		out = append(out, pg)
	}
	return out
}

// premiumVideoIDs は、グループを通した動画の並び（申込で追加した順）。
func premiumVideoIDs(groups []premiumGroup) []premiumVideo {
	out := []premiumVideo{}
	for _, g := range groups {
		out = append(out, g.videos...)
	}
	return out
}

// premiumPriceYen は、コーチのプレミアム有効価格（価格申請制で承認・切り替え済みの価格。本体 #1052）。
// 価格がなければ ok=false（プレミアムを受けられない）。
func (s *Server) premiumPriceYen(ctx context.Context, q *db.Queries, coachID uuid.UUID) (int32, bool, error) {
	price, err := s.coachPremiumPriceYen(ctx, q, coachID)
	if err != nil || price == nil {
		return 0, false, err
	}
	return *price, true, nil
}

// premiumNominee は、プレミアムで申し込めるコーチ（スタンダードと同じ受付条件＋プレミアム価格がある）とその価格。
func (s *Server) premiumNominee(ctx context.Context, q *db.Queries, requester uuid.UUID, event string, coach uuid.UUID) (db.ListReviewNomineesRow, int32, bool, error) {
	nominees, err := s.reviewNominees(ctx, q, requester, event, &coach)
	if err != nil || len(nominees) != 1 {
		return db.ListReviewNomineesRow{}, 0, false, err
	}
	price, ok, err := s.premiumPriceYen(ctx, q, coach)
	if err != nil || !ok {
		return db.ListReviewNomineesRow{}, 0, false, err
	}
	return nominees[0], price, true, nil
}

// createPremiumReviewRequest は、プレミアムの申込。createReviewRequest から plan=premium のときに呼ばれる。
func (s *Server) createPremiumReviewRequest(w http.ResponseWriter, r *http.Request, p db.Profile, req reviewRequestReq, residenceCountry string) {
	fields := map[string]string{}
	if !validCoachTier(req.Tier) {
		fields["tier"] = "枠を選んでください"
	}
	// 種目は複数選択できる（本体 #1882）。events が空の旧クライアントは単一 event を1件として扱う。
	events := req.Events
	if len(events) == 0 && req.Event != "" {
		events = []string{req.Event}
	}
	if len(events) == 0 || len(events) > len(reviewEvents) {
		fields["events"] = "種目を1つ以上選んでください"
	} else {
		seen := map[string]bool{}
		for _, event := range events {
			if !validReviewEvent(event) || seen[event] {
				fields["events"] = "いまは100m・200m・400mだけ受け付けています"
				break
			}
			seen[event] = true
		}
	}
	primaryEvent := req.Event
	if len(events) > 0 {
		primaryEvent = events[0]
	}
	// PB・目標タイムは申込全体に1回。風速・コンディションは申込全体には持たず、レースのグループの動画ごとに持つ。
	// 意識していること（focus_note）も申込全体には持たず、グループごとに持つ。
	pb := optionalRequestText(fields, "pb", req.PB, 100)
	goalTime := optionalRequestText(fields, "goal_time", req.GoalTime, 100)
	groups := validatePremiumGroups(fields, req.Groups)
	videos := premiumVideoIDs(groups)
	useCoupon := req.UseCoupon || req.CouponID != nil
	if req.RequestedCoachID == nil {
		fields["requested_coach_id"] = "コーチを選んでください"
	}
	if len(fields) > 0 {
		FieldError(w, fields)
		return
	}
	nominee, price, ok, err := s.premiumNominee(r.Context(), s.q, p.ID, primaryEvent, *req.RequestedCoachID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if !ok {
		FieldError(w, map[string]string{"requested_coach_id": "このコーチはいまプレミアムを受け付けていません。別のコーチを選んでください"})
		return
	}
	// 選択した全種目で受け付けているコーチだけに申し込める（本体 #1882）。
	for _, event := range events[1:] {
		_, _, eventOK, err := s.premiumNominee(r.Context(), s.q, p.ID, event, *req.RequestedCoachID)
		if err != nil {
			MapDBError(w, err)
			return
		}
		if !eventOK {
			FieldError(w, map[string]string{"events": "このコーチは選んだ種目のすべてではプレミアムを受け付けていません。種目かコーチを選び直してください"})
			return
		}
	}
	// 未成年（の可能性がある人）は海外コーチに申し込めない（本体 #2090）。
	if err := requireCoachAgeEligible(p, nominee.CountryCode, time.Now()); err != nil {
		writeCheckoutError(w, err)
		return
	}
	// 海外コーチ指名では担当コーチを特定した同意が必須（本体 #1557）。決済へ進ませない。
	consentFields := map[string]string{}
	validateForeignCoachConsent(consentFields, nominee.CountryCode, req.foreignCoachConsentReq)
	// 言語が異なるコーチへの申込みは、この申込みの翻訳同意チェックが必須（本体 #2023）。
	s.validateTranslationConsent(r.Context(), consentFields, p.ID, *req.RequestedCoachID, req.translationConsentReq)
	if len(consentFields) > 0 {
		FieldError(w, consentFields)
		return
	}
	couponYen := int32(0)
	var referralReferrer *uuid.UUID
	var referralCodeSnap *string
	if useCoupon && req.ReferralDiscount {
		writeCheckoutError(w, stackingError())
		return
	}
	if req.ReferralDiscount {
		referrer, code, err := resolveReferralDiscount(r.Context(), s.q, p.ID, req.ReferralCode)
		if err != nil {
			writeCheckoutError(w, err)
			return
		}
		referralReferrer, referralCodeSnap = &referrer, &code
		couponYen = int32(int64(price) * int64(referralDiscountPercent) / 100)
	}
	if useCoupon {
		_, discount, err := couponForOrder(r.Context(), s.q, p.ID, req.CouponID, price)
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
	cashPrice := couponCashPrice(price, couponYen)
	payments := reviewNeedsPayment(s.stripe.Configured(), cashPrice)
	if payments && !validReviewPayMethod(req.Method) {
		FieldError(w, map[string]string{"method": "支払い方法を選んでください"})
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
	if err := requirePurchaseNotice(payments && purchaseNoticeRequired(p, time.Now()), req.GuardianPermission); err != nil {
		writeCheckoutError(w, err)
		return
	}
	for i, v := range videos {
		field := fmt.Sprintf("videos.%d.video_public_id", i)
		if !s.uploadIssuedToMe(w, r, p.ID, v.publicID, field, "動画") {
			return
		}
		if err := s.cloud.CoachingVideoReady(r.Context(), v.publicID); err != nil {
			writeAssetReadyError(w, err, "動画")
			return
		}
	}
	// #1891: グループ・動画の自由記述で検知したら書き直しを求める。
	healthOutcome := detectPremiumHealth(groups, pb, goalTime)
	if healthOutcome.detected() {
		writeHealthDetectedError(w, healthOutcome)
		return
	}
	// 返却期限はスタンダードと同じ計算（プレミアム専用の期限は設けない）。
	due, _, err := s.estimateReviewDue(r.Context(), p.ID, req.Tier, primaryEvent, time.Now())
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
	if err := q.LockReviewAssignment(r.Context()); err != nil {
		MapDBError(w, err)
		return
	}
	// ロックを取ってから、受付状況と価格が変わっていないかを確かめ直す。
	_, lockedPrice, ok, err := s.premiumNominee(r.Context(), q, p.ID, primaryEvent, *req.RequestedCoachID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if !ok {
		Error(w, http.StatusConflict, "nomination_changed", "このコーチの受付状況が変わりました。別のコーチを選んでください")
		return
	}
	if lockedPrice != price {
		Error(w, http.StatusConflict, "price_changed", "このコーチのプレミアムの価格が変わりました。画面を更新してください")
		return
	}
	// 複数種目の残りもロック後に確かめ直す（本体 #1882）。
	for _, event := range events[1:] {
		_, _, eventOK, err := s.premiumNominee(r.Context(), q, p.ID, event, *req.RequestedCoachID)
		if err != nil {
			MapDBError(w, err)
			return
		}
		if !eventOK {
			Error(w, http.StatusConflict, "nomination_changed", "このコーチの受付状況が変わりました。別のコーチを選んでください")
			return
		}
	}
	if useCoupon || req.ReferralDiscount {
		if err := q.LockReviewRequester(r.Context(), p.ID); err != nil {
			MapDBError(w, err)
			return
		}
	}
	if req.ReferralDiscount {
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
	for _, v := range videos {
		id := v.publicID
		if err := lockUnusedCoachingVideo(r.Context(), q, &id, nil); err != nil {
			var rule *ticketRuleError
			if errors.As(err, &rule) {
				Error(w, http.StatusConflict, "conflict", rule.message)
			} else {
				MapDBError(w, err)
			}
			return
		}
	}
	rr, err := q.CreateReviewRequest(r.Context(), db.CreateReviewRequestParams{
		ID:               uuid.New(),
		RequesterID:      p.ID,
		Tier:             req.Tier,
		Event:            primaryEvent,
		Events:           events,
		Focus:            []string{},
		Question:         "",
		RequestedCoachID: req.RequestedCoachID, RequestedCoachName: nominee.Name,
		BasePriceYen: price, UseTickets: false, CouponDiscountYen: couponYen,
		Pb: pb, GoalTime: goalTime,
		DueAt:  due,
		Status: map[bool]string{true: "awaiting_payment", false: "queued"}[payments],
		Plan:   planPremium,
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	position := int16(0)
	for gi, g := range groups {
		groupPosition := int16(gi + 1)
		if err := q.CreateReviewRequestVideoGroup(r.Context(), db.CreateReviewRequestVideoGroupParams{
			RequestID: rr.ID, Position: groupPosition, Kind: g.kind, Title: g.title, FocusNote: g.focusNote,
		}); err != nil {
			MapDBError(w, err)
			return
		}
		for _, v := range g.videos {
			position++
			_, err := q.CreateReviewRequestVideo(r.Context(), db.CreateReviewRequestVideoParams{
				RequestID: rr.ID, Position: position, GroupPosition: groupPosition, VideoPublicID: v.publicID,
				RaceTime: v.raceTime, WindSpeed: v.windSpeed, BodyCondition: v.bodyCondition,
				SubjectDescription: v.subjectDescription,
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
		}
	}
	// 特定同意の記録は申込作成と同一トランザクションで作る（国内コーチでは何もしない）。
	if err := recordForeignProvisionConsent(r.Context(), q, p.ID, p.ID, *req.RequestedCoachID, nominee.Name, nominee.CountryCode, "review", rr.ID, foreignProvisionPremiumItems); err != nil {
		MapDBError(w, err)
		return
	}
	// 翻訳同意の申込単位の記録も同一トランザクションで作る（同じ言語では何もしない）。
	if err := s.recordTranslationConsent(r.Context(), q, p.ID, *req.RequestedCoachID, translationConsentRef{translationRefReview, rr.ID}, req.translationConsentReq); err != nil {
		MapDBError(w, err)
		return
	}
	// US 同意は注文ID付きで同意ログに記録する（申込作成と同一トランザクション）。
	if residenceCountry == "US" {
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

// premiumGroupsJSON は、プレミアムの動画をグループごとにまとめた形。グループは選手が作った順、グループ内は追加した順。
// withVideo が false（コーチがまだ動画を見られない状態）や保持期限で消した後は、URL を null にする。
// レース（race）のグループの動画にだけ、この時のタイム・風速・コンディションを出す。
func (s *Server) premiumGroupsJSON(groups []db.ReviewRequestVideoGroup, rows []db.ReviewRequestVideo, withVideo, purged bool) []map[string]any {
	out := make([]map[string]any, 0, len(groups))
	for _, g := range groups {
		items := []map[string]any{}
		for _, v := range rows {
			if v.GroupPosition != g.Position {
				continue
			}
			// 動画の中でどの選手か（本体 #1175）はグループの種別を問わず出す。この欄より前の既存依頼は null。
			item := map[string]any{"position": v.Position, "video_url": nil, "thumbnail_url": nil, "subject_description": v.SubjectDescription}
			if withVideo && !purged {
				item["video_url"] = s.coachingPlaybackURL(v.VideoPublicID)
				item["thumbnail_url"] = s.coachingThumbnailURL(v.VideoPublicID)
			}
			if g.Kind == "race" {
				item["race_time"], item["wind_speed"], item["body_condition"] = v.RaceTime, v.WindSpeed, v.BodyCondition
			}
			items = append(items, item)
		}
		out = append(out, map[string]any{"position": g.Position, "kind": g.Kind, "title": g.Title, "focus_note": g.FocusNote, "videos": items})
	}
	return out
}

// withPremium は、プレミアムの依頼の JSON にグループごとの動画（premium_groups）と、返却のグループごとの記入
// （response.sections）・まとめ（response.summary）を足す。スタンダードの依頼には何も足さない（plan だけは呼び出し側の JSON に入っている）。
func (s *Server) withPremium(ctx context.Context, q *db.Queries, out map[string]any, rr db.ReviewRequest, withVideo bool) error {
	if rr.Plan != planPremium {
		return nil
	}
	groups, err := q.ListReviewRequestVideoGroups(ctx, rr.ID)
	if err != nil {
		return err
	}
	rows, err := q.ListReviewRequestVideos(ctx, rr.ID)
	if err != nil {
		return err
	}
	out["premium_groups"] = s.premiumGroupsJSON(groups, rows, withVideo, rr.VideosPurgedAt != nil)
	out["video_count"] = len(rows)
	resp, ok := out["response"].(map[string]any)
	if !ok || resp == nil || resp["hidden"] == true {
		return nil
	}
	sections, err := q.ListReviewResponseSections(ctx, rr.ID)
	if err != nil {
		return err
	}
	titles := map[int16]string{}
	for _, g := range groups {
		titles[g.Position] = g.Title
	}
	list := make([]map[string]any, 0, len(sections))
	for _, sec := range sections {
		list = append(list, map[string]any{"group_position": sec.GroupPosition, "title": titles[sec.GroupPosition], "body": sec.Body})
	}
	resp["sections"] = list
	return nil
}

type premiumSectionReq struct {
	GroupPosition int16  `json:"group_position"`
	Body          string `json:"body"`
	// このグループに添える注釈写真（本体 #2052）。2枚まで。
	AnnotationPhotoIDs []string `json:"annotation_photo_ids"`
}

type premiumSection struct {
	groupPosition int16
	body          string
	photos        []uuid.UUID
}

// validatePremiumSections は、返却のグループごとの記入を確かめる。動画があるグループすべてに1つずつ書き、
// 無いグループには書けない。項目分けはしない自由記入（グループ名が見出し・引用単位）。
func validatePremiumSections(fields map[string]string, sections []premiumSectionReq, groups []db.ReviewRequestVideoGroup, minLengthVersion int16, locale string) []premiumSection {
	known := map[int16]string{}
	for _, g := range groups {
		known[g.Position] = g.Title
	}
	byGroup := map[int16]string{}
	photos := map[int16][]uuid.UUID{}
	for _, sec := range sections {
		key := fmt.Sprintf("sections.%d", sec.GroupPosition)
		body := strings.TrimSpace(sec.Body)
		if known[sec.GroupPosition] != "" && photos[sec.GroupPosition] == nil {
			photos[sec.GroupPosition] = annotationPhotoIDs(fields, key+".annotation_photo_ids", sec.AnnotationPhotoIDs)
		}
		switch {
		case known[sec.GroupPosition] == "":
			fields[key] = "動画のグループを選び直してください"
		case byGroup[sec.GroupPosition] != "":
			fields[key] = "同じグループは1回だけ書けます"
		case body == "":
			// 空の記入は、下の「書いていないグループ」として扱う。
		case utf8.RuneCountInString(body) > maxPremiumSectionChars:
			fields[key] = fmt.Sprintf("「%s」は%d文字以内で入力してください", known[sec.GroupPosition], maxPremiumSectionChars)
		case looksLikeContact(body):
			fields[key] = "URL・メールアドレス・電話番号・SNS の ID など、連絡先らしきものは書けません"
		default:
			byGroup[sec.GroupPosition] = body
			if minLengthVersion >= 1 {
				validateAnswerMinLength(fields, "", "", "", 0, 0, locale, []answerMinField{
					{key: key, message: "このグループは200文字以上で入力してください", messageEN: "このグループは100 words以上で入力してください", value: body, minJP: premiumSectionMinJP, minEN: premiumSectionMinEN},
				})
			}
		}
	}
	out := make([]premiumSection, 0, len(groups))
	for _, g := range groups {
		key := fmt.Sprintf("sections.%d", g.Position)
		if byGroup[g.Position] == "" {
			if _, bad := fields[key]; !bad {
				fields[key] = "「" + g.Title + "」を入力してください"
			}
			continue
		}
		out = append(out, premiumSection{groupPosition: g.Position, body: byGroup[g.Position], photos: photos[g.Position]})
	}
	return out
}

// premiumNomineesJSON は、プレミアムの指名候補（プレミアム価格があるコーチだけ）と価格。
func (s *Server) premiumNomineesJSON(ctx context.Context, rows []db.ListReviewNomineesRow) ([]map[string]any, error) {
	ids := make([]uuid.UUID, 0, len(rows))
	for _, c := range rows {
		ids = append(ids, c.ProfileID)
	}
	prices, err := s.effectiveCoachPrices(ctx, s.q, ids)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(rows))
	for _, c := range rows {
		price := prices[c.ProfileID].Premium
		if price == nil {
			continue
		}
		out = append(out, map[string]any{"id": c.ProfileID, "name": c.Name, "photo_url": s.coachPhotoURL(c.PhotoPublicID),
			"events": c.Events, "years": c.Years, "best_record": c.BestRecord, "achievements": c.Achievements, "premium_price_yen": *price, "prices": prices[c.ProfileID].Quotes, "country_code": c.CountryCode,
			// 英語表示で名前を英訳で出す（本番点検 12/22。特集・一覧と同じ name_en、無ければ null）。
			"name_en": s.coachNameEnFor(ctx, c.ProfileID),
			// 翻訳同意の黄色枠を出すかの判定材料（本体 #2023）。
			"locale": s.coachLocaleValue(ctx, c.ProfileID)})
	}
	return out, nil
}

// submitPremiumReviewResponse は、プレミアムの返却。動画があるグループごとの自由記入（各2000字・必須）と、最後のまとめ
// （2000字・必須）、任意の見本動画（付けるときは見どころが必須、本体 #1177）。返却期限・確定（capture）・クーポンの消化・通知はスタンダードの返却と同じ。
func (s *Server) submitPremiumReviewResponse(w http.ResponseWriter, r *http.Request, p db.Profile, current db.ReviewRequest, req reviewResponseReq) {
	groups, err := s.q.ListReviewRequestVideoGroups(r.Context(), current.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	summary := strings.TrimSpace(req.Summary)
	fields := map[string]string{}
	switch {
	case summary == "":
		fields["summary"] = "まとめを入力してください"
	case utf8.RuneCountInString(summary) > maxPremiumSummaryChars:
		fields["summary"] = fmt.Sprintf("まとめは%d文字以内で入力してください", maxPremiumSummaryChars)
	case looksLikeContact(summary):
		fields["summary"] = "URL・メールアドレス・電話番号・SNS の ID など、連絡先らしきものは書けません"
	}
	sections := validatePremiumSections(fields, req.Sections, groups, current.AnswerMinLengthVersion, p.Locale)
	if current.AnswerMinLengthVersion >= 1 && summary != "" {
		validateAnswerMinLength(fields, "", "", "", 0, 0, p.Locale, []answerMinField{
			{key: "summary", message: "まとめは100文字以上で入力してください", messageEN: "まとめは50 words以上で入力してください", value: summary, minJP: premiumSummaryMinJP, minEN: premiumSummaryMinEN},
		})
	}
	rejectDemoVideo(fields, req.DemoVideoPublicID, req.DemoVideoNote)
	if len(req.AnnotationPhotoIDs) > 0 {
		fields["annotation_photo_ids"] = "注釈写真はグループごとに付けてください（まとめには付けられません）"
	}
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
	rr, err := q.MarkReviewReturned(r.Context(), db.MarkReviewReturnedParams{ID: current.ID, CoachID: &p.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusConflict, "conflict", "この依頼にはもう返答できません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	rs, err := q.CreatePremiumReviewResponse(r.Context(), db.CreatePremiumReviewResponseParams{
		RequestID: rr.ID, CoachID: &p.ID, Summary: &summary,
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	for _, sec := range sections {
		if err := q.CreateReviewResponseSection(r.Context(), db.CreateReviewResponseSectionParams{RequestID: rr.ID, GroupPosition: sec.groupPosition, Body: sec.body}); err != nil {
			MapDBError(w, err)
			return
		}
		if err := attachAnnotationPhotos(r.Context(), tx, rr.ID, p.ID, sec.groupPosition, sec.photos); err != nil {
			writeAnnotationAttachError(w, err, fmt.Sprintf("sections.%d.annotation_photo_ids", sec.groupPosition))
			return
		}
	}
	// クーポンは返却で使用済にする（本体 #1031 と同じ）。
	if err := s.markUSDOrderProvidedQ(r.Context(), q, rr.ID, time.Now().UTC(), p.ID); err != nil {
		if errors.Is(err, commerce.ErrContract) {
			Error(w, http.StatusConflict, "conflict", "この依頼は返金手続き中のため、回答を返却できません")
		} else {
			MapDBError(w, err)
		}
		return
	}
	if err := consumeReviewCoupon(r.Context(), q, rr.ID); err != nil {
		MapDBError(w, err)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		MapDBError(w, err)
		return
	}
	s.captureReturnedReview(r.Context(), rr.ID)
	// 同じコーチの過去の回答とよく似ていないかを記録する（#2185、記録だけで返却には影響しない）。
	s.recordAnswerSimilarity(r.Context(), rr.ID, p.ID)
	if err := insertReviewNotification(r.Context(), s.q, rr.RequesterID, "review_returned", rr.ID); err != nil {
		slog.Warn("review notification", "kind", "review_returned", "err", err)
	}
	s.queuePush(r.Context(), rr.RequesterID, notifyReview, push.Message{
		Title: "プレミアムの回答が届きました",
		Body:  "コーチからの回答を見てみましょう",
		URL:   "/coaching/requests/" + rr.ID.String(),
		Tag:   "review-" + rr.ID.String(),
	}, 24*time.Hour, time.Now().Add(24*time.Hour), "review_returned:"+rr.ID.String())
	// 返却した回答（グループごとの記入とまとめ）を訳す（海外コーチのときだけ。失敗しても返却は成功のまま）。
	s.translateReviewAfterWrite(r.Context(), rr)
	out := s.coachRequestJSON(rr, true)
	addCoachAthleteInfo(out, rr)
	resp := s.reviewResponseJSON(rs)
	if err := s.withAnnotationPhotos(r.Context(), s.pool, resp, rr.ID); err != nil {
		MapDBError(w, err)
		return
	}
	out["response"] = resp
	if err := s.withPremium(r.Context(), s.q, out, rr, true); err != nil {
		MapDBError(w, err)
		return
	}
	// 訳は、回答（sections・summary）と premium_groups を足した最後に付ける（本体 #916・#1565）。
	s.withReviewTranslations(r.Context(), out, rr)
	if err := s.filterReviewPlayback(r.Context(), out, rr.ID, "coach"); err != nil {
		MapDBError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	JSON(w, http.StatusOK, out)
}

// requiredPremiumFocusNote は、グループの「何を意識して取り組んでいるか・何が目的か・何を見てほしいか」を必須で受ける（本体 #1269）。
// 空白だけ・記号だけは未記入と同じに扱う。上限・連絡先ガードは任意だったときと同じ。
func requiredPremiumFocusNote(fields map[string]string, key string, value *string) *string {
	v := ""
	if value != nil {
		v = strings.TrimSpace(*value)
	}
	switch {
	case v == "" || meaningfulRunes(v) == 0:
		fields[key] = "何を意識して取り組んでいるか・何が目的か・何を見てほしいかを記入してください"
	case utf8.RuneCountInString(v) > maxPremiumFocusNoteChars:
		fields[key] = fmt.Sprintf("%d文字以内で記入してください", maxPremiumFocusNoteChars)
	case looksLikeContact(v):
		fields[key] = "URL・メールアドレス・電話番号・SNS の ID など、連絡先らしきものは書けません"
	}
	return &v
}
