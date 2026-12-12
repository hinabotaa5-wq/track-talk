package httpx

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
)

// 本体 #1031 C2・C7（#1623 で ¥1,000×2枚・¥3,000 以上）：支払額は価格 − 額面（0円未満にしない）。0円なら支払い画面を飛ばす。
func TestCouponCashPriceAndPaymentSkip(t *testing.T) {
	cases := []struct {
		price, discount, cash int32
		pay                   bool
	}{
		{3000, couponDiscount(3000, referralCouponYen), 2000, true},
		{8000, couponDiscount(8000, referralCouponYen), 7000, true},
		// 0円の経路は残す（現行の額面・下限では起きないが、額面が価格以上のクーポンで動く）。
		{1000, couponDiscount(1000, referralCouponYen), 0, false},
		{1000, 0, 1000, true},
	}
	for _, c := range cases {
		if c.discount > c.price {
			t.Fatalf("discount %d exceeds price %d", c.discount, c.price)
		}
		got := couponCashPrice(c.price, c.discount)
		if got != c.cash {
			t.Errorf("couponCashPrice(%d, %d) = %d, want %d", c.price, c.discount, got, c.cash)
		}
		if reviewNeedsPayment(true, got) != c.pay {
			t.Errorf("reviewNeedsPayment(true, %d) = %v, want %v", got, !c.pay, c.pay)
		}
	}
	if reviewNeedsPayment(false, 500) {
		t.Error("payment required without Stripe")
	}
}

// 本体 #1623：新規付与は ¥1,000×2枚、使えるのは申込金額 ¥3,000 以上だけ。¥1,000 < ¥3,000 なので、クーポンだけで0円にはならない。
func TestReferralCouponFaceAndMinimum(t *testing.T) {
	if referralCouponYen != 1000 || couponMinPriceYen != 3000 {
		t.Fatalf("face %d min %d", referralCouponYen, couponMinPriceYen)
	}
	if couponUsableFor(2999) || !couponUsableFor(3000) || !couponUsableFor(8000) {
		t.Fatal("couponUsableFor boundary")
	}
	if couponCashPrice(couponMinPriceYen, couponDiscount(couponMinPriceYen, referralCouponYen)) <= 0 {
		t.Fatal("coupon alone covers the minimum price")
	}
}

// 本体 #1453 二重の防御：申込口の検査を抜けた依頼でも、下限に満たなければクーポンを確保しない（DB に触る前に断る）。
func TestReserveReviewCouponRejectsBelowMinimum(t *testing.T) {
	var q *db.Queries
	err := reserveReviewCoupon(context.Background(), q, uuid.New(), nil, db.ReviewRequest{BasePriceYen: 2999, CouponDiscountYen: 2000})
	var rule *ticketRuleError
	if !errors.As(err, &rule) || rule.code != "coupon_unavailable" || rule.message != couponMinPriceMessage {
		t.Fatalf("err %v", err)
	}
}

// 本体 #1623 T10：残高表示の額面は次に使われる1枚の実際の額面（既存 ¥2,000 と新規 ¥1,000 の混在でも一致する）。
// 保有がなければ新規付与の額面 ¥1,000 を出す。
func TestCouponJSONAmount(t *testing.T) {
	if got := couponJSON(db.CouponBalanceRow{Available: 3, AmountYen: 2000})["amount_yen"]; got != int32(2000) {
		t.Fatalf("mixed next 2000: %v", got)
	}
	if got := couponJSON(db.CouponBalanceRow{Available: 2, AmountYen: 1000})["amount_yen"]; got != int32(1000) {
		t.Fatalf("next 1000: %v", got)
	}
	if got := couponJSON(db.CouponBalanceRow{Available: 0, AmountYen: 0})["amount_yen"]; got != referralCouponYen {
		t.Fatalf("empty: %v", got)
	}
}
