package accounting

import "testing"

// #2491: 円のクーポン（coaching_coupons）の使用は注文記録を持たないので、使用の流れ（used）として
// 導出残高から引く。発行→使用の月の closing_derived は実残高と一致し、失効・取消しは従来どおり。
// ドルの注文の C（order_records）からの使用は従来どおりで、二重に引かない。
func TestJPYCouponUsedFlowReducesDerivedBalance(t *testing.T) {
	period := Period{Start: jst(2026, 12, 1, 0, 0, 0), End: jst(2027, 1, 1, 0, 0, 0)}
	in := Input{
		Period: period,
		Orders: []Order{
			// ドルの固定額クーポンの注文（C=650）。ドルの負債から1回だけ引く。
			{OrderID: "usd", Currency: "USD", ContractedAt: jst(2026, 12, 5, 9, 0, 0), PriceMinor: 10000, CouponMinor: 650, ChargedMinor: 9350},
		},
		CouponFlows: []CouponFlow{
			{Kind: "activated", Currency: "USD", AmountMinor: 650, OccurredAt: jst(2026, 11, 20, 9, 0, 0)},
			// 円：2,000円を3枚発行・有効化。1枚を12月に使い、1枚は失効、1枚は未使用。
			{Kind: "issued", Currency: "JPY", AmountMinor: 2000, OccurredAt: jst(2026, 11, 1, 9, 0, 0)},
			{Kind: "activated", Currency: "JPY", AmountMinor: 2000, OccurredAt: jst(2026, 11, 1, 9, 0, 0)},
			{Kind: "issued", Currency: "JPY", AmountMinor: 2000, OccurredAt: jst(2026, 11, 2, 9, 0, 0)},
			{Kind: "activated", Currency: "JPY", AmountMinor: 2000, OccurredAt: jst(2026, 11, 2, 9, 0, 0)},
			{Kind: "issued", Currency: "JPY", AmountMinor: 2000, OccurredAt: jst(2026, 12, 3, 9, 0, 0)},
			{Kind: "activated", Currency: "JPY", AmountMinor: 2000, OccurredAt: jst(2026, 12, 3, 9, 0, 0)},
			{Kind: "used", Currency: "JPY", AmountMinor: 2000, OccurredAt: jst(2026, 12, 10, 9, 0, 0)},
			{Kind: "expired", Currency: "JPY", AmountMinor: 2000, OccurredAt: jst(2026, 12, 20, 9, 0, 0)},
			// 翌月の使用は12月の導出に入らない。
			{Kind: "used", Currency: "JPY", AmountMinor: 2000, OccurredAt: jst(2027, 1, 5, 9, 0, 0)},
		},
		CouponCurrentBalance: map[string]int64{"JPY": 2000, "USD": 0},
	}
	var jpy, usd *CurrencySummary
	out := Summarize(in)
	for i := range out.Currencies {
		switch out.Currencies[i].Currency {
		case "JPY":
			jpy = &out.Currencies[i]
		case "USD":
			usd = &out.Currencies[i]
		}
	}
	if jpy == nil || usd == nil {
		t.Fatalf("currencies %+v", out.Currencies)
	}
	if jpy.Coupon.ClosingDerivedMinor != 2000 || jpy.Coupon.ClosingDerivedMinor != jpy.Coupon.CurrentBalanceMinor {
		t.Fatalf("JPY derived %d, want 2000 = current (%+v)", jpy.Coupon.ClosingDerivedMinor, jpy.Coupon)
	}
	if jpy.Coupon.UsedMinor != 2000 || jpy.Coupon.ExpiredMinor != 2000 || jpy.Coupon.ActivatedMinor != 2000 {
		t.Fatalf("JPY flows %+v", jpy.Coupon)
	}
	// ドルは注文の C だけで引く（650 有効化 − 650 使用 = 0）。
	if usd.Coupon.ClosingDerivedMinor != 0 || usd.Coupon.UsedMinor != 650 {
		t.Fatalf("USD coupon %+v, want derived 0 and used 650", usd.Coupon)
	}
}
