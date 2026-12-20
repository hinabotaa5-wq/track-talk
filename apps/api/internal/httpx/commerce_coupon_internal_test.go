package httpx

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/commerce"
)

// A06: クーポン永続化アダプタの統合テスト。ローカル Postgres が無い環境では
// commerceTestServer が skip する。通知はベル書き込みのみで実送信しない。

func usCouponTerms(t *testing.T) commerce.CouponTerms {
	t.Helper()
	terms, err := commerce.USCouponTerms(160_000_000) // 初期レート160 → $6.50×2
	if err != nil {
		t.Fatal(err)
	}
	if terms.FaceMinor != 650 || terms.MinPriceMinor != 2000 || terms.ExpiryMonths != 6 {
		t.Fatalf("US terms = %+v, want $6.50 / P>=$20 / 6 months", terms)
	}
	return terms
}

func recordCount(t *testing.T, s *Server, referrer, referee uuid.UUID, countID, orderID string, purchasedAt, now time.Time, terms commerce.CouponTerms) string {
	t.Helper()
	pairKey, err := s.recordCommerceReferralCount(context.Background(), commerceReferralCountInput{
		CountID: countID, OrderID: orderID, ReferrerID: referrer, RefereeID: referee,
		PurchasedAt: purchasedAt, Terms: terms, Now: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	return pairKey
}

func TestCommerceCouponAttributionPairAndActivation(t *testing.T) {
	t.Skip("#2088: 旧制度（友達2人で25%・周単位）の前提テスト。新制度の検証は TestReferralBoth20OffDiscountAndGrant と TestCoachingReferralFromCapturedReviews。旧テストの新制度への書き換えは残件としてPR本文に明記")
	s := commerceTestServer(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	referrer, referee1, referee2 := uuid.New(), uuid.New(), uuid.New()
	terms := usCouponTerms(t)

	// 帰属90日: 境界ちょうどは内、1秒過ぎは外。付け替えは競合。
	if err := s.recordCommerceAttribution(ctx, referrer, referee1, now); err != nil {
		t.Fatal(err)
	}
	if err := s.recordCommerceAttribution(ctx, referrer, referee1, now); err != nil {
		t.Fatalf("attribution replay: %v", err)
	}
	if err := s.recordCommerceAttribution(ctx, uuid.New(), referee1, now); !errors.Is(err, commerce.ErrConflict) {
		t.Fatalf("attribution reassignment accepted: %v", err)
	}
	if counts, _, err := s.commerceAttributionCounts(ctx, referee1, now.Add(commerce.AttributionWindow)); err != nil || !counts {
		t.Fatalf("90d boundary counts=%v err=%v", counts, err)
	}
	if counts, _, err := s.commerceAttributionCounts(ctx, referee1, now.Add(commerce.AttributionWindow+time.Second)); err != nil || counts {
		t.Fatalf("past 90d counts=%v err=%v", counts, err)
	}

	// 1件目は繰越し、2件目でペア成立＋pending 2枚。再送で二重発行しない。
	if key := recordCount(t, s, referrer, referee1, "c1", "ord-1", now, now, terms); key != "" {
		t.Fatalf("first count formed pair %q", key)
	}
	pairKey := recordCount(t, s, referrer, referee2, "c2", "ord-2", now, now, terms)
	if pairKey == "" {
		t.Fatal("second count did not form pair")
	}
	if replay := recordCount(t, s, referrer, referee2, "c2", "ord-2", now, now, terms); replay != pairKey {
		t.Fatalf("replay pair=%q want %q", replay, pairKey)
	}
	coupons, err := s.listCommerceCoupons(ctx, referrer, commerce.CurrencyUSD)
	if err != nil || len(coupons) != 1 {
		t.Fatalf("coupons=%d err=%v, want 1 pending", len(coupons), err)
	}
	for _, coupon := range coupons {
		if coupon.Status != commerce.CouponPending || coupon.BalanceMinor != 0 || coupon.Terms.DiscountPercent == nil || *coupon.Terms.DiscountPercent != 25 {
			t.Fatalf("pending coupon = %+v", coupon)
		}
	}
	// クーポン利用注文はカウントしない。
	if _, err := s.recordCommerceReferralCount(ctx, commerceReferralCountInput{
		CountID: "c3", OrderID: "ord-3", ReferrerID: referrer, RefereeID: uuid.New(),
		PurchasedAt: now, CouponUsed: true, Terms: terms, Now: now,
	}); !errors.Is(err, commerce.ErrCouponUnusable) {
		t.Fatalf("coupon-used count accepted: %v", err)
	}

	// 提供完了+14日未満は pending のまま、14日ちょうどで2枚同時 available。
	completed := now.Add(48 * time.Hour)
	outcomes := [2]commerce.OrderOutcome{
		{OrderID: "ord-1", ProvisionCompletedAt: completed, ProvidedUnits: 1},
		{OrderID: "ord-2", ProvisionCompletedAt: completed, ProvidedUnits: 1},
	}
	if dissolved, err := s.evaluateCommerceCouponPair(ctx, pairKey, outcomes, completed.Add(commerce.QualityClaimWindow-time.Second), terms); err != nil || dissolved {
		t.Fatalf("early evaluate dissolved=%v err=%v", dissolved, err)
	}
	activateAt := completed.Add(commerce.QualityClaimWindow)
	if dissolved, err := s.evaluateCommerceCouponPair(ctx, pairKey, outcomes, activateAt, terms); err != nil || dissolved {
		t.Fatalf("activate dissolved=%v err=%v", dissolved, err)
	}
	coupons, err = s.listCommerceCoupons(ctx, referrer, commerce.CurrencyUSD)
	if err != nil || len(coupons) != 1 {
		t.Fatalf("coupons=%d err=%v", len(coupons), err)
	}
	for _, coupon := range coupons {
		if coupon.Status != commerce.CouponAvailable || coupon.ExpiresAt.IsZero() {
			t.Fatalf("activated coupon = %+v", coupon)
		}
		if want := commerce.AddCalendarMonths(activateAt, 6); !coupon.ExpiresAt.Equal(want) {
			t.Fatalf("expiry=%v want %v (6 calendar months)", coupon.ExpiresAt, want)
		}
	}
	// JPY 一覧には USD クーポンが混ざらない。
	if jpy, err := s.listCommerceCoupons(ctx, referrer, commerce.CurrencyJPY); err != nil || len(jpy) != 0 {
		t.Fatalf("JPY list leaked USD coupons: %d %v", len(jpy), err)
	}
}

func TestCommerceCouponReserveCommitReleaseConcurrency(t *testing.T) {
	s := commerceTestServer(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	referrer := uuid.New()
	terms := usCouponTerms(t)
	recordCount(t, s, referrer, uuid.New(), "c1", "ord-1", now, now, terms)
	pairKey := recordCount(t, s, referrer, uuid.New(), "c2", "ord-2", now, now, terms)
	outcomes := [2]commerce.OrderOutcome{
		{OrderID: "ord-1", ProvisionCompletedAt: now, ProvidedUnits: 1},
		{OrderID: "ord-2", ProvisionCompletedAt: now, ProvidedUnits: 1},
	}
	activateAt := now.Add(commerce.QualityClaimWindow)
	if _, err := s.evaluateCommerceCouponPair(ctx, pairKey, outcomes, activateAt, terms); err != nil {
		t.Fatal(err)
	}
	coupons, err := s.listCommerceCoupons(ctx, referrer, commerce.CurrencyUSD)
	if err != nil || len(coupons) != 1 {
		t.Fatalf("coupons=%d err=%v", len(coupons), err)
	}
	couponID := coupons[0].ID

	// 25%OFFは$20未満で使える。他人・他通貨は使えない。
	for _, in := range []commerceCouponReserveInput{
		{CouponID: couponID, OwnerID: uuid.New(), OrderCurrency: commerce.CurrencyUSD, PriceMinor: 5000, ReservationID: "r-other", OrderID: "buy-other", Now: activateAt},
		{CouponID: couponID, OwnerID: referrer, OrderCurrency: commerce.CurrencyJPY, PriceMinor: 5000, ReservationID: "r-jpy", OrderID: "buy-jpy", Now: activateAt},
	} {
		if _, _, err := s.reserveCommerceCoupon(ctx, in); !errors.Is(err, commerce.ErrCouponUnusable) {
			t.Fatalf("unusable reserve accepted: %+v err=%v", in, err)
		}
	}

	estimateBelowMinimum, err := coupons[0].EstimateUse(referrer.String(), commerce.CurrencyUSD, 1999, false, activateAt)
	if err != nil || estimateBelowMinimum.DiscountMinor != 499 {
		t.Fatalf("no minimum and floor: %+v err=%v", estimateBelowMinimum, err)
	}

	// 競合する仮確保は1つだけ勝つ。残高は負にならない。
	const attempts = 6
	var wg sync.WaitGroup
	errs := make([]error, attempts)
	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, _, errs[i] = s.reserveCommerceCoupon(ctx, commerceCouponReserveInput{
				CouponID: couponID, OwnerID: referrer, OrderCurrency: commerce.CurrencyUSD,
				PriceMinor: 5000, ReservationID: uuid.NewString(), OrderID: uuid.NewString(), Now: activateAt,
			})
		}(i)
	}
	wg.Wait()
	wins := 0
	for _, err := range errs {
		if err == nil {
			wins++
		}
	}
	if wins != 1 {
		t.Fatalf("concurrent reserves wins=%d errs=%v", wins, errs)
	}
	held, err := s.q.GetCommerceCoupon(ctx, couponID)
	if err != nil || held.Status != "reserved" || held.BalanceMinor != 0 || held.ReservedMinor != 1250 {
		t.Fatalf("held coupon = %+v err=%v", held, err)
	}
	reservationID := *held.ReservationID
	orderID := *held.ReservedOrderID

	// 同じ確保の再送は冪等 (二重に引かない)。
	estimate, _, err := s.reserveCommerceCoupon(ctx, commerceCouponReserveInput{
		CouponID: couponID, OwnerID: referrer, OrderCurrency: commerce.CurrencyUSD,
		PriceMinor: 5000, ReservationID: reservationID, OrderID: orderID, Now: activateAt,
	})
	if err != nil || estimate.DiscountMinor != 1250 {
		t.Fatalf("reserve replay estimate=%+v err=%v", estimate, err)
	}

	// 30分ちょうどは確保中、過ぎたら tick で解放され残高が戻る。
	result, err := s.runCommerceCouponTick(ctx, activateAt.Add(commerce.ReservationHold))
	if err != nil || result.ReservationsReleased != 0 {
		t.Fatalf("tick at hold boundary: %+v %v", result, err)
	}
	result, err = s.runCommerceCouponTick(ctx, activateAt.Add(commerce.ReservationHold+time.Second))
	if err != nil || result.ReservationsReleased != 1 {
		t.Fatalf("tick past hold: %+v %v", result, err)
	}
	// tick 再実行は無操作。
	result, err = s.runCommerceCouponTick(ctx, activateAt.Add(commerce.ReservationHold+time.Hour))
	if err != nil || result.ReservationsReleased != 0 {
		t.Fatalf("tick rerun: %+v %v", result, err)
	}

	// 再確保→消費で used。再送 commit は無操作、解放は競合。
	if _, _, err := s.reserveCommerceCoupon(ctx, commerceCouponReserveInput{
		CouponID: couponID, OwnerID: referrer, OrderCurrency: commerce.CurrencyUSD,
		PriceMinor: 5000, ReservationID: "r-final", OrderID: "buy-final", Now: activateAt.Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	committed, err := s.commitCommerceCoupon(ctx, couponID, "r-final", activateAt.Add(2*time.Hour))
	if err != nil || committed.Status != commerce.CouponUsed || committed.BalanceMinor != 0 {
		t.Fatalf("commit = %+v err=%v", committed, err)
	}
	if _, err := s.commitCommerceCoupon(ctx, couponID, "r-final", activateAt.Add(3*time.Hour)); err != nil {
		t.Fatalf("commit replay: %v", err)
	}
	if _, err := s.releaseCommerceCoupon(ctx, couponID, "r-final", activateAt.Add(3*time.Hour)); err == nil {
		t.Fatal("release after commit accepted (double spend path)")
	}

	// 返金相殺の戻しは冪等で、額面を超えない。
	restored, err := s.restoreCommerceCouponOffset(ctx, couponID, 1250, "refund-1", activateAt.Add(4*time.Hour))
	if err != nil || restored.Status != commerce.CouponAvailable || restored.BalanceMinor != 0 {
		t.Fatalf("restore = %+v err=%v", restored, err)
	}
	restored, err = s.restoreCommerceCouponOffset(ctx, couponID, 1250, "refund-1", activateAt.Add(5*time.Hour))
	if err != nil || restored.BalanceMinor != 0 {
		t.Fatalf("restore replay double-credited: %+v err=%v", restored, err)
	}
}

func TestCommerceCouponClockStopExpiryAndReminders(t *testing.T) {
	s := commerceTestServer(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	referrer := uuid.New()
	// 期限前通知のベル書き込み先 (notifications.recipient_id FK)。
	if _, err := s.pool.Exec(ctx, `INSERT INTO profiles (id) VALUES ($1) ON CONFLICT (id) DO NOTHING`, referrer); err != nil {
		t.Fatal(err)
	}
	terms := usCouponTerms(t)
	recordCount(t, s, referrer, uuid.New(), "c1", "ord-1", now, now, terms)
	pairKey := recordCount(t, s, referrer, uuid.New(), "c2", "ord-2", now, now, terms)
	outcomes := [2]commerce.OrderOutcome{
		{OrderID: "ord-1", ProvisionCompletedAt: now, ProvidedUnits: 1},
		{OrderID: "ord-2", ProvisionCompletedAt: now, ProvidedUnits: 1},
	}
	activateAt := now.Add(commerce.QualityClaimWindow)
	if _, err := s.evaluateCommerceCouponPair(ctx, pairKey, outcomes, activateAt, terms); err != nil {
		t.Fatal(err)
	}
	coupons, err := s.listCommerceCoupons(ctx, referrer, commerce.CurrencyUSD)
	if err != nil || len(coupons) != 1 {
		t.Fatalf("coupons=%d err=%v", len(coupons), err)
	}
	stoppedID := coupons[0].ID
	expiry := coupons[0].ExpiresAt

	// 期限30日前ちょうどで通知、再実行では二重通知しない。
	remindAt := expiry.Add(-30 * 24 * time.Hour)
	result, err := s.runCommerceCouponTick(ctx, remindAt)
	if err != nil || result.RemindersSent != 1 {
		t.Fatalf("30d reminders: %+v %v", result, err)
	}
	result, err = s.runCommerceCouponTick(ctx, remindAt.Add(time.Hour))
	if err != nil || result.RemindersSent != 0 {
		t.Fatalf("reminder rerun double-sent: %+v %v", result, err)
	}

	// 居住国変更で時計停止: 期限を過ぎても失効しない。停止解除後は
	// 停止期間ぶん実効期限が延びる。
	stopAt := expiry.Add(-24 * time.Hour)
	if _, err := s.setCommerceCouponClockStop(ctx, stoppedID, true, stopAt); err != nil {
		t.Fatal(err)
	}
	if _, err := s.setCommerceCouponClockStop(ctx, stoppedID, true, stopAt); err != nil {
		t.Fatalf("clock stop replay: %v", err)
	}
	result, err = s.runCommerceCouponTick(ctx, expiry.Add(time.Second))
	if err != nil || result.CouponsExpired != 0 {
		t.Fatalf("stopped coupon expired: %+v %v", result, err)
	}
	resumeAt := expiry.Add(10 * 24 * time.Hour)
	if _, err := s.setCommerceCouponClockStop(ctx, stoppedID, false, resumeAt); err != nil {
		t.Fatal(err)
	}
	// 実効期限 = 元期限 + 停止11日。境界ちょうどは有効、1秒過ぎで失効。
	effective := expiry.Add(11 * 24 * time.Hour)
	result, err = s.runCommerceCouponTick(ctx, effective)
	if err != nil || result.CouponsExpired != 0 {
		t.Fatalf("effective expiry boundary: %+v %v", result, err)
	}
	result, err = s.runCommerceCouponTick(ctx, effective.Add(time.Second))
	if err != nil || result.CouponsExpired != 1 {
		t.Fatalf("past effective expiry: %+v %v", result, err)
	}
}

func TestCommerceCouponPairDissolution(t *testing.T) {
	s := commerceTestServer(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	referrer := uuid.New()
	terms := usCouponTerms(t)
	recordCount(t, s, referrer, uuid.New(), "c1", "ord-1", now, now, terms)
	pairKey := recordCount(t, s, referrer, uuid.New(), "c2", "ord-2", now, now, terms)

	// 片方が取消し → ペア解消、pending は canceled、残りは繰越しへ戻る。
	outcomes := [2]commerce.OrderOutcome{
		{OrderID: "ord-1", ProvisionCompletedAt: now, ProvidedUnits: 1},
		{OrderID: "ord-2", Canceled: true},
	}
	dissolved, err := s.evaluateCommerceCouponPair(ctx, pairKey, outcomes, now.Add(time.Hour), terms)
	if err != nil || !dissolved {
		t.Fatalf("dissolve dissolved=%v err=%v", dissolved, err)
	}
	coupons, err := s.listCommerceCoupons(ctx, referrer, commerce.CurrencyUSD)
	if err != nil || len(coupons) != 1 {
		t.Fatalf("coupons=%d err=%v", len(coupons), err)
	}
	for _, coupon := range coupons {
		if coupon.Status != commerce.CouponCanceled {
			t.Fatalf("dissolved coupon = %+v", coupon)
		}
	}
	// 次カウントで残りと即ペアし、新しい pending が発行される。
	newPair := recordCount(t, s, referrer, uuid.New(), "c3", "ord-3", now, now.Add(2*time.Hour), terms)
	if newPair == "" || newPair == pairKey {
		t.Fatalf("survivor did not re-pair: %q", newPair)
	}
	coupons, err = s.listCommerceCoupons(ctx, referrer, commerce.CurrencyUSD)
	if err != nil || len(coupons) != 2 {
		t.Fatalf("coupons=%d err=%v, want 1 canceled + 1 pending", len(coupons), err)
	}
}
