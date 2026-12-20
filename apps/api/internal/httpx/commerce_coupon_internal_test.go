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

// USD側も友達1人ごとに20%OFFクーポン1枚が pending で付与される（ペア成立を
// 待たない）。再送では二重発行せず、履行完了＋48時間期限の経過後に有効化し、
// 期限は有効化から6か月。JPY一覧にはUSDクーポンが混ざらない。
func TestCommerceCouponPerFriendGrantAndActivation(t *testing.T) {
	s := commerceTestServer(t)
	ctx := context.Background()
	referrer, buyer1, buyer2, coach := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	if _, err := s.pool.Exec(ctx, `INSERT INTO profiles (id) VALUES ($1), ($2), ($3), ($4)`,
		referrer, buyer1, buyer2, coach); err != nil {
		t.Fatal(err)
	}
	// USD注文に対応する依頼行（返却済み、48時間期限は未来）。
	mkRequest := func(buyer uuid.UUID) uuid.UUID {
		t.Helper()
		id := uuid.New()
		if _, err := s.pool.Exec(ctx, `INSERT INTO review_requests
			(id, requester_id, tier, event, focus, video_public_id, status, due_at, coach_id, returned_at)
			VALUES ($1, $2, 'coach', '100m', ARRAY['start'], $4, 'returned',
				now()+interval '48 hours', $3, now())`, id, buyer, coach, id.String()); err != nil {
			t.Fatal(err)
		}
		return id
	}
	order1 := mkRequest(buyer1)
	created, err := s.q.CreateUSDReferralGrant(ctx, referrer, buyer1, order1.String())
	if err != nil || !created {
		t.Fatalf("first grant created=%v err=%v", created, err)
	}
	// 同じ注文の再送では二重発行しない。
	if created, err := s.q.CreateUSDReferralGrant(ctx, referrer, buyer1, order1.String()); err != nil || created {
		t.Fatalf("grant replay created=%v err=%v", created, err)
	}
	coupons, err := s.listCommerceCoupons(ctx, referrer, commerce.CurrencyUSD)
	if err != nil || len(coupons) != 1 {
		t.Fatalf("coupons=%d err=%v, want 1 pending", len(coupons), err)
	}
	if c := coupons[0]; c.Status != commerce.CouponPending || c.BalanceMinor != 0 ||
		c.Terms.DiscountPercent == nil || *c.Terms.DiscountPercent != 20 {
		t.Fatalf("pending coupon = %+v", c)
	}
	// 2人目で2枚目が付く（1人目の有効化を待たない）。
	order2 := mkRequest(buyer2)
	if created, err := s.q.CreateUSDReferralGrant(ctx, referrer, buyer2, order2.String()); err != nil || !created {
		t.Fatalf("second grant created=%v err=%v", created, err)
	}
	coupons, err = s.listCommerceCoupons(ctx, referrer, commerce.CurrencyUSD)
	if err != nil || len(coupons) != 2 {
		t.Fatalf("coupons=%d err=%v, want 2 pending", len(coupons), err)
	}
	// 48時間期限前は有効化しない。
	if err := s.activateReferralGrants(ctx, referrer); err != nil {
		t.Fatal(err)
	}
	coupons, err = s.listCommerceCoupons(ctx, referrer, commerce.CurrencyUSD)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range coupons {
		if c.Status != commerce.CouponPending {
			t.Fatalf("coupon activated before the 48h deadline: %+v", c)
		}
	}
	// 1人目の期限が過ぎたら、その1枚だけ有効化し、期限は有効化から6か月。
	if _, err := s.pool.Exec(ctx, `UPDATE review_requests SET due_at=now()-interval '1 hour' WHERE id=$1`, order1); err != nil {
		t.Fatal(err)
	}
	if err := s.activateReferralGrants(ctx, referrer); err != nil {
		t.Fatal(err)
	}
	coupons, err = s.listCommerceCoupons(ctx, referrer, commerce.CurrencyUSD)
	if err != nil || len(coupons) != 2 {
		t.Fatalf("coupons=%d err=%v", len(coupons), err)
	}
	byID := map[string]commerce.Coupon{}
	for _, c := range coupons {
		byID[c.ID] = c
	}
	active, ok := byID["referral20:"+order1.String()]
	if !ok || active.Status != commerce.CouponAvailable || active.ExpiresAt.IsZero() {
		t.Fatalf("activated coupon = %+v", active)
	}
	var expiryOK bool
	if err := s.pool.QueryRow(ctx, `SELECT c.expires_at = g.available_at + interval '6 months'
		FROM referral_grants g JOIN commerce_coupons c ON c.coupon_id=g.commerce_coupon_id
		WHERE g.commerce_coupon_id=$1`, active.ID).Scan(&expiryOK); err != nil || !expiryOK {
		t.Fatalf("expiry is not activation + 6 months: ok=%v err=%v", expiryOK, err)
	}
	if pending := byID["referral20:"+order2.String()]; pending.Status != commerce.CouponPending {
		t.Fatalf("second coupon should stay pending: %+v", pending)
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

	// 20%OFFは最低利用額なしで$20未満でも使える。他人・他通貨は使えない。
	for _, in := range []commerceCouponReserveInput{
		{CouponID: couponID, OwnerID: uuid.New(), OrderCurrency: commerce.CurrencyUSD, PriceMinor: 5000, ReservationID: "r-other", OrderID: "buy-other", Now: activateAt},
		{CouponID: couponID, OwnerID: referrer, OrderCurrency: commerce.CurrencyJPY, PriceMinor: 5000, ReservationID: "r-jpy", OrderID: "buy-jpy", Now: activateAt},
	} {
		if _, _, err := s.reserveCommerceCoupon(ctx, in); !errors.Is(err, commerce.ErrCouponUnusable) {
			t.Fatalf("unusable reserve accepted: %+v err=%v", in, err)
		}
	}

	estimateBelowMinimum, err := coupons[0].EstimateUse(referrer.String(), commerce.CurrencyUSD, 1999, false, activateAt)
	if err != nil || estimateBelowMinimum.DiscountMinor != 399 {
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
	if err != nil || held.Status != "reserved" || held.BalanceMinor != 0 || held.ReservedMinor != 1000 {
		t.Fatalf("held coupon = %+v err=%v", held, err)
	}
	reservationID := *held.ReservationID
	orderID := *held.ReservedOrderID

	// 同じ確保の再送は冪等 (二重に引かない)。
	estimate, _, err := s.reserveCommerceCoupon(ctx, commerceCouponReserveInput{
		CouponID: couponID, OwnerID: referrer, OrderCurrency: commerce.CurrencyUSD,
		PriceMinor: 5000, ReservationID: reservationID, OrderID: orderID, Now: activateAt,
	})
	if err != nil || estimate.DiscountMinor != 1000 {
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
	restored, err := s.restoreCommerceCouponOffset(ctx, couponID, 1000, "refund-1", activateAt.Add(4*time.Hour))
	if err != nil || restored.Status != commerce.CouponAvailable || restored.BalanceMinor != 0 {
		t.Fatalf("restore = %+v err=%v", restored, err)
	}
	restored, err = s.restoreCommerceCouponOffset(ctx, couponID, 1000, "refund-1", activateAt.Add(5*time.Hour))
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
