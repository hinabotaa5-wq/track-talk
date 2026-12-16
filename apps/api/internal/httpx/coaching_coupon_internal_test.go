package httpx

import (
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
		{3000, 1000, 2000, true},
		{8000, 1000, 7000, true},
		// 0円の経路は残す（現行の額面・下限では起きないが、額面が価格以上のクーポンで動く）。
		{1000, 1000, 0, false},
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

func TestReferralCouponDiscountAndMinimum(t *testing.T) {
	percent := referralCouponPercent
	for price, want := range map[int32]int32{900: 225, 999: 249, 1500: 375, 4500: 1125, 5000: 1250, 8000: 2000, 25000: 6250} {
		if discount, usable := couponDiscount(price, db.CoachingCoupon{DiscountPercent: &percent}); !usable || discount != want {
			t.Errorf("price %d discount %d usable %v, want %d", price, discount, usable, want)
		}
	}
	for _, amount := range []int32{1000, 2000} {
		c := db.CoachingCoupon{ID: uuid.New(), AmountYen: amount}
		_, _, err := selectReviewCoupon([]db.CoachingCoupon{c}, &c.ID, 2999)
		var rule *ticketRuleError
		if !errors.As(err, &rule) || rule.message != couponMinPriceMessage {
			t.Fatalf("fixed coupon allowed below minimum: %v", err)
		}
		if discount, usable := couponDiscount(3000, c); !usable || discount != amount {
			t.Fatalf("fixed coupon at minimum: discount %d usable %v", discount, usable)
		}
	}
}

func TestCouponSelectionAndSummary(t *testing.T) {
	percent := referralCouponPercent
	fixed := db.CoachingCoupon{ID: uuid.New(), AmountYen: 2000}
	percentage := db.CoachingCoupon{ID: uuid.New(), DiscountPercent: &percent}
	coupons := []db.CoachingCoupon{fixed, percentage}
	for _, tc := range []struct {
		price int32
		id    *uuid.UUID
		want  uuid.UUID
	}{
		{900, nil, percentage.ID},
		{4500, nil, fixed.ID},
		{8000, nil, fixed.ID},
		{25000, nil, percentage.ID},
		{25000, &fixed.ID, fixed.ID},
	} {
		got, _, err := selectReviewCoupon(coupons, tc.id, tc.price)
		if err != nil || got.ID != tc.want {
			t.Fatalf("price %d: selected %s err %v, want %s", tc.price, got.ID, err, tc.want)
		}
	}
	summary := couponJSON(coupons)
	if summary["amount_yen"] != int32(2000) || summary["available"] != 1 || len(summary["items"].([]map[string]any)) != 2 {
		t.Fatalf("mixed summary: %+v", summary)
	}
}
