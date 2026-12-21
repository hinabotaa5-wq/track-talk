package httpx

// #2154: USD の特典クーポンを使ったまま紹介者が退会したあとの、友達の注文の返金。

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/commerce"
)

func TestUSDReferralWithdrawnReferrerFriendRefund(t *testing.T) {
	f := newUSDReferralFixture(t)
	now := time.Now().UTC()
	friendOrder := f.friendPurchase(t, f.profile(), now.Add(time.Hour))
	cs := f.coupons(t)
	if len(cs) != 1 || cs[0].Status != commerce.CouponAvailable {
		t.Fatalf("available coupon: %+v", cs)
	}
	orderID := uuid.NewString()
	if _, _, err := f.s.reserveCommerceCoupon(f.ctx, commerceCouponReserveInput{
		CouponID: cs[0].ID, OwnerID: f.owner, OrderCurrency: commerce.CurrencyUSD,
		PriceMinor: 10000, ReservationID: orderID, OrderID: orderID, Now: now,
	}); err != nil {
		t.Fatal(err)
	}
	f.exec(`INSERT INTO commerce_orders(order_id,user_id,coach_id,product,state,is_test,paid_at)
		VALUES($1,$2,$2,'standard','in_progress',false,now())`, orderID, f.owner)
	f.exec(`INSERT INTO commerce_us_checkouts(order_id,request_digest,application,video_public_ids,billing_state,billing_zip,declared_state,price_cents,coupon_cents,tax_cents,total_cents,rate_bps,coupon_id,language,reserved_until,stripe_expires_at)
		VALUES ($1,repeat('a',32)::bytea,'{}',ARRAY['fixture'],'NY','10001','NY',10000,2000,0,8000,0,$2,'en',now(),now())`, orderID, cs[0].ID)
	if _, err := f.s.commitCommerceCoupon(f.ctx, cs[0].ID, orderID, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	// 紹介者の退会（プロフィール削除で referrer_id が NULL になる）。
	f.exec(`DELETE FROM profiles WHERE id=$1`, f.owner)

	if err := f.s.q.CancelReferralGrantBySource(f.ctx, "order:"+friendOrder, "refund"); err != nil {
		t.Fatalf("refund reflection failed for withdrawn referrer: %v", err)
	}
	var status string
	var offset int64
	var referrerNull bool
	if err := f.s.pool.QueryRow(f.ctx, `SELECT status, offset_amount_minor, referrer_id IS NULL FROM referral_grants WHERE order_id=$1`,
		friendOrder).Scan(&status, &offset, &referrerNull); err != nil {
		t.Fatal(err)
	}
	if status != "canceled" || offset != 0 || !referrerNull {
		t.Fatalf("grant status=%s offset=%d referrerNull=%v", status, offset, referrerNull)
	}
}
