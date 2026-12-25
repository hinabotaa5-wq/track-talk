package httpx

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/commerce"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/salestax"
	"github.com/hinata/track-talk/apps/api/internal/stripe"
	"github.com/hinata/track-talk/apps/api/internal/usdcheckout"
	"github.com/jackc/pgx/v5"
)

const usdCheckoutKind = "commerce_us"

var errUSDCheckoutClosed = errors.New("USD checkout expired or completed")

type usdReviewCheckoutRequest struct {
	AttemptID      uuid.UUID        `json:"attempt_id"`
	BillingAddress salestax.Address `json:"billing_address"`
	PriceCents     int64            `json:"price_cents"`
	CouponCents    int64            `json:"coupon_cents"`
	TaxCents       int64            `json:"tax_cents"`
	TotalCents     int64            `json:"total_cents"`
	CouponID       string           `json:"coupon_id"`
}

// The application carries validated fulfillment data. Tax evidence and money
// are kept apart in the typed checkout columns.
type usdReviewApplication struct {
	Tier     string                 `json:"tier"`
	Event    string                 `json:"event"`
	Events   []string               `json:"events,omitempty"`
	Standard *standardReviewContent `json:"standard,omitempty"`
	PB       *string                `json:"pb,omitempty"`
	GoalTime *string                `json:"goal_time,omitempty"`
	Groups   []premiumGroupReq      `json:"groups,omitempty"`
	// PremiumFormat は "video"（動画単位、本体 #2285）か空（旧グループ形式のスナップショット）。
	PremiumFormat     string               `json:"premium_format,omitempty"`
	HealthLevel       commerce.FilterLevel `json:"health_level"`
	HealthRedCount    int                  `json:"health_red_count,omitempty"`
	HealthYellowCount int                  `json:"health_yellow_count,omitempty"`
	Detections        []healthDetection    `json:"-"`
}

// detect records a detection for rewrite (#1891) and returns the original
// value; detected applications are rejected before anything is stored.
func (a *usdReviewApplication) detect(field string, value *string) *string {
	if value == nil {
		return nil
	}
	scan := commerce.ScanHealthText(*value)
	if scan.Level != commerce.FilterClear {
		a.Detections = append(a.Detections, healthDetection{Field: field, Terms: scan.Terms})
	}
	return value
}

func validatedUSDApplication(fields map[string]string, req reviewRequestReq) (usdReviewApplication, []string) {
	app := usdReviewApplication{Tier: req.Tier, Event: req.Event, HealthLevel: commerce.FilterClear}
	if !validCoachTier(req.Tier) {
		fields["tier"] = "枠を選んでください"
	}
	if req.Plan == planPremium {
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
		app.Events = events
		if len(events) > 0 {
			app.Event = events[0]
		}
	} else if !validReviewEvent(req.Event) {
		fields["event"] = "いまは100m・200m・400mだけ受け付けています"
	}
	if req.Plan == planStandard {
		content := validateStandardReviewContent(fields, req)
		content.Question = *app.detect("question", &content.Question)
		content.PB, content.GoalTime = app.detect("pb", content.PB), app.detect("goal_time", content.GoalTime)
		content.WindSpeed, content.BodyCondition = app.detect("wind_speed", content.WindSpeed), app.detect("body_condition", content.BodyCondition)
		content.FocusNote, content.SubjectDescription = app.detect("focus_note", content.FocusNote), app.detect("subject_description", content.SubjectDescription)
		app.Standard = &content
		return app, []string{req.VideoPublicID}
	}
	app.PB = app.detect("pb", optionalRequestText(fields, "pb", req.PB, 100))
	app.GoalTime = app.detect("goal_time", optionalRequestText(fields, "goal_time", req.GoalTime, 100))
	if len(req.Groups) > 0 {
		fields["groups"] = "申込みの形が変わりました。画面を更新して、もう一度申し込んでください"
	}
	app.PremiumFormat = "video"
	var videos []string
	for gi, group := range validatePremiumVideos(fields, req.Videos) {
		item := premiumGroupReq{Kind: group.kind, Title: &group.title, FocusNote: app.detect(fmt.Sprintf("videos.%d.note", gi), group.focusNote)}
		for _, video := range group.videos {
			prefix := fmt.Sprintf("videos.%d.", gi)
			item.Videos = append(item.Videos, premiumVideoReq{
				VideoPublicID: video.publicID, SubjectDescription: app.detect(prefix+"subject_description", video.subjectDescription),
				RaceTime: app.detect(prefix+"race_time", video.raceTime), WindSpeed: app.detect(prefix+"wind_speed", video.windSpeed),
				BodyCondition: app.detect(prefix+"body_condition", video.bodyCondition),
			})
			videos = append(videos, video.publicID)
		}
		app.Groups = append(app.Groups, item)
	}
	return app, videos
}

func (s *Server) createUSDReviewCheckout(w http.ResponseWriter, r *http.Request, p db.Profile, req reviewRequestReq) {
	fields := map[string]string{}
	input := req.USDCheckout
	if input == nil || input.AttemptID == uuid.Nil {
		Error(w, http.StatusUnprocessableEntity, "usd_quote_required", "請求先住所を入力して、税額と総額を確認してください。")
		return
	}
	if req.Plan == "" {
		req.Plan = planStandard
	}
	if !validCoachPlan(req.Plan) {
		FieldError(w, map[string]string{"plan": "プランを選び直してください"})
		return
	}
	if req.RequestedCoachID == nil || *req.RequestedCoachID == uuid.Nil {
		fields["requested_coach_id"] = "コーチを選んでください"
	}
	if req.Method != "card" || req.CouponID != nil {
		fields["method"] = "支払い方法を選んでください"
	}
	app, videos := validatedUSDApplication(fields, req)
	if len(app.Detections) > 0 {
		writeHealthDetectedError(w, healthScanOutcome{Level: commerce.FilterYellow, Detections: app.Detections})
		return
	}
	if len(fields) != 0 {
		FieldError(w, fields)
		return
	}
	normalizeUSBillingAddress(&input.BillingAddress)
	if err := input.BillingAddress.Validate(); err != nil {
		writeSalesTaxQuoteError(w, err)
		return
	}
	application, err := json.Marshal(app)
	if err != nil {
		MapDBError(w, err)
		return
	}
	requestJSON, err := json.Marshal(req)
	if err != nil {
		MapDBError(w, err)
		return
	}
	digest := sha256.Sum256(requestJSON)
	if _, known := s.stripe.KeyMode(); !known {
		Error(w, http.StatusServiceUnavailable, "payment_unavailable", "支払い画面を開けませんでした。少したってからもう一度お試しください")
		return
	}
	orderID := uuid.NewSHA1(uuid.NameSpaceOID, []byte("commerce-us:"+p.ID.String()+":"+input.AttemptID.String()))
	for i, videoID := range videos {
		field := "video_public_id"
		if req.Plan == planPremium {
			field = fmt.Sprintf("videos.%d.video_public_id", i)
		}
		if !s.uploadIssuedToMe(w, r, p.ID, videoID, field, "動画") {
			return
		}
		if err := s.cloud.CoachingVideoReady(r.Context(), videoID); err != nil {
			writeAssetReadyError(w, err, "動画")
			return
		}
	}
	// A23: 開放ゲート不足・未知値・Tier1停止中は注文を作らず販売不可。
	if err := s.requireUSLaunchGate(r.Context(), s.q); err != nil {
		writeUSDCheckoutError(w, err)
		return
	}
	warnExposure, err := s.prepareUSDCheckout(r.Context(), orderID, p.ID, req, digest[:], application, videos, purchaseSource(r))
	// 露出カウンタで止まったら運営者へ知らせる（同じ停止状態では繰り返さない、実行プロンプト A）。
	s.noteUSExposureResult(r.Context(), err)
	if err != nil {
		writeUSDCheckoutError(w, err)
		return
	}
	if warnExposure {
		s.notifyUSExposureOperator(r.Context(), "米国露出が8件に達しました", "露出上限10件のうち8件に達しました。10件で新規購入意図を止めます。")
	}
	var preparedApp usdReviewApplication
	if err := json.Unmarshal(application, &preparedApp); err == nil &&
		preparedApp.HealthLevel != "" && preparedApp.HealthLevel != commerce.FilterClear {
		s.notifyAdminsHealthReview(r.Context(), preparedApp.HealthLevel)
	}
	// 検証済みの請求先住所は保存せず、このリクエストの中だけで Stripe の Customer に渡す（本体 #2248）。
	session, err := s.openUSDCheckout(r.Context(), orderID.String(), p.ID, req.Plan, input.BillingAddress)
	if err != nil {
		writeUSDCheckoutError(w, err)
		return
	}
	JSON(w, http.StatusCreated, map[string]any{"id": orderID, "checkout_url": session.URL})
}

func normalizeUSBillingAddress(addr *salestax.Address) {
	addr.State = strings.ToUpper(strings.TrimSpace(addr.State))
	addr.ZIP = strings.TrimSpace(addr.ZIP)
	addr.Country = strings.ToUpper(strings.TrimSpace(addr.Country))
	if addr.Country == "" {
		addr.Country = "US"
	}
}

func (s *Server) lockUSDCheckoutEligibility(ctx context.Context, q *db.Queries, owner uuid.UUID) (string, error) {
	if _, err := q.LockUSDCheckoutResidence(ctx, owner); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	if err := s.requireReviewPurchaseEligibleQ(ctx, q, owner); err != nil {
		return "", err
	}
	country, state, err := residenceCountryState(ctx, q, owner)
	if err != nil {
		return "", err
	}
	if country != "US" {
		return "", &ticketRuleError{"residence_not_us", "米国居住の方のみご利用いただけます"}
	}
	// 本体 #1988：居住地の申告（州の変更を含む）から24時間は USD 決済を止める。変更そのものは止めない。
	// 基準は申告の保存時刻（profile_residences.declared_at。居住地の同意と同じトランザクションで更新）。
	residence, err := q.GetProfileResidence(ctx, owner)
	if err != nil {
		return "", err
	}
	if s.now().Before(residence.DeclaredAt.Add(usdResidenceWait)) {
		return "", errResidenceRecentlyChanged
	}
	return state, nil
}

// usdResidenceWait は居住地の申告から USD 決済を受け付けるまでの待ち時間（本体 #1988）。
const usdResidenceWait = 24 * time.Hour

var errResidenceRecentlyChanged = errors.New("residence recently changed")

func (s *Server) prepareUSDCheckout(ctx context.Context, orderID, owner uuid.UUID, req reviewRequestReq, digest, application []byte, videos []string, source string) (bool, error) {
	input := req.USDCheckout
	coachID := *req.RequestedCoachID
	isTest, _ := s.stripe.KeyMode()
	testFlag := commerce.No
	if isTest {
		testFlag = commerce.Yes
	}
	warn := false
	err := s.tx(ctx, func(q *db.Queries) error {
		if err := q.LockReviewRequester(ctx, owner); err != nil {
			return err
		}
		state, err := s.lockUSDCheckoutEligibility(ctx, q, owner)
		if err != nil {
			return err
		}
		collect, err := purchaseState(ctx, q, input.BillingAddress.State)
		if err != nil {
			return err
		}
		if existing, err := q.GetUSDCheckoutForUpdate(ctx, orderID.String()); err == nil {
			if !bytes.Equal(existing.RequestDigest, digest) || existing.DeclaredState != state {
				return commerce.ErrConflict
			}
			return nil
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		events := []string{req.Event}
		if req.Plan == planPremium && len(req.Events) > 0 {
			events = req.Events
		}
		var nominees []db.ListReviewNomineesRow
		for _, event := range events {
			rows, err := s.reviewNominees(ctx, q, owner, event, &coachID)
			if err != nil {
				return err
			}
			if len(rows) != 1 {
				return &ticketRuleError{"nomination_changed", "このコーチの受付状況が変わりました。別のコーチを選んでください"}
			}
			if nominees == nil {
				nominees = rows
			}
		}
		// 未確認コーチは米国向け販売不可（US配線 A18、サーバ側担保）。
		if err := requireCoachUSSellable(ctx, q, coachID); err != nil {
			return err
		}
		consentFields := map[string]string{}
		validateForeignCoachConsent(consentFields, nominees[0].CountryCode, req.foreignCoachConsentReq)
		// 言語が異なるコーチへの申込みは、この申込みの翻訳同意チェックが必須（本体 #2023）。
		s.validateTranslationConsent(ctx, consentFields, owner, coachID, req.translationConsentReq)
		if len(consentFields) > 0 {
			return &usdCheckoutFields{consentFields}
		}
		prices, err := s.effectiveCoachPrices(ctx, q, []uuid.UUID{coachID})
		if err != nil {
			return err
		}
		price := prices[coachID].Quotes[req.Plan]["US"]
		if !price.Available || price.Currency != "USD" || price.Amount <= 0 {
			return &ticketRuleError{"price_unconfirmed", "価格未確定のため、このコーチには申し込めません"}
		}
		if price.Amount != input.PriceCents {
			return errUSDQuoteChanged
		}
		videoLocks := slices.Clone(videos)
		slices.Sort(videoLocks)
		for _, videoID := range videoLocks {
			if err := lockUnusedCoachingVideo(ctx, q, &videoID, nil); err != nil {
				return err
			}
		}
		now := time.Now().UTC()
		coupon, discount, err := reserveUSDReviewCoupon(ctx, q, owner, orderID.String(), req, price.Amount, now)
		if err != nil {
			return err
		}
		tax, err := salestax.Calculate(price.Amount, coupon.DiscountMinor, input.BillingAddress, collect, s.salesTaxRateProvider)
		if err != nil {
			return &usdTaxError{err}
		}
		quote, err := usdQuoteFromSalesTax(tax)
		if err != nil {
			return err
		}
		if quote.CouponCents != input.CouponCents || quote.TaxCents != input.TaxCents || quote.TotalCents != input.TotalCents {
			return errUSDQuoteChanged
		}
		premium := req.Plan == planPremium
		units := []commerceUnitInput{{UnitID: orderID.String() + ":single", Kind: commerce.UnitSingle}}
		items := foreignProvisionStandardItems
		if premium {
			// 動画単位（本体 #2285）：回答単位は動画ごとで、まとめの単位は無い。
			units = make([]commerceUnitInput, 0, len(req.Videos))
			for i := range req.Videos {
				units = append(units, commerceUnitInput{UnitID: fmt.Sprintf("%s:group:%d", orderID, i+1), Kind: commerce.UnitGroup})
			}
			items = foreignProvisionPremiumItems
		}
		// 露出カウンタ: 注文作成と同じtxで同期的に数える（本体 #1903）。
		w, err := s.claimUSExposureIntent(ctx, q, owner, orderID.String(), now)
		if err != nil {
			return err
		}
		warn = w
		if _, err := createCommerceOrderQ(ctx, q, commerceOrderInput{
			OrderID: orderID.String(), UserID: owner, CoachID: coachID, Product: req.Plan,
			State: commerce.OrderUndeclared, IsTest: testFlag, Units: units,
		}); err != nil {
			return err
		}
		if _, err := s.reserveCommerceCapacityQ(ctx, q, commerceReservationInput{
			ReservationID: orderID.String(), IdempotencyKey: "us-checkout:" + orderID.String(),
			OrderID: orderID.String(), UserID: owner, CoachID: coachID, IsTest: testFlag, PremiumSale: premium, Now: now,
		}); err != nil {
			return err
		}
		var referral *string
		if discount.code != "" {
			referral = &discount.code
		} else if !req.UseCoupon {
			referral, err = usableUSDReferralCode(ctx, q, owner, req.ReferralCode)
			if err != nil {
				return err
			}
		}
		if _, err := q.CreateUSDCheckout(ctx, db.CreateUSDCheckoutParams{
			OrderID: orderID.String(), RequestDigest: digest, ReferralCode: referral, Application: application, VideoPublicIds: videos,
			BillingState: tax.State, BillingZip: input.BillingAddress.ZIP, DeclaredState: state,
			PriceCents: quote.PriceCents, CouponCents: quote.CouponCents, TaxCents: quote.TaxCents,
			TotalCents: quote.TotalCents, RateBps: tax.RateBps, CouponID: commerceStrPtr(coupon.CouponID),
			Language: req.USConsentLanguage, ReservedUntil: now.Add(commerce.ReservationHold),
			StripeExpiresAt: now.Truncate(time.Second).Add(32 * time.Minute),
		}); err != nil {
			return err
		}
		if err := q.RecordUSDCheckoutSource(ctx, orderID.String(), source); err != nil {
			return err
		}
		if discount.kind != "" {
			var pct *int16
			if discount.percent != 0 {
				pct = &discount.percent
			}
			if err := q.SetUSDCheckoutDiscountSnapshot(ctx, orderID.String(), discount.kind, pct,
				discount.gross, discount.offset, discount.referrer); err != nil {
				return err
			}
			if discount.offset > 0 {
				if _, err := q.ReferralOffsetApply(ctx, owner, "USD", -discount.offset, "offset_use", "offset-use:"+orderID.String()); err != nil {
					return err
				}
			}
		}
		// A14: 検知済み申込はマスキング後内容で審査キューへ入れる。
		var app usdReviewApplication
		if err := json.Unmarshal(application, &app); err == nil &&
			app.HealthLevel != "" && app.HealthLevel != commerce.FilterClear {
			outcome := healthScanOutcome{
				Level: app.HealthLevel, RedCount: app.HealthRedCount,
				YellowHits: app.HealthYellowCount,
				MaskedText: string(application),
			}
			if _, err := quarantineHealthText(ctx, q, "us_checkout", orderID.String(), orderID.String(), owner, outcome, now); err != nil {
				return err
			}
		}
		if err := recordForeignProvisionConsent(ctx, q, owner, owner, coachID, nominees[0].Name,
			nominees[0].CountryCode, "review", orderID, items); err != nil {
			return err
		}
		// 翻訳同意の申込単位の記録（ref は海外コーチ記録と同じく review / orderID）。決済完了時に再検証しない。
		if err := s.recordTranslationConsent(ctx, q, owner, coachID, translationConsentRef{translationRefReview, orderID}, req.translationConsentReq); err != nil {
			return err
		}
		return recordUSConsents(ctx, q, owner, req.USConsentLanguage, orderID.String())
	})
	return warn, err
}

type usdDiscountSnapshot struct {
	kind     string
	percent  int16
	gross    int64
	offset   int64
	referrer *uuid.UUID
	code     string
}

func reserveUSDReviewCoupon(ctx context.Context, q *db.Queries, owner uuid.UUID, orderID string, req reviewRequestReq, price int64, now time.Time) (commerce.Estimate, usdDiscountSnapshot, error) {
	input := req.USDCheckout
	if req.UseCoupon && req.ReferralDiscount {
		return commerce.Estimate{}, usdDiscountSnapshot{}, stackingError()
	}
	if req.ReferralDiscount {
		if input.CouponID != "" {
			return commerce.Estimate{}, usdDiscountSnapshot{}, errUSDQuoteChanged
		}
		referrer, code, err := resolveReferralDiscount(ctx, q, owner, req.ReferralCode)
		if err != nil {
			return commerce.Estimate{}, usdDiscountSnapshot{}, err
		}
		discount := price * int64(referralDiscountPercent) / 100
		return commerce.Estimate{DiscountMinor: discount, PriceMinor: price},
			usdDiscountSnapshot{kind: "referral_code", percent: referralDiscountPercent,
				gross: discount, referrer: &referrer, code: code}, nil
	}
	if !req.UseCoupon {
		if input.CouponID != "" {
			return commerce.Estimate{}, usdDiscountSnapshot{}, errUSDQuoteChanged
		}
		return commerce.Estimate{}, usdDiscountSnapshot{}, nil
	}
	if input.CouponID == "" {
		return commerce.Estimate{}, usdDiscountSnapshot{}, errUSDQuoteChanged
	}
	if _, err := q.ActivateDueReferralGrants(ctx, owner); err != nil {
		return commerce.Estimate{}, usdDiscountSnapshot{}, err
	}
	est, _, err := reserveCommerceCouponQ(ctx, q, commerceCouponReserveInput{
		CouponID: input.CouponID, OwnerID: owner, OrderCurrency: commerce.CurrencyUSD,
		PriceMinor: price, ReservationID: orderID, OrderID: orderID, Now: now,
	})
	if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, commerce.ErrCouponExpired) ||
		errors.Is(err, commerce.ErrCouponUnusable) || errors.Is(err, commerce.ErrConflict) {
		return commerce.Estimate{}, usdDiscountSnapshot{}, &ticketRuleError{"coupon_unavailable", "使えるクーポンがありません。別のお支払い方法を選んでください。"}
	}
	if err != nil {
		return commerce.Estimate{}, usdDiscountSnapshot{}, err
	}
	gross := est.DiscountMinor
	offsetBal, err := q.ReferralOffsetBalance(ctx, owner, "USD")
	if err != nil {
		return commerce.Estimate{}, usdDiscountSnapshot{}, err
	}
	applied := min(offsetBal, gross)
	est.DiscountMinor = gross - applied
	var pct int16
	if row, err := q.GetCommerceCoupon(ctx, input.CouponID); err == nil && row.DiscountPercent != nil {
		pct = *row.DiscountPercent
	}
	return est, usdDiscountSnapshot{kind: "coupon", percent: pct, gross: gross, offset: applied}, nil
}

// billing は確認画面で検証した請求先住所。DB・ログ・通知には出さず、Checkout の事前入力用の
// Stripe Customer にだけ渡す（本体 #2248）。
func (s *Server) openUSDCheckout(ctx context.Context, orderID string, owner uuid.UUID, plan string, billing salestax.Address) (stripe.CheckoutSession, error) {
	var session stripe.CheckoutSession
	err := s.tx(ctx, func(q *db.Queries) error {
		state, err := s.lockUSDCheckoutEligibility(ctx, q, owner)
		if err != nil {
			return err
		}
		row, err := q.GetUSDCheckoutForUpdate(ctx, orderID)
		if err != nil {
			return err
		}
		if row.DeclaredState != state {
			return commerce.ErrConflict
		}
		// 再送で住所だけ差し替えられないように、注文に記録した州・ZIP と一致しなければ止める（request digest の照合と二重に守る）。
		if billing.State != row.BillingState || billing.ZIP != row.BillingZip || billing.Country != "US" {
			return commerce.ErrConflict
		}
		collect, err := purchaseState(ctx, q, row.BillingState)
		if err != nil {
			return err
		}
		// Never reopen a zero-rate reservation after collection starts.
		if collect && s.salesTaxRateProvider == nil {
			return &usdTaxError{salestax.ErrRateRequired}
		}
		if collect != (row.RateBps > 0) {
			return errUSDQuoteChanged
		}
		isTest, known := s.stripe.KeyMode()
		o, err := q.GetCommerceOrder(ctx, orderID)
		if err != nil {
			return err
		}
		if !known || o.IsTest != isTest || o.UserID != owner || o.Product != plan {
			return commerce.ErrConflict
		}
		if err := requireCoachUSSellable(ctx, q, o.CoachID); err != nil {
			return err
		}
		if row.ClosedAt != nil || !time.Now().Before(row.ReservedUntil) || o.State != string(commerce.OrderUndeclared) || o.PaidAt != nil {
			return errUSDCheckoutClosed
		}
		if row.CheckoutID != nil {
			session, err = s.stripe.GetCheckoutSession(ctx, *row.CheckoutID)
			if err != nil {
				return fmt.Errorf("%w: %w", errStripe, err)
			}
			return validateUSDStripeSession(session, row, isTest)
		}
		if err := s.requireUSLaunchGate(ctx, q); err != nil {
			return err
		}
		quote := usdcheckout.Quote{PriceCents: row.PriceCents, CouponCents: row.CouponCents, TaxCents: row.TaxCents, TotalCents: row.TotalCents}
		params, err := usdcheckout.BuildCheckoutParams(orderID, quote, usdcheckout.Gate{
			USPurchaseEnabled: s.cfg.USPurchaseEnabled, ResidenceCountry: "US", AdultAssessed: true,
			TaxDetermined: true, CapacityAvailable: true,
		}, row.Language)
		if err != nil {
			return err
		}
		// 請求先住所を配送先として持つ Customer を作り、Checkout の配送先欄を事前入力させる（本体 #2248）。
		// 同じ注文の再送では同じ冪等キーで同じ Customer が返る（Session 作成だけが失敗した再送も含む）。
		customer, err := s.stripe.CreateUSCheckoutCustomer(ctx, stripe.USCustomerAddress{
			Email: checkoutContactEmail(ctx, owner),
			Name:  strings.TrimSpace(billing.Name), Line1: strings.TrimSpace(billing.Line1), City: strings.TrimSpace(billing.City),
			State: row.BillingState, PostalCode: row.BillingZip,
		}, map[string]string{"order_id": orderID, "kind": usdCheckoutKind}, "us-checkout-customer-"+orderID)
		if err != nil {
			return fmt.Errorf("%w: %w", errStripe, err)
		}
		if customer.ID == "" {
			return fmt.Errorf("%w: invalid Stripe customer response", errStripe)
		}
		page := s.cfg.WebBaseURL + "/coaching/checkout/" + orderID
		session, err = s.stripe.CreateCheckoutSession(ctx, stripe.CheckoutParams{
			Name: usdCheckoutName(plan, params.Locale), SuccessURL: page, CancelURL: page,
			Reference: orderID, Metadata: withCoachMetadata(map[string]string{"kind": usdCheckoutKind, "order_id": orderID}, &o.CoachID, row.PriceCents),
			ExpiresAt: row.StripeExpiresAt, IdempotencyKey: "us-checkout-" + orderID,
			// Stripe exposes Apple Pay and Google Pay as card wallets（usdcheckout が "card" だけを返す）。
			PaymentMethodTypes: params.PaymentMethodTypes,
			USD: &stripe.USDCheckoutParams{AmountCents: params.AmountCents, Locale: params.Locale,
				RequestThreeDSecure: params.RequestThreeDSecure, Customer: customer.ID},
		})
		if err != nil {
			return fmt.Errorf("%w: %w", errStripe, err)
		}
		if err := validateUSDStripeSession(session, row, isTest); err != nil {
			return err
		}
		_, err = q.SetUSDCheckoutSessionID(ctx, db.SetUSDCheckoutSessionIDParams{OrderID: orderID, CheckoutID: session.ID})
		return err
	})
	return session, err
}

// restoreUnpaidUSDHoldOffset は、払われずに確保が切れたドルの注文で、クーポン確保時に差し引いた紹介の相殺
// （offset_use）を戻す（本体 #2488）。円の releaseReviewCoupon、ドルの全額返金（usd_refund.go）と同じ
// kind・冪等キー（offset-restore:注文ID）を使うので、同じ注文で二重に戻らない。支払い済みの注文は戻さない
// （使ったクーポンの相殺は、全額返金のときだけ返金側が戻す）。
func restoreUnpaidUSDHoldOffset(ctx context.Context, q *db.Queries, orderID string) error {
	if orderID == "" {
		return nil
	}
	kind, _, _, off, _, err := q.USDCheckoutDiscountSnapshot(ctx, orderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if kind == nil || *kind != "coupon" || off <= 0 {
		return nil
	}
	order, err := q.GetCommerceOrder(ctx, orderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if order.PaidAt != nil {
		return nil
	}
	_, err = q.ReferralOffsetApply(ctx, order.UserID, "USD", off, "offset_restore", "offset-restore:"+orderID)
	return err
}

// Stripe's hosted session cannot automatically expire before its minimum
// lifetime. Close an open session before making the coupon spendable again.
// A completed payment keeps its hold for the completion handler.
// Once expiry is confirmed, the unpaid order's US exposure intent is released
// too (#2179); paid intents are kept by the delete query itself.
func (s *Server) canReleaseExpiredUSDHold(ctx context.Context, q *db.Queries, orderID string) (bool, error) {
	row, err := q.GetUSDCheckoutForUpdate(ctx, orderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if row.ClosedAt != nil {
		if err := releaseUSExposureIntent(ctx, q, orderID); err != nil {
			return false, err
		}
		return true, nil
	}
	if row.CheckoutID == nil {
		if err := q.CloseUSDCheckout(ctx, orderID); err != nil {
			return false, err
		}
		if err := releaseUSExposureIntent(ctx, q, orderID); err != nil {
			return false, err
		}
		return true, nil
	}
	session, err := s.stripe.GetCheckoutSession(ctx, *row.CheckoutID)
	if err != nil {
		return false, err
	}
	if session.Status == "open" {
		session, err = s.stripe.ExpireCheckoutSession(ctx, *row.CheckoutID)
		if err != nil {
			// Stripe may have completed the payment concurrently.
			return false, err
		}
	}
	if session.ID != *row.CheckoutID || session.Status != "expired" {
		return false, nil
	}
	if err := q.CloseUSDCheckout(ctx, orderID); err != nil {
		return false, err
	}
	if err := releaseUSExposureIntent(ctx, q, orderID); err != nil {
		return false, err
	}
	return true, nil
}

func validateUSDStripeSession(session stripe.CheckoutSession, row db.CommerceUsCheckout, isTest bool) error {
	if session.ID == "" || session.Livemode == isTest || session.ClientReferenceID != row.OrderID ||
		session.Currency != "usd" || int64(session.AmountTotal) != row.TotalCents ||
		session.ExpiresAt != row.StripeExpiresAt.Unix() ||
		(row.CheckoutID != nil && session.ID != *row.CheckoutID) ||
		session.Metadata["kind"] != usdCheckoutKind || session.Metadata["order_id"] != row.OrderID {
		return fmt.Errorf("%w: invalid USD checkout response", errStripe)
	}
	if session.Status != "open" || session.URL == "" {
		return errUSDCheckoutClosed
	}
	return nil
}

func usdCheckoutName(plan, locale string) string {
	if locale == "ja" {
		if plan == planPremium {
			return "プレミアム"
		}
		return "スタンダード"
	}
	if plan == planPremium {
		return "Premium"
	}
	return "Standard"
}

var errUSDQuoteChanged = errors.New("USD checkout quote changed")

type usdTaxError struct{ error }
type usdCheckoutFields struct{ fields map[string]string }

func (*usdCheckoutFields) Error() string { return "invalid USD checkout fields" }

func writeUSDCheckoutError(w http.ResponseWriter, err error) {
	var fields *usdCheckoutFields
	var tax *usdTaxError
	switch {
	case errors.As(err, &fields):
		FieldError(w, fields.fields)
	case errors.As(err, &tax):
		writeSalesTaxQuoteError(w, tax.error)
	case errors.Is(err, errUSDQuoteChanged), errors.Is(err, commerce.ErrConflict):
		Error(w, http.StatusConflict, "usd_quote_changed", "見積りが変わりました。もう一度ご確認ください。")
	case errors.Is(err, errUSExposureUserLimit):
		Error(w, http.StatusConflict, "us_exposure_user_limit", "お支払いが済んでいないお申込みがあります。そちらを完了するか、しばらくたってからお試しください")
	case errors.Is(err, errLaunchGateClosed), errors.Is(err, errUSExposureLimit), errors.Is(err, errUSExposureNotStarted), errors.Is(err, errUSAutoCutoff):
		Error(w, http.StatusConflict, "us_launch_gate_closed", "米国での販売は現在受け付けていません。")
	case errors.Is(err, errResidenceRecentlyChanged):
		Error(w, http.StatusConflict, "residence_recently_changed", "お住まいの地域を変更した直後のため、24時間後からお申し込みいただけます")
	case errors.Is(err, errUSDCheckoutClosed):
		Error(w, http.StatusConflict, "usd_checkout_closed", "この支払い画面の受付は終了しました。")
	case errors.Is(err, errCommerceCapacityFull):
		Error(w, http.StatusConflict, "coach_capacity_full", "このコーチは現在受付を停止しています")
	default:
		writeCheckoutError(w, err)
	}
}

func (s *Server) myUSDCheckout(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
		return
	}
	row, err := s.q.GetOwnedUSDCheckout(r.Context(), db.GetOwnedUSDCheckoutParams{OrderID: id.String(), UserID: p.ID})
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, row)
}
