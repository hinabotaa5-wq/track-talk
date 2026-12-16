package httpx

import (
	"testing"

	"github.com/hinata/track-talk/apps/api/internal/baseprice"
)

// 希望価格・申請額の通貨表示は JPY/USD/GBP/CAD/AUD のいずれでも崩れない。
func TestFormatBaseAmountCurrencies(t *testing.T) {
	cases := []struct {
		currency string
		amount   int64
		want     string
	}{
		{"JPY", 1500, "¥1,500"},
		{"USD", 5000, "$50.00"},
		{"GBP", 2550, "£25.50"},
		{"CAD", 7000, "CAD 70.00"},
		{"AUD", 123456, "AUD 1,234.56"},
	}
	for _, tc := range cases {
		if got := formatBaseAmount(tc.currency, tc.amount); got != tc.want {
			t.Fatalf("formatBaseAmount(%s, %d) = %q, want %q", tc.currency, tc.amount, got, tc.want)
		}
	}
	yen := int64(7350)
	lines := desiredPriceLines(
		map[string]*int64{coachPlanStandard: &yen},
		map[string]baseprice.Price{coachPlanStandard: {Currency: "CAD", Amount: 7000}},
	)
	if len(lines) != 1 || lines[0] != "希望価格（スタンダード）：CAD 70.00（円換算 ¥7,350）" {
		t.Fatalf("desiredPriceLines CAD = %q", lines)
	}
	if lines := desiredPriceLines(nil, nil); len(lines) != 0 {
		t.Fatalf("desiredPriceLines empty = %q", lines)
	}
}
