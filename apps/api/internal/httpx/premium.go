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

// プレミアム（本体 #1053、補足 7231984993・補足2 7231991592 の再設計、本体 #2285 で動画単位化）。
// 新規申込みは動画単位：動画1本ごとに選手記入欄1つ（500文字まで）を持ち、合計1〜5本を送る。
// コーチは動画ごとに自由記入で返し、まとめは無い。テーマ／グループは廃止した。
// 内部保存は既存テーブルを再利用し、新規依頼は1動画＝1グループ行（kind=other、title=動画n、
// focus_note=選手記入）として保存する。新旧は answer_min_length_version で区別する
// （新規プレミアムは版2、旧プレミアムは版1以下）。既存依頼は変換せず、旧グループ構造のまま
// 表示・回答できる。上限は新規申込みのみで、既存の6本依頼の閲覧・回答は壊さない。
// 決済・クーポン・未成年チェック・返却期限・対応中の扱いはスタンダードと同じ仕組みを通す。
// プレミアムで申し込めるのは、プレミアム価格（価格申請制で有効になった価格）があるコーチだけ。

// プランの値は価格申請制（本体 #1052）と同じ standard／premium を使う。
const (
	planStandard = coachPlanStandard
	planPremium  = coachPlanPremium

	maxPremiumVideos = 5
	maxPremiumGroups = 5
	// 旧グループのテーマ名と、旧グループごとの「何を意識して取り組んでいるか・何が目的か」の上限。
	maxPremiumGroupTitleChars = 30
	maxPremiumFocusNoteChars  = 300
	// 動画単位（本体 #2285）の選手記入欄の上限。動画ごと500文字。
	maxPremiumVideoNoteChars = 500
	// 動画単位の新規プレミアム依頼の版。旧プレミアムは版1以下、スタンダードは版1。
	premiumVideoFormatVersion = 2
	// 返却のグループごとの記入と、最後のまとめの上限。
	maxPremiumSectionChars = 2000
	maxPremiumSummaryChars = 2000
)

// 旧グループのテーマ名ラベル。既存依頼の表示と、テンプレ名かどうか（翻訳要否）の判定に使う。
var premiumKindLabels = map[string]string{
	"race": "レース", "start": "スタート", "second_half": "後半", "practice": "トレーニング", "other": "その他",
}

// premiumKindLegacyLabels は、#2053 より前の既定のテーマ名。既存のグループの title に残っている。
var premiumKindLegacyLabels = map[string]string{"race": "レース全体", "practice": "練習"}

// isPremiumTemplateTitle は、グループの title がテンプレの既定名（今の名前か #2053 より前の名前）のままか。
func isPremiumTemplateTitle(kind, title string) bool {
	return title == premiumKindLabels[kind] || (premiumKindLegacyLabels[kind] != "" && title == premiumKindLegacyLabels[kind])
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

// premiumVideoUnitReq は、動画単位（本体 #2285）の申込みの動画1本と、その動画の選手記入欄。
type premiumVideoUnitReq struct {
	VideoPublicID      string  `json:"video_public_id"`
	SubjectDescription *string `json:"subject_description"`
	RaceTime           *string `json:"race_time"`
	WindSpeed          *string `json:"wind_speed"`
	Note               *string `json:"note"`
}

// premiumFormat は依頼の形。動画単位（本体 #2285）は "video"、旧グループ構造は "group"。
func premiumFormat(rr db.ReviewRequest) string {
	if rr.AnswerMinLengthVersion >= premiumVideoFormatVersion {
		return "video"
	}
	return "group"
}

// validatePremiumVideos は、動画単位の申込み（1〜5本、動画ごとに記入欄500文字まで）を確かめ、
// 内部保存の形（1動画＝1グループ行）に変換する。誤りは fields に videos.{i}.* で入れる。
func validatePremiumVideos(fields map[string]string, units []premiumVideoUnitReq) []premiumGroup {
	switch {
	case len(units) == 0:
		fields["videos"] = "動画を1本以上追加してください"
		return nil
	case len(units) > maxPremiumVideos:
		fields["videos"] = fmt.Sprintf("動画は全部で%d本までです", maxPremiumVideos)
		return nil
	}
	seenVideo := map[string]bool{}
	out := make([]premiumGroup, 0, len(units))
	for i, u := range units {
		key := fmt.Sprintf("videos.%d", i)
		pg := premiumGroup{kind: "other", title: fmt.Sprintf("動画%d", i+1),
			focusNote: requiredPremiumNote(fields, key+".note", u.Note, maxPremiumVideoNoteChars)}
		if u.VideoPublicID == "" || !cloudinary.ValidCoachingPublicID(u.VideoPublicID) {
			fields[key+".video_public_id"] = "動画を選んでください"
			out = append(out, pg)
			continue
		}
		if seenVideo[u.VideoPublicID] {
			fields[key+".video_public_id"] = "同じ動画は1回だけ追加できます"
			out = append(out, pg)
			continue
		}
		seenVideo[u.VideoPublicID] = true
		pg.videos = append(pg.videos, premiumVideo{
			publicID:           u.VideoPublicID,
			subjectDescription: requiredSubjectDescription(fields, key+".subject_description", u.SubjectDescription),
			raceTime:           optionalRequestText(fields, key+".race_time", u.RaceTime, 100),
			windSpeed:          optionalRequestText(fields, key+".wind_speed", u.WindSpeed, 50),
		})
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
	if len(req.Groups) > 0 {
		fields["groups"] = "申込みの形が変わりました。画面を更新して、もう一度申し込んでください"
	}
	groups := validatePremiumVideos(fields, req.Videos)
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
	if err := requireReviewDeclaration(r.Context(), p, payments, req.minorDeclarationReq); err != nil {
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
		// 動画単位（本体 #2285）の新規プレミアムは版2。旧依頼・スタンダードは版1以下。
		AnswerMinLengthVersion: premiumVideoFormatVersion,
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
			// タイム・風速は、旧形式ではレースのグループの動画だけ、動画単位ではどの動画にも書ける。
			// 値があるものだけ出す（旧データの表示は変わらない）。
			if v.RaceTime != nil || v.WindSpeed != nil || v.BodyCondition != nil {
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
	if rr.HealthHoldAt != nil || rr.Plan != planPremium {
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
	out["premium_format"] = premiumFormat(rr)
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

// validatePremiumSections は、返却の記入を確かめる。動画単位（版2）は動画ごとに、旧形式はグループごとに
// 1つずつ書き、無い位置には書けない。項目分けはしない自由記入。
// 最低は版2が100文字／50 words、版1が200文字／100 words、版0は最低なし。
func validatePremiumSections(fields map[string]string, sections []premiumSectionReq, groups []db.ReviewRequestVideoGroup, minLengthVersion int16, locale string) []premiumSection {
	videoFormat := minLengthVersion >= premiumVideoFormatVersion
	minJP, minEN, minMessage, minMessageEN := premiumSectionMinJP, premiumSectionMinEN, "このグループは200文字以上で入力してください", "このグループは100 words以上で入力してください"
	if videoFormat {
		minJP, minEN, minMessage, minMessageEN = premiumVideoMinJP, premiumVideoMinEN, "この動画は100文字以上で入力してください", "この動画は50 words以上で入力してください"
	}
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
					{key: key, message: minMessage, messageEN: minMessageEN, value: body, minJP: minJP, minEN: minEN},
				})
			}
		}
	}
	out := make([]premiumSection, 0, len(groups))
	for _, g := range groups {
		key := fmt.Sprintf("sections.%d", g.Position)
		if byGroup[g.Position] == "" {
			if _, bad := fields[key]; !bad {
				if videoFormat {
					fields[key] = g.Title + "への回答を入力してください"
				} else {
					fields[key] = "「" + g.Title + "」を入力してください"
				}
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
	videoFormat := current.AnswerMinLengthVersion >= premiumVideoFormatVersion
	if videoFormat {
		// 動画単位（本体 #2285）にまとめは無い。送られたら欄エラーで知らせる。
		if summary != "" {
			fields["summary"] = "この依頼にまとめはありません。動画ごとに回答してください"
		}
		summary = ""
	} else {
		switch {
		case summary == "":
			fields["summary"] = "まとめを入力してください"
		case utf8.RuneCountInString(summary) > maxPremiumSummaryChars:
			fields["summary"] = fmt.Sprintf("まとめは%d文字以内で入力してください", maxPremiumSummaryChars)
		case looksLikeContact(summary):
			fields["summary"] = "URL・メールアドレス・電話番号・SNS の ID など、連絡先らしきものは書けません"
		}
	}
	sections := validatePremiumSections(fields, req.Sections, groups, current.AnswerMinLengthVersion, p.Locale)
	if !videoFormat && current.AnswerMinLengthVersion >= 1 && summary != "" {
		validateAnswerMinLength(fields, "", "", "", 0, 0, p.Locale, []answerMinField{
			{key: "summary", message: "まとめは100文字以上で入力してください", messageEN: "まとめは50 words以上で入力してください", value: summary, minJP: premiumSummaryMinJP, minEN: premiumSummaryMinEN},
		})
	}
	rejectDemoVideo(fields, req.DemoVideoPublicID, req.DemoVideoNote)
	if len(req.AnnotationPhotoIDs) > 0 {
		if videoFormat {
			fields["annotation_photo_ids"] = "注釈写真は動画ごとに付けてください"
		} else {
			fields["annotation_photo_ids"] = "注釈写真はグループごとに付けてください（まとめには付けられません）"
		}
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
	// 代金の仮押さえが切れた依頼は返却させない（本体 B-1）。返却すると代金を受け取れず、報酬も付かない。
	// 依頼は tick（または payment_intent.canceled の Webhook）が終了にして選手・コーチに知らせる。
	if lapsed, err := q.ReviewPaymentLapsed(r.Context(), rr.ID); err != nil {
		MapDBError(w, err)
		return
	} else if lapsed {
		Error(w, http.StatusConflict, "conflict", errReviewPaymentLapsedMessage)
		return
	}
	var summaryPtr *string
	if summary != "" {
		summaryPtr = &summary
	}
	rs, err := q.CreatePremiumReviewResponse(r.Context(), db.CreatePremiumReviewResponseParams{
		RequestID: rr.ID, CoachID: &p.ID, Summary: summaryPtr,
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
	// 健康情報の検知は記録と運営への通知だけ。回答は書き換えず、返却も止めない（表示停止は運営が判断する）。
	detection, err := recordHealthDetection(r.Context(), q, rr.ID, healthDetectionAnswer, healthDetectionPremiumResponse,
		detectPremiumResponseHealth(summary, sections), time.Now())
	if err != nil {
		MapDBError(w, err)
		return
	}
	// クーポンは返却で使用済にする（本体 #1031 と同じ）。
	returnedAt := time.Now().UTC()
	if err := s.markUSDOrderProvidedQ(r.Context(), q, rr.ID, returnedAt, p.ID); err != nil {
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
	// USD 注文の報酬記録を同じトランザクションで自動計上する（本体 #2320）。計上できなくても返却は止めない。
	s.premiumRewardAutoAccrueTx(r.Context(), tx, rr.ID, p.ID, returnedAt)
	if err := tx.Commit(r.Context()); err != nil {
		MapDBError(w, err)
		return
	}
	s.notifyHealthDetection(r.Context(), detection)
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
	s.attachCoachUSDRewardAfterWrite(r.Context(), out)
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

// requiredPremiumFocusNote は、旧グループの「何を意識して取り組んでいるか・何が目的か・何を見てほしいか」を必須で受ける（本体 #1269）。
func requiredPremiumFocusNote(fields map[string]string, key string, value *string) *string {
	return requiredPremiumNote(fields, key, value, maxPremiumFocusNoteChars)
}

// requiredPremiumNote は、選手記入欄を必須で受ける。空白だけ・記号だけは未記入と同じに扱う。
// 上限は旧グループが300文字、動画単位（本体 #2285）が500文字。
func requiredPremiumNote(fields map[string]string, key string, value *string, maxChars int) *string {
	v := ""
	if value != nil {
		v = strings.TrimSpace(*value)
	}
	switch {
	case v == "" || meaningfulRunes(v) == 0:
		fields[key] = "何を意識して取り組んでいるか・何が目的か・何を見てほしいかを記入してください"
	case utf8.RuneCountInString(v) > maxChars:
		fields[key] = fmt.Sprintf("%d文字以内で記入してください", maxChars)
	case looksLikeContact(v):
		fields[key] = "URL・メールアドレス・電話番号・SNS の ID など、連絡先らしきものは書けません"
	}
	return &v
}
