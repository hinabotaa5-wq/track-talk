package httpx

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/mail"
)

// #2493：見覚えのない返金の運営メールは通貨どおりに金額を書く。
func TestRefundAmountText(t *testing.T) {
	for _, c := range []struct {
		amount   int
		currency string
		want     string
	}{
		{1234, "usd", "$12.34"},
		{1234, "USD", "$12.34"},
		{5, "usd", "$0.05"},
		{19080, "usd", "$190.80"},
		{1500, "jpy", "1500円"},
		{1500, "", "1500（通貨不明）"},
		{999, "eur", "999 EUR"},
	} {
		if got := refundAmountText(c.amount, c.currency); got != c.want {
			t.Errorf("refundAmountText(%d, %q) = %q, want %q", c.amount, c.currency, got, c.want)
		}
	}
}

// ドル（1234セント）の見覚えのない返金は「金額: $12.34」、円は従来どおり「金額: 1500円」と運営メールに出る。
func TestAlertUnknownRefundMailCurrency(t *testing.T) {
	x := newUSDAlertFixture(t, 1)
	x.s.cfg.OpsAlertEmail = "ops@example.com"
	x.s.mail = mail.Client{DevLog: true}
	mailText := func(n refundNotice) string {
		t.Helper()
		x.logs.Reset()
		x.s.alertUnknownRefund(context.Background(), n, time.Now())
		for _, line := range strings.Split(x.logs.String(), "\n") {
			if strings.Contains(line, "mail (dev log, not sent)") && strings.Contains(line, n.RefundID) {
				return line
			}
		}
		t.Fatalf("no ops mail for %s: %s", n.RefundID, x.logs.String())
		return ""
	}
	usd := mailText(refundNotice{RefundID: uniqueRefundID("re_usd_cur"), PaymentIntent: "pi_usd_cur_" + time.Now().Format("150405.000000"), Amount: 1234, Currency: "usd"})
	if !strings.Contains(usd, `金額: $12.34\n`) || strings.Contains(usd, "1234円") {
		t.Fatalf("USD mail: %s", usd)
	}
	jpy := mailText(refundNotice{RefundID: uniqueRefundID("re_jpy_cur"), PaymentIntent: "pi_jpy_cur_" + time.Now().Format("150405.000000"), Amount: 1500, Currency: "jpy"})
	if !strings.Contains(jpy, `金額: 1500円\n`) {
		t.Fatalf("JPY mail: %s", jpy)
	}
}
