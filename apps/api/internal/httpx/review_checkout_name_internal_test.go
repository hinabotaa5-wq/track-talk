package httpx

import "testing"

// 本体 #2091：Stripe 商品名は plan で出し分ける。tier（"coach"）で判定して
// プレミアムでも「スタンダード」になっていた回帰を防ぐ。
func TestReviewCheckoutName(t *testing.T) {
	for _, tc := range []struct{ plan, locale, want string }{
		{planPremium, "ja", "プレミアム"},
		{planStandard, "ja", "スタンダード"},
		{planPremium, "en", "Premium review"},
		{planStandard, "en", "Standard review"},
		{"", "ja", "スタンダード"},
		{"", "en", "Standard review"},
	} {
		if got := reviewCheckoutName(tc.plan, tc.locale); got != tc.want {
			t.Errorf("reviewCheckoutName(%q, %q) = %q, want %q", tc.plan, tc.locale, got, tc.want)
		}
	}
	// USD 経路の商品名も plan で出し分ける。
	for _, tc := range []struct{ plan, locale, want string }{
		{planPremium, "ja", "プレミアム"},
		{planStandard, "ja", "スタンダード"},
		{planPremium, "en", "Premium"},
		{planStandard, "en", "Standard"},
	} {
		if got := usdCheckoutName(tc.plan, tc.locale); got != tc.want {
			t.Errorf("usdCheckoutName(%q, %q) = %q, want %q", tc.plan, tc.locale, got, tc.want)
		}
	}
}
