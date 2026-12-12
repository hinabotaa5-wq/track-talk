package coachreward

import (
	"testing"
	"time"
)

func TestSingleRewardExamples(t *testing.T) {
	cases := []struct{ base, want Money }{
		{Money{"JPY", 1000}, Money{"JPY", 700}},  // Matsuo
		{Money{"USD", 5000}, Money{"USD", 3500}}, // Glenn
		{Money{"USD", 5000}, Money{"USD", 3500}}, // Cravon
		{Money{"GBP", 2500}, Money{"GBP", 1750}}, // Elliot GBP 17.50
		{Money{"USD", 2000}, Money{"USD", 1400}}, // Marcellus
		{Money{"JPY", 500}, Money{"JPY", 350}},   // floor
		{Money{"USD", 501}, Money{"USD", 351}},   // 350.7 half-up
		{Money{"USD", 505}, Money{"USD", 354}},   // 353.5 half-up tie
	}
	for _, c := range cases {
		got, err := SingleReward(c.base)
		if err != nil || got != c.want {
			t.Errorf("SingleReward(%v) = %v, %v; want %v", c.base, got, err, c.want)
		}
	}
	for _, bad := range []Money{{"EUR", 1000}, {"USD", 0}, {"USD", -5}} {
		if _, err := SingleReward(bad); err == nil {
			t.Errorf("SingleReward(%v) should fail", bad)
		}
	}
}

func TestCouponTaxConversionFeeNotDeducted(t *testing.T) {
	o := OrderAmounts{
		Base:           Money{"USD", 5000},
		CouponDiscount: Money{"USD", 650},
		Tax:            Money{"USD", 500},
		ConvertedPrice: Money{"JPY", 8000},
		PaymentFee:     Money{"USD", 175},
	}
	got, err := SingleRewardForOrder(o)
	if err != nil || got != (Money{"USD", 3500}) {
		t.Fatalf("got %v %v", got, err)
	}
}

func TestPremiumTermsGate(t *testing.T) {
	unit := Money{"USD", 1000}
	if _, err := PremiumReward(unit, PremiumTerms{}); err == nil {
		t.Fatal("unconfirmed premium terms must block reward/sale")
	}
	terms := PremiumTerms{Confirmed: true, RateBasisPoints: 6000, UnitAllocationFixed: true, ExpiryFixed: true, RefundFixed: true, QualityCancelFixed: true}
	if !terms.PremiumSellable() {
		t.Fatal("complete terms should be sellable")
	}
	got, err := PremiumReward(unit, terms)
	if err != nil || got != (Money{"USD", 600}) {
		t.Fatalf("premium reward = %v %v, want USD 600 (not automatic 70%%)", got, err)
	}
	terms.QualityCancelFixed = false
	if terms.PremiumSellable() {
		t.Fatal("incomplete contract terms must not be sellable")
	}
}

func TestEligibility(t *testing.T) {
	if !RewardEligible(OutcomeCompleted) {
		t.Fatal("completed must be eligible")
	}
	for _, o := range []UnitOutcome{OutcomeDeclined, OutcomeExpired, OutcomeStatutoryCancel, OutcomeQualityFullReduction} {
		if RewardEligible(o) {
			t.Errorf("%s must not be eligible", o)
		}
	}
}

func TestQualityFullCancellationOffset(t *testing.T) {
	reward := Money{"USD", 3500}
	// Full reduction, already paid in full: whole reward cancelled, offset next.
	c, err := CancelForQuality(reward, Money{"USD", 5000}, Money{"USD", 5000}, reward)
	if err != nil {
		t.Fatal(err)
	}
	if c.Cancelled != reward || c.Remaining.Amount != 0 || c.OffsetDue != reward {
		t.Fatalf("full cancellation = %+v", c)
	}
	// Offset against a smaller next payment becomes a claim.
	payable, claim, err := OffsetBalance(Money{"USD", 1400}, c.OffsetDue)
	if err != nil || payable.Amount != 0 || claim != (Money{"USD", 2100}) {
		t.Fatalf("offset balance = %v %v %v", payable, claim, err)
	}
	// Partial reduction: X/A = 1000/5000 = 20% of reward cancelled.
	c, err = CancelForQuality(reward, Money{"USD", 1000}, Money{"USD", 5000}, Money{"USD", 0})
	if err != nil || c.Cancelled != (Money{"USD", 700}) || c.Remaining != (Money{"USD", 2800}) || c.OffsetDue.Amount != 0 {
		t.Fatalf("partial cancellation = %+v %v", c, err)
	}
}

func TestOverseasPlan(t *testing.T) {
	loc := time.UTC
	p := OverseasPlan(time.Date(2026, 12, 10, 12, 0, 0, 0, loc))
	if p.Route != RouteWise || !p.NoCarryOver || p.CarriedOver {
		t.Fatalf("overseas plan = %+v", p)
	}
	if p.ClosingDate.Day() != 15 {
		t.Errorf("closing = %v, want 15th", p.ClosingDate)
	}
	if p.PayEarliest.Day() != 25 || p.PayLatest.Month() != time.January || p.PayLatest.Day() != 9 {
		t.Errorf("window = %v..%v, want +15..+30 days", p.PayEarliest, p.PayLatest)
	}
	p = OverseasPlan(time.Date(2026, 12, 20, 0, 0, 0, 0, loc))
	if p.ClosingDate.Day() != 31 {
		t.Errorf("closing = %v, want month-end", p.ClosingDate)
	}
}

func TestDomesticPlan(t *testing.T) {
	loc := time.UTC
	completed := time.Date(2026, 12, 10, 0, 0, 0, 0, loc)
	// >= 3,000: next month 15th.
	p := DomesticPlan(completed, 3000, false)
	if p.CarriedOver || p.PayLatest.Month() != time.January || p.PayLatest.Day() != 15 {
		t.Fatalf("domestic >=3000 = %+v", p)
	}
	// < 3,000 first time: carried once, month-after-next 15th in full.
	p = DomesticPlan(completed, 2999, false)
	if !p.CarriedOver || p.PayLatest.Month() != time.February || p.PayLatest.Day() != 15 {
		t.Fatalf("domestic carry = %+v", p)
	}
	// Already carried once: no second carry-over even under 3,000.
	p = DomesticPlan(completed, 100, true)
	if p.CarriedOver || p.PayLatest.Month() != time.January {
		t.Fatalf("domestic second carry must not happen = %+v", p)
	}
}

func TestRemittanceResendAndStatement(t *testing.T) {
	r := Remittance{ID: "r1", IdempotencyKey: "k1", Route: RouteWise, Amount: Money{"GBP", 1750}, Status: RemittanceFailed, Attempts: 1, FailureReason: "bank_rejected"}
	if err := r.Resend(); err != nil {
		t.Fatal(err)
	}
	if r.Status != RemittancePending || r.Attempts != 2 || r.Amount != (Money{"GBP", 1750}) {
		t.Fatalf("resend = %+v", r)
	}
	if err := r.Resend(); err == nil {
		t.Fatal("pending remittance must not resend")
	}
	r.Status = RemittanceSent
	if err := r.Resend(); err == nil {
		t.Fatal("sent remittance must not resend (double payment)")
	}
	sent := time.Date(2027, 1, 10, 0, 0, 0, 0, time.UTC)
	line := StatementLine{
		OrderID: "order-1", Unit: "single", BaseAmount: Money{"GBP", 2500},
		RateBasisPoints: 7000, RewardAmount: Money{"GBP", 1750},
		CancellationAmount: Money{"GBP", 0}, OffsetAmount: Money{"GBP", 0},
		RemittanceCurrency: "GBP", RemittanceAmount: Money{"GBP", 1750},
		RemittanceDate: &sent,
	}
	if err := line.Validate(); err != nil {
		t.Fatal(err)
	}
	line.OrderID = ""
	if err := line.Validate(); err == nil {
		t.Fatal("statement without order ID must fail")
	}
}

func TestCoachTaxRecordGate(t *testing.T) {
	now := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	unconfirmed := CoachTaxRecord{CoachID: "c1", WorkCountry: "US", WorkState: "FL", TaxStatus: TaxStatusUnconfirmed}
	if unconfirmed.Sellable() {
		t.Fatal("unconfirmed tax status must block sale")
	}
	foreign := CoachTaxRecord{CoachID: "c1", WorkCountry: "US", WorkState: "FL", TaxStatus: TaxStatusForeign, ConfirmedAt: &now}
	if !foreign.Sellable() || !foreign.WithholdingRequired() {
		t.Fatal("foreign x US services must be sellable with withholding branch flagged")
	}
	usPerson := CoachTaxRecord{CoachID: "c2", WorkCountry: "US", WorkState: "AZ", TaxStatus: TaxStatusUSPerson, ConfirmedAt: &now}
	if !usPerson.Sellable() || usPerson.WithholdingRequired() {
		t.Fatal("US person must be sellable without withholding branch")
	}
	noState := CoachTaxRecord{CoachID: "c3", WorkCountry: "US", TaxStatus: TaxStatusUSPerson, ConfirmedAt: &now}
	if noState.Sellable() {
		t.Fatal("US work state is required")
	}
}
