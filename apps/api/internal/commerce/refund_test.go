package commerce

import (
	"testing"
	"time"
)

func mustLedger(t *testing.T, p, c, tax int64) RefundLedger {
	t.Helper()
	l, err := NewRefundLedger(OrderAmounts{Currency: "USD", Price: p, Coupon: c, Tax: tax}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// Appendix A examples 1-3: cash $19.40 / $48.50 / $30.21.
func TestAppendixAExamples(t *testing.T) {
	// Example 1: P=$50, C=$6.50, T=$5, A=$48.50, G=$20.
	l := mustLedger(t, 5000, 650, 500)
	if l.Amounts.Charged() != 4850 {
		t.Fatalf("A = %d, want 4850", l.Amounts.Charged())
	}
	_, inc, err := l.Apply("e1", 2000)
	if err != nil {
		t.Fatal(err)
	}
	if inc.Cash != 1940 || inc.CouponRestore != 260 || inc.Tax != 200 {
		t.Fatalf("example1 = %+v, want cash 1940 coupon 260 tax 200", inc)
	}
	if inc.Cash+inc.CouponRestore != 2000+inc.Tax {
		t.Fatalf("example1 total mismatch: %+v", inc)
	}

	// Example 2: full refund, cash = A.
	l2 := mustLedger(t, 5000, 650, 500)
	l2, inc2, err := l2.Apply("e1", 5000)
	if err != nil {
		t.Fatal(err)
	}
	if inc2.Cash != 4850 || inc2.CouponRestore != 650 || inc2.Tax != 500 || !l2.FullyRefunded() {
		t.Fatalf("example2 = %+v", inc2)
	}

	// Example 3: premium P=$70, C=$6.50, T=$7, weights 3,3,1.
	alloc, err := GrossAllocations(7000, []int64{3, 3, 1})
	if err != nil {
		t.Fatal(err)
	}
	if alloc[0] != 3000 || alloc[1] != 3000 || alloc[2] != 1000 {
		t.Fatalf("allocations = %v, want [3000 3000 1000]", alloc)
	}
	l3 := mustLedger(t, 7000, 650, 700)
	_, inc3, err := l3.Apply("g1", alloc[0])
	if err != nil {
		t.Fatal(err)
	}
	if inc3.Cash != 3021 || inc3.CouponRestore != 279 || inc3.Tax != 300 {
		t.Fatalf("example3 = %+v, want cash 3021 coupon 279 tax 300", inc3)
	}
}

// Refunding every unit in steps totals cash=A, coupon=C, tax=T, for awkward
// amounts where per-unit rounding would drift.
func TestFullRefundTotals(t *testing.T) {
	cases := []struct{ p, c, tax int64 }{
		{5000, 650, 500},
		{3333, 1111, 277},
		{999, 999, 0},
		{7000, 650, 700},
		{12345, 0, 987},
		{500, 500, 50},
	}
	for _, tc := range cases {
		alloc, err := GrossAllocations(tc.p, []int64{3, 3, 1})
		if err != nil {
			t.Fatal(err)
		}
		l := mustLedger(t, tc.p, tc.c, tc.tax)
		var cash, coupon, tax int64
		for i, g := range alloc {
			if g == 0 {
				continue
			}
			var inc RefundIncrement
			l, inc, err = l.Apply(string(rune('a'+i)), g)
			if err != nil {
				t.Fatal(err)
			}
			if inc.Cash < 0 || inc.CouponRestore < 0 || inc.Tax < 0 {
				t.Fatalf("negative increment %+v case %+v", inc, tc)
			}
			cash += inc.Cash
			coupon += inc.CouponRestore
			tax += inc.Tax
		}
		if cash != l.Amounts.Charged() || coupon != tc.c || tax != tc.tax {
			t.Fatalf("case %+v totals cash=%d coupon=%d tax=%d, want A=%d C=%d T=%d",
				tc, cash, coupon, tax, l.Amounts.Charged(), tc.c, tc.tax)
		}
	}
}

// Increments are always non-negative and replaying an event never refunds
// twice; exceeding P is rejected.
func TestNonNegativeAndNoDoubleRefund(t *testing.T) {
	for p := int64(500); p <= 20000; p += 137 {
		for _, c := range []int64{0, p / 3, p} {
			l := mustLedger(t, p, c, p/10)
			remaining := p
			step := int64(1)
			for remaining > 0 {
				g := step
				if g > remaining {
					g = remaining
				}
				var inc RefundIncrement
				var err error
				l, inc, err = l.Apply("ev", g)
				if err != nil {
					// same event id with new gross must conflict after first
					if step > 1 {
						break
					}
					t.Fatal(err)
				}
				if inc.Cash < 0 || inc.CouponRestore < 0 || inc.Tax < 0 {
					t.Fatalf("negative increment p=%d c=%d %+v", p, c, inc)
				}
				remaining -= g
				step++
				// replay is a no-op
				l2, inc2, err := l.Apply("ev", g)
				if err != nil || inc2 != (RefundIncrement{}) || l2.Gcum != l.Gcum {
					t.Fatalf("replay changed ledger: %+v err=%v", inc2, err)
				}
				break
			}
		}
	}
	l := mustLedger(t, 5000, 650, 500)
	l, _, err := l.Apply("a", 4000)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := l.Apply("a", 1000); err != ErrConflict {
		t.Fatalf("same event different gross err = %v", err)
	}
	if _, _, err := l.Apply("b", 1001); err != ErrConflict {
		t.Fatalf("exceeding P err = %v", err)
	}
	if _, _, err := l.Apply("b", 0); err != ErrContract {
		t.Fatalf("zero gross err = %v", err)
	}
}

// During a dispute the ledger is frozen and states do not move; on loss the
// allocation follows the §11.3 order and transition targets.
func TestChargebackFreezeAndAllocation(t *testing.T) {
	l := mustLedger(t, 7000, 650, 700).Freeze()
	if _, _, err := l.Apply("x", 100); err != ErrConflict {
		t.Fatalf("frozen apply err = %v", err)
	}
	l = l.Unfreeze()
	if _, _, err := l.Apply("x", 100); err != nil {
		t.Fatal(err)
	}

	units := []ChargebackUnit{
		{ID: "summary", Kind: UnitSummary, State: Unconfirmed, DeclarationIdx: 2, CashExposure: 1000},
		{ID: "g2", Kind: UnitGroup, State: AwaitingAnswer, DeclarationIdx: 1, CashExposure: 3000},
		{ID: "g1", Kind: UnitGroup, State: RefundApproved, DeclarationIdx: 0, CashExposure: 2000},
		{ID: "old", Kind: UnitGroup, State: Expired, DeclarationIdx: 0, CashExposure: 500},
	}
	out, loss, err := AllocateChargebackLoss(units, 4500, false)
	if err != nil {
		t.Fatal(err)
	}
	// Order: refund-approved g1 (2000), awaiting g2 (2500 of 3000 partial),
	// summary unallocated, expired never allocated.
	byID := map[string]ChargebackOutcome{}
	for _, oc := range out {
		byID[oc.UnitID] = oc
	}
	if byID["g1"].Allocated != 2000 || !byID["g1"].FullyAllocated || byID["g1"].ToState != Refunded {
		t.Fatalf("g1 = %+v", byID["g1"])
	}
	if byID["g2"].Allocated != 2500 || !byID["g2"].PartiallyAllocate || byID["g2"].ToState != CanceledBeforeStart {
		t.Fatalf("g2 = %+v", byID["g2"])
	}
	if byID["summary"].Allocated != 0 || byID["summary"].ToState != "" {
		t.Fatalf("summary = %+v", byID["summary"])
	}
	if byID["old"].Allocated != 0 || loss != 0 {
		t.Fatalf("old = %+v loss=%d", byID["old"], loss)
	}
	if !byID["g1"].ReleaseSlots || !byID["g1"].CountsRolling {
		t.Fatalf("slots/rolling = %+v", byID["g1"])
	}

	// Full dispute exceeding allocatable exposure: excess is operator loss.
	_, loss, err = AllocateChargebackLoss(units, 10000, false)
	if err != nil {
		t.Fatal(err)
	}
	if loss != 10000-6000 {
		t.Fatalf("operator loss = %d, want 4000", loss)
	}

	// Provided unit stays provided; reward reversed only on fraud.
	provided := []ChargebackUnit{{ID: "p", Kind: UnitSingle, State: Provided, CashExposure: 1000}}
	out, _, _ = AllocateChargebackLoss(provided, 1000, false)
	if out[0].ToState != "" || out[0].RewardReversed {
		t.Fatalf("provided = %+v", out[0])
	}
	out, _, _ = AllocateChargebackLoss(provided, 1000, true)
	if !out[0].RewardReversed {
		t.Fatalf("provided fraud = %+v", out[0])
	}

	// Answer-started -> unfulfilled; summary unconfirmed -> unfulfilled;
	// undeclared order fully allocated cancels the order.
	mixed := []ChargebackUnit{
		{ID: "started", Kind: UnitGroup, State: AnswerStarted, DeclarationIdx: 0, CashExposure: 100},
		{ID: "sum", Kind: UnitSummary, State: Unconfirmed, DeclarationIdx: 1, CashExposure: 100},
	}
	out, _, _ = AllocateChargebackLoss(mixed, 200, false)
	if out[0].ToState != Unfulfilled || out[1].ToState != Unfulfilled {
		t.Fatalf("mixed = %+v", out)
	}
	undeclared := []ChargebackUnit{{ID: "order", CashExposure: 4850, UndeclaredOrder: true}}
	out, _, _ = AllocateChargebackLoss(undeclared, 4850, false)
	if !out[0].CancelOrder || out[0].ToState != Refunded {
		t.Fatalf("undeclared = %+v", out[0])
	}
}

// A zero-amount unit is refunded on approval with no execution.
func TestZeroAmountUnitRefundedWithoutExecution(t *testing.T) {
	approval := Record{ID: "r1", IdempotencyKey: "k1", ReasonCode: "quality", ActorKind: ActorOperator, ActorID: "op", At: time.Now(), RefundID: "refund-1"}
	ins, refund, err := Instruction("order-1", "USD", "pm_original", "pm_original", RefundIncrement{Gross: 100, Cash: 0, CouponRestore: 100}, approval)
	if err != nil {
		t.Fatal(err)
	}
	if ins.ExecutionRequired() {
		t.Fatal("zero amount must not execute")
	}
	state, err := refund.State()
	if err != nil || state != RefundExecutionCompleted {
		t.Fatalf("state = %s err=%v", state, err)
	}
}

// Refunds go to the original payment method in the billing currency only.
func TestRefundToOriginalMethodBillingCurrency(t *testing.T) {
	approval := Record{ID: "r1", IdempotencyKey: "k1", ReasonCode: "deadline", ActorKind: ActorSystem, ActorID: "sys", At: time.Now(), RefundID: "refund-1"}
	inc := RefundIncrement{Gross: 2000, Cash: 1940, CouponRestore: 260, Tax: 200}
	ins, refund, err := Instruction("order-1", "USD", "pm_original", "pm_original", inc, approval)
	if err != nil {
		t.Fatal(err)
	}
	if ins.Currency != "USD" || ins.PaymentMethodID != "pm_original" || ins.AmountMinor != 1940 || !ins.ExecutionRequired() {
		t.Fatalf("instruction = %+v", ins)
	}
	if refund.Currency != "USD" || refund.AmountMinor != 1940 {
		t.Fatalf("refund = %+v", refund)
	}
	if _, _, err := Instruction("order-1", "USD", "pm_original", "pm_other", inc, approval); err != ErrContract {
		t.Fatalf("different method err = %v", err)
	}
}

func TestQualityGrossAndEligibility(t *testing.T) {
	if g, err := QualityGross(3000, 2000, false); err != nil || g != 2000 {
		t.Fatalf("g=%d err=%v", g, err)
	}
	if g, err := QualityGross(3000, 0, true); err != nil || g != 3000 {
		t.Fatalf("auto g=%d err=%v", g, err)
	}
	if _, err := QualityGross(3000, 3001, false); err != ErrContract {
		t.Fatalf("over remaining err = %v", err)
	}
	if !RefundEligible(AwaitingAnswer, ReasonCancelBeforeStart) || RefundEligible(AnswerStarted, ReasonCancelBeforeStart) {
		t.Fatal("cancel-before-start eligibility wrong")
	}
	if RefundEligible(Provided, ReasonDeadline) || RefundEligible(Expired, ReasonQuality) {
		t.Fatal("provided/expired must not refund outside quality")
	}
	if !RefundEligible(QualityReview, ReasonQuality) {
		t.Fatal("quality review must be eligible")
	}
}

func TestCouponRestoreExpiryAndTiming(t *testing.T) {
	original := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	terminal := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	judged := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	if got := CouponRestoreExpiry(original, terminal, judged); !got.Equal(terminal.Add(30 * 24 * time.Hour)) {
		t.Fatalf("expiry = %v", got)
	}
	later := time.Date(2027, 6, 1, 0, 0, 0, 0, time.UTC)
	if got := CouponRestoreExpiry(later, terminal, judged); !got.Equal(later) {
		t.Fatalf("expiry = %v, want original later date", got)
	}
	detected := time.Date(2026, 12, 13, 1, 0, 0, 0, time.UTC)
	if !AutoRefundStartDeadline(detected).Equal(detected.Add(24 * time.Hour)) {
		t.Fatal("auto start deadline wrong")
	}
	if ExecutionStale(detected, detected.Add(15*24*time.Hour), true) {
		t.Fatal("dispute time must not count as stale")
	}
	if !ExecutionStale(detected, detected.Add(15*24*time.Hour), false) {
		t.Fatal("15 days awaiting execution must be stale")
	}
}

func TestRollingFailureReasons(t *testing.T) {
	for _, r := range []FailureReason{FailureUserCancel, FailureQualityRefund, FailureChargeback} {
		if !r.CountsTowardRolling() {
			t.Fatalf("%s must count", r)
		}
	}
	for _, r := range []FailureReason{FailureCoachDecline, FailureCoachTimeout, FailureOperatorCancel, FailureTranslation, FailureHealthScreening} {
		if r.CountsTowardRolling() {
			t.Fatalf("%s must not count", r)
		}
	}
}

func TestGrossAllocationsSumAndValidation(t *testing.T) {
	for total := int64(0); total <= 10000; total += 97 {
		alloc, err := GrossAllocations(total, []int64{2, 3, 1, 1})
		if err != nil {
			t.Fatal(err)
		}
		var sum int64
		for _, a := range alloc {
			if a < 0 {
				t.Fatalf("negative allocation %v", alloc)
			}
			sum += a
		}
		if sum != total {
			t.Fatalf("alloc %v sum %d != %d", alloc, sum, total)
		}
	}
	if _, err := GrossAllocations(100, nil); err != ErrContract {
		t.Fatalf("empty weights err = %v", err)
	}
	if _, err := GrossAllocations(100, []int64{1, 0}); err != ErrContract {
		t.Fatalf("zero weight err = %v", err)
	}
	single, err := GrossAllocations(5000, []int64{1})
	if err != nil || single[0] != 5000 {
		t.Fatalf("single = %v err=%v", single, err)
	}
}
