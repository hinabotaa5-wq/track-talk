package httpx

// #2490: ドルの使用済み紹介クーポンを取り消すときの相殺額は、実際に支払われた注文（確保を支払いで
// 消費した注文）の割引額から読む。払わずに確保が切れた別の注文の行が同じ coupon_id を持っていても読まない。

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/commerce"
)

func TestUSDReferralCancelUsedGrantReadsPaidOrder(t *testing.T) {
	f := newUSDReferralFixture(t)
	now := time.Now().UTC()
	friendOrder := f.friendPurchase(t, f.profile(), now.Add(time.Hour))
	cs := f.coupons(t)
	if len(cs) != 1 || cs[0].Status != commerce.CouponAvailable {
		t.Fatalf("available coupon: %+v", cs)
	}
	couponID := cs[0].ID
	insertCheckout := func(orderID string, paid bool, couponCents, priceCents int64) {
		t.Helper()
		if paid {
			f.exec(`INSERT INTO commerce_orders(order_id,user_id,coach_id,product,state,is_test,paid_at)
				VALUES($1,$2,$2,'standard','in_progress',false,now())`, orderID, f.owner)
		} else {
			f.exec(`INSERT INTO commerce_orders(order_id,user_id,coach_id,product,state,is_test)
				VALUES($1,$2,$2,'standard','undeclared',false)`, orderID, f.owner)
		}
		f.exec(`INSERT INTO commerce_us_checkouts(order_id,request_digest,application,video_public_ids,billing_state,billing_zip,declared_state,price_cents,coupon_cents,tax_cents,total_cents,rate_bps,coupon_id,language,reserved_until,stripe_expires_at,closed_at)
			VALUES ($1,repeat('a',32)::bytea,'{}',ARRAY['fixture'],'NY','10001','NY',$3::bigint,$4::bigint,0,$3::bigint-$4::bigint,0,$2,'en',now(),now(),CASE WHEN $5::boolean THEN NULL ELSE now() END)`,
			orderID, couponID, priceCents, couponCents, paid)
	}

	// 1回目：高いコーチ（$150、20% = $30）で確保したが払わずに切れた。行は coupon_id を持ったまま残る。
	staleOrder := uuid.NewString()
	if _, _, err := f.s.reserveCommerceCoupon(f.ctx, commerceCouponReserveInput{
		CouponID: couponID, OwnerID: f.owner, OrderCurrency: commerce.CurrencyUSD,
		PriceMinor: 15000, ReservationID: staleOrder, OrderID: staleOrder, Now: now,
	}); err != nil {
		t.Fatal(err)
	}
	insertCheckout(staleOrder, false, 3000, 15000)
	if _, err := f.s.runCommerceCouponTick(f.ctx, now.Add(31*time.Minute)); err != nil {
		t.Fatal(err)
	}

	// 2回目：別のコーチ（$100、20% = $20）で確保して支払った。
	paidOrder := uuid.NewString()
	later := now.Add(40 * time.Minute)
	if _, _, err := f.s.reserveCommerceCoupon(f.ctx, commerceCouponReserveInput{
		CouponID: couponID, OwnerID: f.owner, OrderCurrency: commerce.CurrencyUSD,
		PriceMinor: 10000, ReservationID: paidOrder, OrderID: paidOrder, Now: later,
	}); err != nil {
		t.Fatal(err)
	}
	insertCheckout(paidOrder, true, 2000, 10000)
	if _, err := f.s.mutateCommerceCoupon(f.ctx, couponID, "commit:"+paidOrder, "committed", 0, paidOrder, later.Add(time.Minute),
		func(c *commerce.Coupon) error { return c.Commit(paidOrder, later.Add(time.Minute)) }); err != nil {
		t.Fatal(err)
	}

	// 友達の購入の返金で、使用済みの特典を取り消す。相殺は支払った注文の $20（未払いの $30 ではない）。
	for i := 0; i < 2; i++ {
		if err := f.s.q.CancelReferralGrantBySource(f.ctx, "order:"+friendOrder, "refund"); err != nil {
			t.Fatal(err)
		}
	}
	grant, offset, coupon, _ := grantAndCouponState(t, f, friendOrder, couponID)
	if grant != "canceled" || coupon != string(commerce.CouponUsed) || offset != 2000 {
		t.Fatalf("after cancel: grant=%s offset=%d coupon=%s, want canceled/2000/used", grant, offset, coupon)
	}
	if n, sum := offsetEvents(t, f); n != 1 || sum != 2000 {
		t.Fatalf("offset events n=%d sum=%d, want 1/2000", n, sum)
	}
}
