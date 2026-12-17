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
	record(sample, db.CommerceUsCheckout{ReferralCode: &code})
	if _, err := s.q.GetCoachingReferralProgress(ctx, excluded); err != nil {
		t.Fatal("invalid code prevented origin issue", err)
	}
	if canceled != 2 || available != 1 {
		t.Fatalf("canceled=%d available=%d", canceled, available)
	}
}
