package httpx

// #2148: USD の特典クーポンが確保中に取消し待ちになったまま、確保の期限切れ・確定で
// 確保から抜けたときに、取消しが確定することを固定する。

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/commerce"
)

// reservedReferralCouponPendingCancel は、友達の購入で有効化した特典クーポンを確保し、
// 友達の購入の返金で取消し待ちにする。クーポンIDと友達の注文IDを返す。
func reservedReferralCouponPendingCancel(t *testing.T, f *usdReferralFixture, reservation, orderID string, now time.Time) (string, string) {
	t.Helper()
	friendOrder := f.friendPurchase(t, f.profile(), now.Add(time.Hour))
	cs := f.coupons(t)
	if len(cs) != 1 || cs[0].Status != commerce.CouponAvailable {
		t.Fatalf("available coupon: %+v", cs)
	}
	if _, _, err := f.s.reserveCommerceCoupon(f.ctx, commerceCouponReserveInput{
		CouponID: cs[0].ID, OwnerID: f.owner, OrderCurrency: commerce.CurrencyUSD,
		PriceMinor: 10000, ReservationID: reservation, OrderID: orderID, Now: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.s.q.CancelReferralGrantBySource(f.ctx, "order:"+friendOrder, "refund"); err != nil {
		t.Fatal(err)
	}
	var pending bool
	if err := f.s.pool.QueryRow(f.ctx, `SELECT cancel_pending_at IS NOT NULL AND canceled_at IS NULL
		FROM referral_grants WHERE order_id=$1`, friendOrder).Scan(&pending); err != nil || !pending {
		t.Fatalf("grant not cancel-pending: %v %v", pending, err)
	}
	return cs[0].ID, friendOrder
}

func grantAndCouponState(t *testing.T, f *usdReferralFixture, friendOrder, couponID string) (grant string, offset int64, coupon string, balance int64) {
	t.Helper()
	if err := f.s.pool.QueryRow(f.ctx, `SELECT g.status, g.offset_amount_minor, c.status, c.balance_minor
		FROM referral_grants g JOIN commerce_coupons c ON c.coupon_id=g.commerce_coupon_id
		WHERE g.order_id=$1 AND c.coupon_id=$2`, friendOrder, couponID).Scan(&grant, &offset, &coupon, &balance); err != nil {
		t.Fatal(err)
	}
	return
}

func offsetEvents(t *testing.T, f *usdReferralFixture) (n int, sum int64) {
	t.Helper()
	if err := f.s.pool.QueryRow(f.ctx, `SELECT count(*), COALESCE(sum(delta_minor),0) FROM referral_offset_events
		WHERE owner_id=$1 AND currency='USD'`, f.owner).Scan(&n, &sum); err != nil {
		t.Fatal(err)
	}
	return
}

// 確保中に取消し待ち → 確保の期限切れ（tick）で、available に戻らず取消しが確定する。
func TestUSDReferralCancelPendingCouponReleasedByTick(t *testing.T) {
	f := newUSDReferralFixture(t)
	now := time.Now().UTC()
	couponID, friendOrder := reservedReferralCouponPendingCancel(t, f, "hold-"+uuid.NewString(), uuid.NewString(), now)

	later := now.Add(31 * time.Minute)
	for i := 0; i < 2; i++ { // 2回流しても同じ
		if _, err := f.s.runCommerceCouponTick(f.ctx, later); err != nil {
			t.Fatal(err)
		}
	}
	grant, offset, coupon, balance := grantAndCouponState(t, f, friendOrder, couponID)
	if grant != "canceled" || coupon != "canceled" || balance != 0 || offset != 0 {
		t.Fatalf("after tick release: grant=%s offset=%d coupon=%s balance=%d", grant, offset, coupon, balance)
	}
	if n, _ := offsetEvents(t, f); n != 0 {
		t.Fatalf("offset events %d, want 0", n)
	}
	var canceledEvents int
	if err := f.s.pool.QueryRow(f.ctx, `SELECT count(*) FROM commerce_coupon_events WHERE coupon_id=$1 AND kind='canceled'`,
		couponID).Scan(&canceledEvents); err != nil || canceledEvents != 1 {
		t.Fatalf("canceled events %d err=%v", canceledEvents, err)
	}
}

// 確保中に取消し待ち → 支払い確定（commit）で、相殺して grant が取り消される。2回目は無操作。
func TestUSDReferralCancelPendingCouponCommitted(t *testing.T) {
	f := newUSDReferralFixture(t)
	now := time.Now().UTC()
	orderID := uuid.NewString()
	couponID, friendOrder := reservedReferralCouponPendingCancel(t, f, orderID, orderID, now)
	f.exec(`INSERT INTO commerce_orders(order_id,user_id,coach_id,product,state,is_test,paid_at)
		VALUES($1,$2,$2,'standard','in_progress',false,now())`, orderID, f.owner)
	f.exec(`INSERT INTO commerce_us_checkouts(order_id,request_digest,application,video_public_ids,billing_state,billing_zip,declared_state,price_cents,coupon_cents,tax_cents,total_cents,rate_bps,coupon_id,language,reserved_until,stripe_expires_at)
		VALUES ($1,repeat('a',32)::bytea,'{}',ARRAY['fixture'],'NY','10001','NY',10000,2000,0,8000,0,$2,'en',now(),now())`, orderID, couponID)

	for i := 0; i < 2; i++ {
		if _, err := f.s.commitCommerceCoupon(f.ctx, couponID, orderID, now.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	grant, offset, coupon, _ := grantAndCouponState(t, f, friendOrder, couponID)
	if grant != "canceled" || coupon != string(commerce.CouponUsed) || offset != 2000 {
		t.Fatalf("after commit: grant=%s offset=%d coupon=%s", grant, offset, coupon)
	}
	if n, sum := offsetEvents(t, f); n != 1 || sum != 2000 {
		t.Fatalf("offset events n=%d sum=%d, want 1/2000", n, sum)
	}
	bal, err := f.s.q.ReferralOffsetBalance(f.ctx, f.owner, "USD")
	if err != nil || bal != 2000 {
		t.Fatalf("offset balance %d err=%v", bal, err)
	}
}

// 取消し待ちでない特典は、確保の期限切れで従来どおり available に戻る。
func TestUSDReferralCouponReleaseWithoutCancelPendingUnchanged(t *testing.T) {
	f := newUSDReferralFixture(t)
	now := time.Now().UTC()
	friendOrder := f.friendPurchase(t, f.profile(), now.Add(time.Hour))
	cs := f.coupons(t)
	if _, _, err := f.s.reserveCommerceCoupon(f.ctx, commerceCouponReserveInput{
		CouponID: cs[0].ID, OwnerID: f.owner, OrderCurrency: commerce.CurrencyUSD,
		PriceMinor: 10000, ReservationID: "hold-" + uuid.NewString(), OrderID: uuid.NewString(), Now: now,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.runCommerceCouponTick(f.ctx, now.Add(31*time.Minute)); err != nil {
		t.Fatal(err)
	}
	grant, _, coupon, _ := grantAndCouponState(t, f, friendOrder, cs[0].ID)
	if grant != "available" || coupon != "available" {
		t.Fatalf("plain release: grant=%s coupon=%s", grant, coupon)
	}
}
