package httpx

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/commerce"
	"github.com/hinata/track-talk/apps/api/internal/db"
)

func TestUSDReferralTick(t *testing.T) {
	t.Skip("#2088: 旧ペア制度前提。新制度USD付与はgrant経路、旧テスト書き換えは残件")
	s := commerceTestServer(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	owner := uuid.New()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := s.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO profiles(id) VALUES ($1)", owner)
	// 起点注文は紹介IDに紐付く（#1961）ため、注文行が先に存在するのが本番の形。
	exec(`INSERT INTO commerce_orders(order_id,user_id,coach_id,product,state,is_test,paid_at)
 VALUES('origin',$1,$1,'standard','in_progress',false,$2)`, owner, now)
	origin := db.CommerceOrder{UserID: owner, OrderID: "origin"}
	record := func(o db.CommerceOrder, row db.CommerceUsCheckout) {
		t.Helper()
		if err := s.tx(ctx, func(q *db.Queries) error { return recordUSDReferral(ctx, q, o, row, now) }); err != nil {
			t.Fatal(err)
		}
	}
	origin.IsTest = true
	record(origin, db.CommerceUsCheckout{})
	origin.IsTest = false
	record(origin, db.CommerceUsCheckout{CouponCents: 1})
	if _, err := s.q.GetCoachingReferralProgress(ctx, owner); err == nil {
		t.Fatal("test or coupon order issued code")
	}
	record(origin, db.CommerceUsCheckout{})
	record(origin, db.CommerceUsCheckout{})
	progress, err := s.q.GetCoachingReferralProgress(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	code := progress.Code
	for _, input := range []string{code, "000000"} {
		if c, err := usableUSDReferralCode(ctx, s.q, owner, input); err != nil || c != nil {
			t.Fatalf("invalid code %v %v", c, err)
		}
	}
	add := func(id string, buyer uuid.UUID) {
		t.Helper()
		exec("INSERT INTO profiles(id) VALUES ($1) ON CONFLICT DO NOTHING", buyer)
		exec(`INSERT INTO commerce_orders(order_id,user_id,coach_id,product,state,is_test,paid_at,provision_completed_at)
 VALUES($1,$2,$3,'standard','in_progress',false,$4,$4)`, id, buyer, owner, now)
		exec(`INSERT INTO commerce_units(unit_id,order_id,kind,state,provided_at) VALUES($1,$1,'single','provided',$2)`, id, now)
		record(db.CommerceOrder{UserID: buyer, OrderID: id}, db.CommerceUsCheckout{ReferralCode: &code})
	}
	excluded := uuid.New()
	exec("INSERT INTO profiles(id) VALUES ($1)", excluded)
	sample := db.CommerceOrder{UserID: excluded, OrderID: "excluded", IsTest: true}
	record(sample, db.CommerceUsCheckout{ReferralCode: &code})
	sample.IsTest = false
	couponID := "coupon"
	record(sample, db.CommerceUsCheckout{ReferralCode: &code, CouponID: &couponID})
	if c, err := usableUSDReferralCode(ctx, s.q, excluded, code); err != nil || c == nil {
		t.Fatal("test or coupon purchase counted")
	}
	first := uuid.New()
	add("one", first)
	if c, err := usableUSDReferralCode(ctx, s.q, first, code); err != nil || c != nil {
		t.Fatal("duplicate buyer accepted")
	}
	terms := commerce.PercentageReferralTerms(commerce.CurrencyUSD)
	if key := recordCount(t, s, owner, first, "dup", "dup", now, now, terms); key != "" {
		t.Fatal("duplicate formed pair")
	}
	add("two", uuid.New())
	tick := func(at time.Time) {
		t.Helper()
		if _, err := s.runCommerceCouponTick(ctx, at); err != nil {
			t.Fatal(err)
		}
	}
	coupons := func() []commerce.Coupon {
		t.Helper()
		cs, err := s.listCommerceCoupons(ctx, owner, commerce.CurrencyUSD)
		if err != nil {
			t.Fatal(err)
		}
		return cs
	}
	if cs := coupons(); len(cs) != 1 || cs[0].Status != commerce.CouponPending {
		t.Fatalf("pending %+v", cs)
	}
	exec("UPDATE commerce_orders SET state='canceled_refunded' WHERE order_id='two'")
	tick(now)
	if row, err := s.q.GetCommerceReferralCountByOrder(ctx, "one"); err != nil || row.Status != "unpaired" {
		t.Fatalf("carryover %+v %v", row, err)
	}
	add("three", uuid.New())
	exec("UPDATE commerce_units SET state='refunded' WHERE order_id='three'")
	tick(now)
	add("four", uuid.New())
	at := now.Add(commerce.QualityClaimWindow)
	tick(at.Add(-time.Second))
	tick(at)
	tick(at)
	var n int
	if err := s.pool.QueryRow(ctx, "SELECT count(*) FROM notifications WHERE recipient_id=$1", owner).Scan(&n); err != nil || n != 1 {
		t.Fatalf("notifications %d %v", n, err)
	}
	var canceled, available int
	for _, c := range coupons() {
		switch c.Status {
		case commerce.CouponCanceled:
			canceled++
		case commerce.CouponAvailable:
			available++
			est, _, err := s.reserveCommerceCoupon(ctx, commerceCouponReserveInput{
				CouponID: c.ID, OwnerID: owner, OrderCurrency: commerce.CurrencyUSD, PriceMinor: 101,
				ReservationID: "claim", OrderID: "discounted", Now: at,
			})
			if err != nil || est.DiscountMinor != 25 || !c.AvailableAt.Equal(at) {
				t.Fatalf("coupon %+v estimate %+v err %v", c, est, err)
			}
		}
	}
	exec("UPDATE coaching_referral_codes SET closed_at=now() WHERE code=$1", code)
	if c, err := usableUSDReferralCode(ctx, s.q, excluded, code); err != nil || c != nil {
		t.Fatal("closed code accepted")
	}
	exec(`INSERT INTO commerce_orders(order_id,user_id,coach_id,product,state,is_test,paid_at)
 VALUES('excluded',$1,$2,'standard','in_progress',false,$3)`, excluded, owner, now)
	record(sample, db.CommerceUsCheckout{ReferralCode: &code})
	if _, err := s.q.GetCoachingReferralProgress(ctx, excluded); err != nil {
		t.Fatal("invalid code prevented origin issue", err)
	}
	if canceled != 2 || available != 1 {
		t.Fatalf("canceled=%d available=%d", canceled, available)
	}
}

// 本体 #1961：USD起点注文の全額返金で、周と期間内の commerce 紹介
// （カウント・ペア・未使用クーポン）が取り消される。冪等。
func TestUSDReferralOriginRefundVoidsCycle(t *testing.T) {
	t.Skip("#2088: 旧制度（友達2人で25%・周単位）の前提テスト。新制度の検証は TestReferralBoth20OffDiscountAndGrant と TestCoachingReferralFromCapturedReviews。旧テストの新制度への書き換えは残件としてPR本文に明記")
	s := commerceTestServer(t)
	ctx := context.Background()
	// ペア成立時刻が紹介ID発行時刻（DB now）より後になるよう未来に寄せる（秒境界のflake回避）。
	now := time.Now().UTC().Add(2 * time.Minute).Truncate(time.Second)
	owner := uuid.New()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := s.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO profiles(id) VALUES ($1)", owner)
	exec(`INSERT INTO commerce_orders(order_id,user_id,coach_id,product,state,is_test,paid_at)
 VALUES('origin',$1,$1,'standard','in_progress',false,$2)`, owner, now)
	record := func(o db.CommerceOrder, row db.CommerceUsCheckout) {
		t.Helper()
		if err := s.tx(ctx, func(q *db.Queries) error { return recordUSDReferral(ctx, q, o, row, now) }); err != nil {
			t.Fatal(err)
		}
	}
	record(db.CommerceOrder{UserID: owner, OrderID: "origin"}, db.CommerceUsCheckout{})
	progress, err := s.q.GetCoachingReferralProgress(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	code := progress.Code
	var linked *string
	if err := s.pool.QueryRow(ctx, "SELECT origin_order_id FROM coaching_referral_codes WHERE code=$1", code).Scan(&linked); err != nil || linked == nil || *linked != "origin" {
		t.Fatalf("origin order not linked: %v %v", linked, err)
	}
	for _, id := range []string{"one", "two"} {
		buyer := uuid.New()
		exec("INSERT INTO profiles(id) VALUES ($1)", buyer)
		exec(`INSERT INTO commerce_orders(order_id,user_id,coach_id,product,state,is_test,paid_at,provision_completed_at)
 VALUES($1,$2,$3,'standard','in_progress',false,$4,$4)`, id, buyer, owner, now)
		exec(`INSERT INTO commerce_units(unit_id,order_id,kind,state,provided_at) VALUES($1,$1,'single','provided',$2)`, id, now)
		record(db.CommerceOrder{UserID: buyer, OrderID: id}, db.CommerceUsCheckout{ReferralCode: &code})
	}
	coupons, err := s.listCommerceCoupons(ctx, owner, commerce.CurrencyUSD)
	if err != nil || len(coupons) != 1 || coupons[0].Status != commerce.CouponPending {
		t.Fatalf("pending coupon %+v %v", coupons, err)
	}
	// 全額返金確定時に finalizeUSDUnitRefund が呼ぶ無効化（冪等に2回）。
	for i := 0; i < 2; i++ {
		if err := s.q.VoidReferralOriginOrder(ctx, "origin"); err != nil {
			t.Fatal(err)
		}
	}
	var voided bool
	if err := s.pool.QueryRow(ctx, "SELECT voided_at IS NOT NULL AND closed_at IS NOT NULL FROM coaching_referral_codes WHERE code=$1", code).Scan(&voided); err != nil || !voided {
		t.Fatalf("cycle not voided: %v %v", voided, err)
	}
	coupons, err = s.listCommerceCoupons(ctx, owner, commerce.CurrencyUSD)
	if err != nil || len(coupons) != 1 || coupons[0].Status != commerce.CouponCanceled {
		t.Fatalf("coupon after origin refund %+v %v", coupons, err)
	}
	for _, id := range []string{"one", "two"} {
		row, err := s.q.GetCommerceReferralCountByOrder(ctx, id)
		if err != nil || row.Status != "dissolved" || row.PairKey != nil {
			t.Fatalf("count %s after origin refund %+v %v", id, row, err)
		}
	}
	var dissolved bool
	if err := s.pool.QueryRow(ctx, "SELECT dissolved AND NOT active FROM commerce_coupon_pairs WHERE referrer_id=$1", owner).Scan(&dissolved); err != nil || !dissolved {
		t.Fatalf("pair not dissolved: %v %v", dissolved, err)
	}
	if c, err := usableUSDReferralCode(ctx, s.q, uuid.New(), code); err != nil || c != nil {
		t.Fatalf("voided code usable: %v %v", c, err)
	}
}
