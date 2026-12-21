package accounting

import "testing"

// #2152: 率クーポン・紹介コード割引は発行時に負債として積んでいない値引きのため、
// クーポン負債の導出（ClosingDerivedMinor）・使用・戻しに入れない。固定額クーポンだけで導出が実残高と一致する。
func TestCouponDerivationExcludesDiscountOnlyOrders(t *testing.T) {
	period, _ := ParsePeriod("2026-12")
	at := jst(2026, 12, 3, 9, 0, 0)
	refundAt := jst(2026, 12, 4, 9, 0, 0)
	in := Input{
		Period: period,
		Orders: []Order{
			// 固定額クーポン ¥650 相当（6.50 USD）を使った注文。後で全額返金し戻した。
			{OrderID: "fixed", Currency: "USD", ContractedAt: at, PriceMinor: 5000, CouponMinor: 650, ChargedMinor: 4350, Status: "refunded"},
			// 20%クーポンの注文（全額返金で使用1回が戻り、戻した額で coupon_return が記録される）。
			{OrderID: "percent", Currency: "USD", ContractedAt: at, PriceMinor: 10000, CouponMinor: 2000, ChargedMinor: 8000, Status: "refunded", CouponIsDiscount: true},
			// 紹介コード割引の注文（クーポンなし）。
			{OrderID: "referral", Currency: "USD", ContractedAt: at, PriceMinor: 10000, CouponMinor: 2000, ChargedMinor: 8000, Status: "paid", CouponIsDiscount: true},
		},
		Events: []Event{
			{OrderID: "fixed", Kind: "coupon_return", OccurredAt: refundAt, Currency: "USD", AmountMinor: 650},
			{OrderID: "percent", Kind: "coupon_return", OccurredAt: refundAt, Currency: "USD", AmountMinor: 2000, CouponIsDiscount: true},
		},
		CouponFlows: []CouponFlow{
			{Kind: "activated", Currency: "USD", AmountMinor: 650, OccurredAt: jst(2026, 12, 1, 9, 0, 0)},
			// 率クーポンは額面0で有効化される。
			{Kind: "activated", Currency: "USD", AmountMinor: 0, OccurredAt: jst(2026, 12, 1, 9, 0, 0)},
		},
		CouponCurrentBalance: map[string]int64{"USD": 650},
	}
	usd := Summarize(in).Currencies[0]
	if usd.Coupon.ClosingDerivedMinor != 650 || usd.Coupon.ClosingDerivedMinor != usd.Coupon.CurrentBalanceMinor {
		t.Fatalf("derived %d, want fixed-coupon balance 650 (%+v)", usd.Coupon.ClosingDerivedMinor, usd.Coupon)
	}
	if usd.Coupon.UsedMinor != 650 || usd.Coupon.ReturnedMinor != 650 {
		t.Fatalf("used %d returned %d, want 650/650", usd.Coupon.UsedMinor, usd.Coupon.ReturnedMinor)
	}
	// 注文側の割引合計（値引きを含む C）は従来どおり全額。
	if usd.CouponMinor != 4650 {
		t.Fatalf("orders coupon %d, want 4650", usd.CouponMinor)
	}
}
