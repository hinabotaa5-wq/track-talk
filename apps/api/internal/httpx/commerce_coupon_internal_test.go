package httpx

import (
	"context"
	"errors"
	"strings"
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
// 待たない）。再送では二重発行せず、履行完了（返却）時点で有効化し（#2142、
// 回答期限48時間の経過は待たない）、
// 期限は有効化から6か月。JPY一覧にはUSDクーポンが混ざらない。
func TestCommerceCouponPerFriendGrantAndActivation(t *testing.T) {
	s := commerceTestServer(t)
	ctx := context.Background()
	referrer, buyer1, buyer2, coach := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	if _, err := s.pool.Exec(ctx, `INSERT INTO profiles (id) VALUES ($1), ($2), ($3), ($4)`,
		referrer, buyer1, buyer2, coach); err != nil {
		t.Fatal(err)
	}
	// USD注文に対応する依頼行（返却済み、48時間期限は未来でも有効化する）。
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
	// #2142: 返却済みなら48時間期限前でも有効化する。期限は有効化から6か月。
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
	if second := byID["referral20:"+order2.String()]; second.Status != commerce.CouponAvailable {
		t.Fatalf("second coupon should also be available after return: %+v", second)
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

// #2350: 退会済み所有者（profiles 行なし）のクーポンが期限前通知の窓に入っても、
// notifications の FK 違反で tick を止めず、通知は入れずに通知済み印だけ消費する。
// 同じ tick の通常所有者への通知は従来どおり送られる。
func TestCommerceCouponReminderSkipsWithdrawnOwner(t *testing.T) {
	s := commerceTestServer(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	withdrawn, active := uuid.New(), uuid.New()
	if _, err := s.pool.Exec(ctx, `INSERT INTO profiles (id) VALUES ($1), ($2)`, withdrawn, active); err != nil {
		t.Fatal(err)
	}
	terms := usCouponTerms(t)
	issue := func(owner uuid.UUID, prefix string, activateAt time.Time) commerce.Coupon {
		t.Helper()
		recordCount(t, s, owner, uuid.New(), prefix+"-c1", prefix+"-ord-1", now, now, terms)
		pairKey := recordCount(t, s, owner, uuid.New(), prefix+"-c2", prefix+"-ord-2", now, now, terms)
		outcomes := [2]commerce.OrderOutcome{
			{OrderID: prefix + "-ord-1", ProvisionCompletedAt: now, ProvidedUnits: 1},
			{OrderID: prefix + "-ord-2", ProvisionCompletedAt: now, ProvidedUnits: 1},
		}
		if _, err := s.evaluateCommerceCouponPair(ctx, pairKey, outcomes, activateAt, terms); err != nil {
			t.Fatal(err)
		}
		coupons, err := s.listCommerceCoupons(ctx, owner, commerce.CurrencyUSD)
		if err != nil || len(coupons) != 1 || coupons[0].Status != commerce.CouponAvailable {
			t.Fatalf("issue %s: coupons=%+v err=%v", prefix, coupons, err)
		}
		return coupons[0]
	}
	activateAt := now.Add(commerce.QualityClaimWindow)
	// 退会済み側の期限を早くし、同じ tick で先に処理される順にする。
	gone := issue(withdrawn, "w", activateAt)
	kept := issue(active, "a", activateAt.Add(48*time.Hour)) // 期限は日末に丸まるので日単位でずらす
	if !gone.ExpiresAt.Before(kept.ExpiresAt) {
		t.Fatalf("withdrawn expiry %v not before active %v", gone.ExpiresAt, kept.ExpiresAt)
	}

	// 退会: profiles 行を消す。owner_id に FK がないのでクーポン行は残る。
	if _, err := s.pool.Exec(ctx, `DELETE FROM profiles WHERE id = $1`, withdrawn); err != nil {
		t.Fatal(err)
	}
	if left, err := s.listCommerceCoupons(ctx, withdrawn, commerce.CurrencyUSD); err != nil || len(left) != 1 {
		t.Fatalf("withdrawn coupon row not kept: %d err=%v", len(left), err)
	}

	notifCount := func(owner uuid.UUID) int {
		t.Helper()
		var n int
		// 期限前通知だけを数える（発行・有効化まわりの通知は対象外）。
		if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM notifications
			WHERE recipient_id = $1 AND title LIKE '紹介特典クーポンの有効期限まで%'`, owner).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	couponState := func(id string) (status string, r30, r7 *time.Time) {
		t.Helper()
		if err := s.pool.QueryRow(ctx, `SELECT status, reminded_30d_at, reminded_7d_at FROM commerce_coupons WHERE coupon_id = $1`, id).
			Scan(&status, &r30, &r7); err != nil {
			t.Fatal(err)
		}
		return status, r30, r7
	}

	// 30日前窓: 両方が窓に入る時刻。
	remind30 := kept.ExpiresAt.Add(-30 * 24 * time.Hour)
	result, err := s.runCommerceCouponTick(ctx, remind30)
	if err != nil || result.RemindersSent != 1 {
		t.Fatalf("30d tick: %+v err=%v, want 1 reminder and no error", result, err)
	}
	if got := notifCount(active); got != 1 {
		t.Fatalf("active owner notifications after 30d = %d, want 1", got)
	}
	if got := notifCount(withdrawn); got != 0 {
		t.Fatalf("withdrawn owner notifications = %d, want 0", got)
	}
	status, r30, _ := couponState(gone.ID)
	if status != "available" || r30 == nil {
		t.Fatalf("withdrawn coupon after 30d: status=%s reminded_30d_at=%v", status, r30)
	}
	// 再実行: エラーなし・二重通知なし。
	result, err = s.runCommerceCouponTick(ctx, remind30.Add(time.Hour))
	if err != nil || result.RemindersSent != 0 {
		t.Fatalf("30d rerun: %+v err=%v", result, err)
	}
	if notifCount(active) != 1 || notifCount(withdrawn) != 0 {
		t.Fatalf("30d rerun double-sent: active=%d withdrawn=%d", notifCount(active), notifCount(withdrawn))
	}

	// 7日前窓でも同じ。
	remind7 := kept.ExpiresAt.Add(-7 * 24 * time.Hour)
	result, err = s.runCommerceCouponTick(ctx, remind7)
	if err != nil || result.RemindersSent != 1 {
		t.Fatalf("7d tick: %+v err=%v, want 1 reminder and no error", result, err)
	}
	if notifCount(active) != 2 || notifCount(withdrawn) != 0 {
		t.Fatalf("7d notifications: active=%d withdrawn=%d, want 2/0", notifCount(active), notifCount(withdrawn))
	}
	status, _, r7 := couponState(gone.ID)
	if status != "available" || r7 == nil {
		t.Fatalf("withdrawn coupon after 7d: status=%s reminded_7d_at=%v", status, r7)
	}
	result, err = s.runCommerceCouponTick(ctx, remind7.Add(time.Hour))
	if err != nil || result.RemindersSent != 0 {
		t.Fatalf("7d rerun: %+v err=%v", result, err)
	}

	// クーポン行は削除・取消しされず、期限が来れば通常の tick 失効に乗る。
	result, err = s.runCommerceCouponTick(ctx, gone.ExpiresAt.Add(time.Second))
	if err != nil || result.CouponsExpired != 1 {
		t.Fatalf("withdrawn coupon expiry: %+v err=%v", result, err)
	}
	if status, _, _ := couponState(gone.ID); status != "expired" {
		t.Fatalf("withdrawn coupon status after expiry = %s, want expired", status)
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

// #2494: 旧ペアの評価1件と失効候補1件がエラーになっても、その回の他の
// 確保解放・失効は進む。失敗した件は状態を進めずに残り、原因が解消した
// 次回の tick で再試行されて処理される。エラーは集約して返るので、
// stage 側のエラーログ（runJobStages）で従来どおり気づける。
func TestCommerceCouponTickIsolatesItemErrors(t *testing.T) {
	s := commerceTestServer(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	owner, referrer := uuid.New(), uuid.New()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := s.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}

	// 失敗する旧ペア: 片方の注文が取消し済みで解消判定になるが、取消し
	// イベントの冪等キーが金額不一致の既存イベントと衝突して保存が失敗する。
	exec(`INSERT INTO commerce_coupon_pairs
		(pair_key, referrer_id, seq, currency, face_minor, min_price_minor, discount_percent, expiry_months, formed_at)
		VALUES ('a-bad-pair', $1, 1, 'USD', 0, 0, 25, 6, $2)`, referrer, now.Add(-time.Hour))
	exec(`INSERT INTO commerce_coupons
		(coupon_id, owner_id, pair_key, currency, face_minor, min_price_minor, discount_percent, expiry_months, balance_minor, status, issued_at)
		VALUES ('a-bad-pair-coupon', $1, 'a-bad-pair', 'USD', 0, 0, 25, 6, 0, 'pending', $2)`,
		referrer, now.Add(-time.Hour))
	exec(`INSERT INTO commerce_orders (order_id, user_id, coach_id, product, state, is_test)
		VALUES ('bad-ord-1', $1, $1, 'standard', 'canceled_refunded', false),
		       ('bad-ord-2', $1, $1, 'standard', 'in_progress', false)`, referrer)
	exec(`INSERT INTO commerce_referral_counts
		(count_id, order_id, referrer_id, referee_id, purchased_at, status, pair_key)
		VALUES ('bad-c1', 'bad-ord-1', $1, $2, $4, 'paired', 'a-bad-pair'),
		       ('bad-c2', 'bad-ord-2', $1, $3, $4, 'paired', 'a-bad-pair')`,
		referrer, uuid.New(), uuid.New(), now.Add(-time.Hour))
	exec(`INSERT INTO commerce_coupon_events
		(event_id, idempotency_key, coupon_id, kind, amount_minor, occurred_at)
		VALUES ('canceled:a-bad-pair-coupon', 'canceled:a-bad-pair-coupon',
			'a-bad-pair-coupon', 'canceled', 999, $1)`, now.Add(-time.Hour))

	// 失敗する失効候補（候補順で先頭）: 失効イベントの冪等キーが衝突する。
	exec(`INSERT INTO commerce_coupons
		(coupon_id, owner_id, currency, face_minor, min_price_minor, expiry_months, balance_minor, status, issued_at, available_at, expires_at)
		VALUES ('a-bad-expire', $1, 'USD', 650, 2000, 6, 650, 'available', $2, $2, $3)`,
		owner, now.Add(-24*time.Hour), now.Add(-time.Hour))
	exec(`INSERT INTO commerce_coupon_events
		(event_id, idempotency_key, coupon_id, kind, amount_minor, occurred_at)
		VALUES ('tick-expire:a-bad-expire', 'tick-expire:a-bad-expire',
			'a-bad-expire', 'expired', 999, $1)`, now.Add(-time.Hour))

	// 正常な確保解放と失効（失敗候補より後の順）。
	exec(`INSERT INTO commerce_coupons
		(coupon_id, owner_id, currency, face_minor, min_price_minor, expiry_months, balance_minor, status, issued_at, available_at, expires_at, reservation_id, reserved_order_id, reserved_minor, reservation_ends_at)
		VALUES ('b-good-release', $1, 'USD', 650, 2000, 6, 0, 'reserved', $2, $2, $3, 'r-good', 'no-such-order', 650, $4)`,
		owner, now.Add(-24*time.Hour), now.Add(6*30*24*time.Hour), now.Add(-time.Minute))
	exec(`INSERT INTO commerce_coupons
		(coupon_id, owner_id, currency, face_minor, min_price_minor, expiry_months, balance_minor, status, issued_at, available_at, expires_at)
		VALUES ('c-good-expire', $1, 'USD', 650, 2000, 6, 650, 'available', $2, $2, $3)`,
		owner, now.Add(-24*time.Hour), now.Add(-time.Hour))

	status := func(id string) string {
		t.Helper()
		var st string
		if err := s.pool.QueryRow(ctx, `SELECT status FROM commerce_coupons WHERE coupon_id = $1`, id).Scan(&st); err != nil {
			t.Fatal(err)
		}
		return st
	}

	// 1回目: 2件失敗しても解放1・失効1が進み、エラーは両件分集約して返る。
	result, err := s.runCommerceCouponTick(ctx, now)
	if err == nil || !strings.Contains(err.Error(), "a-bad-pair") || !strings.Contains(err.Error(), "a-bad-expire") {
		t.Fatalf("tick err = %v, want both failed items named", err)
	}
	if result.ReservationsReleased != 1 || result.CouponsExpired != 1 {
		t.Fatalf("tick result = %+v, want 1 released + 1 expired despite failures", result)
	}
	if got := status("b-good-release"); got != "available" {
		t.Fatalf("good release status = %s, want available", got)
	}
	if got := status("c-good-expire"); got != "expired" {
		t.Fatalf("good expire status = %s, want expired", got)
	}
	// 失敗した件は状態を進めていない（次回再試行できる）。
	if got := status("a-bad-expire"); got != "available" {
		t.Fatalf("failed expire status = %s, want available (not advanced)", got)
	}
	if got := status("a-bad-pair-coupon"); got != "pending" {
		t.Fatalf("failed pair coupon status = %s, want pending (not advanced)", got)
	}
	var dissolved bool
	if err := s.pool.QueryRow(ctx, `SELECT dissolved FROM commerce_coupon_pairs WHERE pair_key = 'a-bad-pair'`).Scan(&dissolved); err != nil || dissolved {
		t.Fatalf("failed pair dissolved=%v err=%v, want not dissolved", dissolved, err)
	}

	// 原因（衝突イベント）を解消して次回 tick: 失敗分が再試行されて処理される。
	exec(`DELETE FROM commerce_coupon_events WHERE idempotency_key IN ('canceled:a-bad-pair-coupon', 'tick-expire:a-bad-expire')`)
	result, err = s.runCommerceCouponTick(ctx, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("retry tick err = %v, want nil", err)
	}
	if result.ReservationsReleased != 0 || result.CouponsExpired != 1 {
		t.Fatalf("retry tick result = %+v, want 0 released + 1 expired", result)
	}
	if got := status("a-bad-expire"); got != "expired" {
		t.Fatalf("retried expire status = %s, want expired", got)
	}
	if got := status("a-bad-pair-coupon"); got != "canceled" {
		t.Fatalf("retried pair coupon status = %s, want canceled", got)
	}
	if err := s.pool.QueryRow(ctx, `SELECT dissolved FROM commerce_coupon_pairs WHERE pair_key = 'a-bad-pair'`).Scan(&dissolved); err != nil || !dissolved {
		t.Fatalf("retried pair dissolved=%v err=%v, want dissolved", dissolved, err)
	}

	// 全件処理済みの再実行は従来どおり無操作・エラーなし。
	result, err = s.runCommerceCouponTick(ctx, now.Add(time.Hour))
	if err != nil || result != (commerceCouponTickResult{}) {
		t.Fatalf("settled tick = %+v err=%v, want zero result and no error", result, err)
	}
}
