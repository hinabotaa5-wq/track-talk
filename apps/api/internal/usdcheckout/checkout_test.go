package usdcheckout

import (
	"errors"
	"testing"
)

func openGate() Gate {
	return Gate{
		USPurchaseEnabled: true,
		ResidenceCountry:  "US",
		AdultAssessed:     true,
		TaxDetermined:     true,
		CapacityAvailable: true,
	}
}

// KY 6%: P=$50.00、C=$6.50、T=$2.61、A=$46.11。
func kyQuote() Quote {
	return Quote{PriceCents: 5000, CouponCents: 650, TaxCents: 261, TotalCents: 4611}
}

func newLedgerWithOrder(t *testing.T) *Ledger {
	t.Helper()
	l := NewLedger()
	if err := l.RegisterOrder("ord-1", kyQuote(), true, true); err != nil {
		t.Fatal(err)
	}
	if err := l.RegisterSession("ord-1", "cs_1"); err != nil {
		t.Fatal(err)
	}
	return l
}

func paidEvent() WebhookEvent {
	return WebhookEvent{
		EventID: "evt_1", SessionID: "cs_1", SignatureValid: true,
		Paid: true, AmountCents: 4611, Currency: CurrencyUSD, CapacityAvailable: true,
	}
}

// Checkoutで確認画面の総額がそのまま請求され再計算増額がないこと。
func TestCheckoutChargesConfirmedTotalWithoutRecalculation(t *testing.T) {
	p, err := BuildCheckoutParams("ord-1", kyQuote(), openGate(), "en")
	if err != nil {
		t.Fatal(err)
	}
	if p.Currency != CurrencyUSD || p.AmountCents != 4611 {
		t.Fatalf("unexpected params %+v", p)
	}
	if p.AutomaticTax {
		t.Fatal("automatic tax must be off to avoid recalculation increase")
	}
	if p.RequestThreeDSecure != "any" {
		t.Fatalf("3DS = %q, want any", p.RequestThreeDSecure)
	}
	for _, m := range p.PaymentMethodTypes {
		if m == "bank_transfer" || m == "customer_balance" {
			t.Fatalf("bank transfer must not be allowed: %v", p.PaymentMethodTypes)
		}
	}
	// Apple Pay・Google Pay は "card" のウォレットとして出るので、"card" だけを指定する（本体 #2429）。
	if len(p.PaymentMethodTypes) != 1 || p.PaymentMethodTypes[0] != "card" {
		t.Fatalf("payment method types = %v, want [card]", p.PaymentMethodTypes)
	}
	// 内訳が A=P-C+T を満たさない見積りは Session を作らない。
	bad := kyQuote()
	bad.TotalCents++
	if _, err := BuildCheckoutParams("ord-1", bad, openGate(), "en"); !errors.Is(err, ErrInvalidQuote) {
		t.Fatalf("want ErrInvalidQuote, got %v", err)
	}
	// Session 前ゲート: スイッチ OFF・未確定州・容量満杯では作らない。
	for name, mutate := range map[string]func(*Gate){
		"switch off":       func(g *Gate) { g.USPurchaseEnabled = false },
		"non-US residence": func(g *Gate) { g.ResidenceCountry = "JP" },
		"age pending":      func(g *Gate) { g.AdultAssessed = false },
		"reassessment":     func(g *Gate) { g.ReassessmentPending = true },
		"tax undetermined": func(g *Gate) { g.TaxDetermined = false },
		"capacity full":    func(g *Gate) { g.CapacityAvailable = false },
	} {
		g := openGate()
		mutate(&g)
		if _, err := BuildCheckoutParams("ord-1", kyQuote(), g, "en"); !errors.Is(err, ErrGateClosed) {
			t.Fatalf("%s: want ErrGateClosed, got %v", name, err)
		}
	}
}

// localeが表示言語（ja/en）に合うこと。
func TestLocaleMatchesDisplayLanguage(t *testing.T) {
	for lang, want := range map[string]string{
		"ja": "ja", "ja-JP": "ja", "en": "en", "en-US": "en", "": "en", "de": "en",
	} {
		if got := Locale(lang); got != want {
			t.Fatalf("Locale(%q) = %q, want %q", lang, got, want)
		}
		p, err := BuildCheckoutParams("ord-1", kyQuote(), openGate(), lang)
		if err != nil {
			t.Fatal(err)
		}
		if p.Locale != want {
			t.Fatalf("params locale for %q = %q, want %q", lang, p.Locale, want)
		}
	}
	// 表示通貨は居住国基準。税別注記は米国向け表示のみ。
	cases := []struct {
		residence, lang string
		want            Display
	}{
		{"US", "ja", Display{CurrencyUSD, true}},
		{"US", "en", Display{CurrencyUSD, true}},
		{"JP", "en", Display{CurrencyJPY, false}},
		{"", "ja", Display{CurrencyJPY, false}},
		{"", "en", Display{CurrencyUSD, true}},
	}
	for _, c := range cases {
		if got := DisplayFor(c.residence, c.lang); got != c.want {
			t.Fatalf("DisplayFor(%q,%q) = %+v, want %+v", c.residence, c.lang, got, c.want)
		}
	}
}

// Webhook不整合時に自動返金・クーポン復元・枠解放されること。
func TestWebhookMismatchRefundsRestoresCouponAndReleasesCapacity(t *testing.T) {
	for name, mutate := range map[string]func(*WebhookEvent){
		"amount mismatch":   func(ev *WebhookEvent) { ev.AmountCents = 4612 },
		"currency mismatch": func(ev *WebhookEvent) { ev.Currency = CurrencyJPY },
	} {
		l := newLedgerWithOrder(t)
		ev := paidEvent()
		mutate(&ev)
		inst, err := l.HandleWebhook(ev)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !inst.Refund || !inst.RestoreCoupon || !inst.ReleaseCapacity {
			t.Fatalf("%s: want refund+restore+release, got %+v", name, inst)
		}
		if inst.Status != StatusRefundRequired {
			t.Fatalf("%s: status = %s", name, inst.Status)
		}
		if err := l.MarkRefunded("ord-1"); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if st, _ := l.Status("ord-1"); st != StatusRefunded {
			t.Fatalf("%s: status = %s, want refunded", name, st)
		}
	}
	// 署名不正・未知 Session は処理しない。
	l := newLedgerWithOrder(t)
	ev := paidEvent()
	ev.SignatureValid = false
	if _, err := l.HandleWebhook(ev); err == nil {
		t.Fatal("invalid signature must be rejected")
	}
	ev = paidEvent()
	ev.SessionID = "cs_unknown"
	if _, err := l.HandleWebhook(ev); !errors.Is(err, ErrUnknownSession) {
		t.Fatalf("want ErrUnknownSession, got %v", err)
	}
	if st, _ := l.Status("ord-1"); st != StatusPending {
		t.Fatalf("status = %s, want pending", st)
	}
}

// 二重Webhook・複数Sessionが1注文に集約されること。
func TestDuplicateWebhookAndMultipleSessionsAggregateToOneOrder(t *testing.T) {
	l := newLedgerWithOrder(t)
	// 同一注文の2つ目の Session も同じ注文に集約する。
	if err := l.RegisterSession("ord-1", "cs_2"); err != nil {
		t.Fatal(err)
	}
	// 別注文への紐付けは競合。
	if err := l.RegisterOrder("ord-2", kyQuote(), false, false); err != nil {
		t.Fatal(err)
	}
	if err := l.RegisterSession("ord-2", "cs_1"); !errors.Is(err, ErrSessionConflict) {
		t.Fatalf("want ErrSessionConflict, got %v", err)
	}
	inst, err := l.HandleWebhook(paidEvent())
	if err != nil {
		t.Fatal(err)
	}
	if inst.Status != StatusPaid || inst.Refund {
		t.Fatalf("want paid without refund, got %+v", inst)
	}
	// 二重 Webhook は無変化。
	inst, err = l.HandleWebhook(paidEvent())
	if err != nil {
		t.Fatal(err)
	}
	if !inst.Duplicate || inst.Refund {
		t.Fatalf("want duplicate without refund, got %+v", inst)
	}
	// 別 Session での二重決済は重複請求として返金指示し、成立は1注文のまま。
	ev := paidEvent()
	ev.EventID = "evt_2"
	ev.SessionID = "cs_2"
	inst, err = l.HandleWebhook(ev)
	if err != nil {
		t.Fatal(err)
	}
	if !inst.Refund || inst.RefundReason != ReasonDuplicatePayment || inst.RefundCents != 4611 {
		t.Fatalf("want duplicate payment refund, got %+v", inst)
	}
	if st, _ := l.Status("ord-1"); st != StatusPaid {
		t.Fatalf("status = %s, want paid", st)
	}
}

// 決済成立時点で容量超過なら自動返金されること。
func TestCapacityExceededAtPaymentRefundsAutomatically(t *testing.T) {
	l := newLedgerWithOrder(t)
	ev := paidEvent()
	ev.CapacityAvailable = false
	inst, err := l.HandleWebhook(ev)
	if err != nil {
		t.Fatal(err)
	}
	if !inst.Refund || inst.RefundReason != ReasonCapacityExceeded || inst.RefundCents != 4611 {
		t.Fatalf("want capacity refund, got %+v", inst)
	}
	if !inst.RestoreCoupon || !inst.ReleaseCapacity {
		t.Fatalf("want coupon restore and capacity release, got %+v", inst)
	}
	// 返金指示後の再送 Webhook で二重返金しない。
	inst, err = l.HandleWebhook(ev)
	if err != nil {
		t.Fatal(err)
	}
	if !inst.Duplicate || inst.Refund {
		t.Fatalf("want duplicate without second refund, got %+v", inst)
	}
}
