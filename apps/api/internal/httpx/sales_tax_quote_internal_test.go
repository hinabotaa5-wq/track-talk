package httpx

import (
	"testing"

	"github.com/hinata/track-talk/apps/api/internal/salestax"
)

type stubSalesTaxRate struct{ bps int64 }

func (s stubSalesTaxRate) RateBps(state string, addr salestax.Address, base int64) (int64, error) {
	return s.bps, nil
}

// 買主課税州の見積・確定と、返金時税比例調整（A12 が使う台帳）の接続。
func TestSalesTaxQuoteRefundProportionalAdjustment(t *testing.T) {
	// KY 6%: P=$50.00、C=$6.50、基礎 $43.50、T=$2.61、A=$46.11。
	addr := salestax.Address{Name: "Test User", Line1: "100 Main St", City: "City", State: "KY", ZIP: "40202", Country: "US"}
	q, err := salestax.Calculate(5000, 650, addr, true, stubSalesTaxRate{bps: 600})
	if err != nil {
		t.Fatal(err)
	}
	if q.TaxCents != 261 || q.TotalCents != 4611 {
		t.Fatalf("quote = %+v, want T=261 A=4611", q)
	}
	// USD Checkout（A08）へは表示額＝請求額のまま渡る。
	usd, err := usdQuoteFromSalesTax(q)
	if err != nil {
		t.Fatal(err)
	}
	if usd.TotalCents != q.DisplayCents() {
		t.Fatalf("checkout total %d != displayed %d", usd.TotalCents, q.DisplayCents())
	}
	// 返金台帳: 累計返金対象額 Gcum に対して税は比例調整される。
	// 半分（Gcum=$25.00）では T の半分 $1.31（130.5 half-up）、
	// 全額では T 全額 $2.61 に一致し、現金返金累計は A と一致する。
	ledger, err := salesTaxRefundLedger(q)
	if err != nil {
		t.Fatal(err)
	}
	ledger, inc, err := ledger.Apply("refund-half", 2500)
	if err != nil {
		t.Fatal(err)
	}
	if inc.Tax != 131 {
		t.Fatalf("half refund tax = %d, want 131 (%+v)", inc.Tax, inc)
	}
	// 同じ返金イベントの再送は二重計上しない（差分ゼロ）。
	if _, replay, err := ledger.Apply("refund-half", 2500); err != nil || replay.Gross != 0 || replay.Cash != 0 || replay.Tax != 0 {
		t.Fatalf("replay = %+v err=%v, want zero increment", replay, err)
	}
	ledger, inc, err = ledger.Apply("refund-rest", 2500)
	if err != nil {
		t.Fatal(err)
	}
	if inc.Tax != 130 || ledger.TaxCum != 261 {
		t.Fatalf("rest refund tax = %d cum=%d, want 130/261", inc.Tax, ledger.TaxCum)
	}
	if ledger.CashCum != q.TotalCents {
		t.Fatalf("cash refunded cum = %d, want A=%d", ledger.CashCum, q.TotalCents)
	}
	if ledger.CouponCum != q.CouponCents {
		t.Fatalf("coupon restored cum = %d, want C=%d", ledger.CouponCum, q.CouponCents)
	}
	if !ledger.FullyRefunded() {
		t.Fatal("ledger must be fully refunded")
	}
}
