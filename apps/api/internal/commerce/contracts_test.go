package commerce

import (
	"encoding/json"
	"testing"
	"time"
)

var epoch = time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)

func record(id string, at time.Time) Record {
	return Record{ID: id, IdempotencyKey: id, ReasonCode: "fixture", ActorKind: ActorSystem, ActorID: "system", At: at}
}

func TestUnitTransitionSpecification(t *testing.T) {
	// Independent transcription of every cell in issue #1681 §4.3.
	table := map[UnitState][]UnitState{
		Unconfirmed:    {AwaitingAnswer, Expired, CanceledBeforeStart, Unfulfilled},
		AwaitingAnswer: {AnswerStarted, CanceledBeforeStart, Unfulfilled},
		AnswerStarted:  {Provided, Unfulfilled},
		Provided:       {QualityReview, RefundApproved, Provided},
		QualityReview:  {RefundApproved, Provided},
		RefundApproved: {Refunded},
		Expired:        {}, CanceledBeforeStart: {RefundApproved},
		Unfulfilled: {RefundApproved}, Refunded: {},
	}
	states := []UnitState{Unconfirmed, AwaitingAnswer, AnswerStarted, Provided, QualityReview, RefundApproved, Expired, CanceledBeforeStart, Unfulfilled, Refunded, "unknown", ""}
	if len(table) != 10 {
		t.Fatal("specification must have ten states")
	}
	for _, from := range states {
		for _, to := range states {
			want := false
			for _, allowed := range table[from] {
				if to == allowed {
					want = true
				}
			}
			if got := CanTransitionUnit(from, to, false); got != want {
				t.Errorf("%q -> %q: got %v want %v", from, to, got, want)
			}
			if CanTransitionUnit(from, to, true) {
				t.Errorf("terminal %q -> %q", from, to)
			}
		}
	}
}

func TestOrderTransitionSpecification(t *testing.T) {
	table := map[OrderState][]OrderState{
		OrderUndeclared: {OrderInProgress, OrderCancelPending}, OrderInProgress: {OrderTerminal},
		OrderCancelPending: {OrderCancelRefunded}, OrderTerminal: {}, OrderCancelRefunded: {},
	}
	for from := range table {
		for to := range table {
			want := false
			for _, allowed := range table[from] {
				if to == allowed {
					want = true
				}
			}
			if CanTransitionOrder(from, to) != want {
				t.Errorf("%s -> %s", from, to)
			}
		}
	}
	if CanTransitionOrder("", OrderInProgress) {
		t.Fatal("unknown order state accepted")
	}
}

func TestFinalizationAndTerminalAttributes(t *testing.T) {
	deadline := epoch.Add(14 * 24 * time.Hour)
	for _, state := range []UnitState{Provided, Expired, Refunded, QualityReview, RefundApproved} {
		for _, now := range []time.Time{deadline.Add(-time.Second), deadline, deadline.Add(time.Second)} {
			want := state == Expired || state == Refunded || (state == Provided && now.After(deadline))
			if IsTerminal(state, deadline, now) != want {
				t.Errorf("terminal %s at %s", state, now)
			}
		}
	}
	if IsTerminal(Provided, time.Time{}, deadline) {
		t.Fatal("missing deadline is not terminal")
	}
	for _, state := range []UnitState{Provided, Expired, CanceledBeforeStart, Unfulfilled} {
		fixed := FixGroupFinalizedAt(time.Time{}, state, epoch)
		if !fixed.Equal(epoch) || !FixGroupFinalizedAt(fixed, Refunded, deadline).Equal(epoch) {
			t.Fatal("group finalization was not fixed")
		}
	}
	if !FixGroupFinalizedAt(time.Time{}, QualityReview, epoch).IsZero() {
		t.Fatal("quality review cannot create group finalization")
	}
	if !FixProvisionCompletedAt(time.Time{}, nil, epoch).IsZero() {
		t.Fatal("undeclared order completed")
	}
	for _, state := range []UnitState{Unconfirmed, AwaitingAnswer, AnswerStarted, QualityReview, RefundApproved, Unfulfilled} {
		if !FixProvisionCompletedAt(time.Time{}, []UnitState{Provided, state}, epoch).IsZero() {
			t.Errorf("completion with %s", state)
		}
	}
	fixed := FixProvisionCompletedAt(time.Time{}, []UnitState{Provided, Expired, CanceledBeforeStart, Refunded}, epoch)
	if !fixed.Equal(epoch) || !FixProvisionCompletedAt(fixed, []UnitState{QualityReview}, deadline).Equal(epoch) {
		t.Fatal("provision-completion time rolled back")
	}
}

func TestTestOrdersExcludedFromAllAggregations(t *testing.T) {
	rows := []struct {
		flags OrderFlags
		value int
	}{
		{OrderFlags{IsTest: No}, 7}, {OrderFlags{IsTest: Yes}, 100},
		{OrderFlags{}, 1000}, {OrderFlags{IsTest: Flag(99)}, 10000},
	}
	for _, aggregate := range []Aggregate{Sales, Referral, Capacity, Reward} {
		t.Run(string(aggregate), func(t *testing.T) {
			total := 0
			for _, row := range rows {
				if row.flags.EligibleFor(aggregate) {
					total += row.value
				}
			}
			if total != 7 {
				t.Fatalf("test or unclassified order counted: %d", total)
			}
		})
	}
	if rows[0].flags.EligibleFor("unknown") {
		t.Fatal("unknown aggregate accepted")
	}
}

func TestSaleInputsFailClosed(t *testing.T) {
	for _, purchase := range []Flag{Unknown, No, Yes, 99} {
		for _, ready := range []Flag{Unknown, No, Yes, 99} {
			for _, stopped := range []Flag{Unknown, No, Yes, 99} {
				got := (SaleInputs{purchase, ready, stopped}).CanSell()
				want := purchase == Yes && ready == Yes && stopped == No
				if got != want {
					t.Errorf("inputs %d/%d/%d: %v", purchase, ready, stopped, got)
				}
			}
		}
	}
	if RequiredFlagsReady([]string{"a", "b"}, map[string]Flag{"a": Yes}) != Unknown {
		t.Fatal("missing readiness input accepted")
	}
	if RequiredFlagsReady(nil, nil) != Unknown || RequiredFlagsReady([]string{"a", "a"}, nil) != Unknown || RequiredFlagsReady([]string{""}, nil) != Unknown {
		t.Fatal("invalid manifest accepted")
	}
	if RequiredFlagsReady([]string{"a", "b"}, map[string]Flag{"a": Yes, "b": No}) != No {
		t.Fatal("false gate accepted")
	}
	if RequiredFlagsReady([]string{"a", "b"}, map[string]Flag{"a": Yes, "b": Yes}) != Yes {
		t.Fatal("ready gates rejected")
	}
	var missing SaleInputs
	if err := json.Unmarshal([]byte(`{"purchase_switch":2,"release_ready":2}`), &missing); err != nil {
		t.Fatal(err)
	}
	if missing.CanSell() {
		t.Fatal("missing JSON flag accepted")
	}
}

func TestRecordFormatAndValidation(t *testing.T) {
	r := record("event", epoch)
	r.RefundID, r.CouponID, r.TaxAdjustmentID, r.ReversesEventID = "refund", "coupon", "tax", "previous"
	encoded, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var restored Record
	if err := json.Unmarshal(encoded, &restored); err != nil || restored != r || restored.Validate() != nil {
		t.Fatalf("record roundtrip: %s %v", encoded, err)
	}
	for _, mutate := range []func(*Record){
		func(r *Record) { r.ID = "" }, func(r *Record) { r.IdempotencyKey = "" }, func(r *Record) { r.ReasonCode = "" },
		func(r *Record) { r.ActorID = "" }, func(r *Record) { r.ActorKind = "unknown" }, func(r *Record) { r.At = time.Time{} },
	} {
		bad := r
		mutate(&bad)
		if bad.Validate() == nil {
			t.Fatal("invalid record accepted")
		}
	}
}

func TestUnitTransitionRecord(t *testing.T) {
	e := UnitTransition{Record: record("transition", epoch), OrderID: "order", UnitID: "unit", From: Unconfirmed, To: AwaitingAnswer}
	if err := e.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*UnitTransition){
		func(e *UnitTransition) { e.Record.ID = "" }, func(e *UnitTransition) { e.OrderID = "" },
		func(e *UnitTransition) { e.UnitID = "" }, func(e *UnitTransition) { e.To = Provided },
		func(e *UnitTransition) { e.TerminalBefore = true },
	} {
		bad := e
		mutate(&bad)
		if bad.Validate() == nil {
			t.Fatal("invalid transition record accepted")
		}
	}
}

func TestRefundApprovalIsNotExecution(t *testing.T) {
	r := Refund{ID: "refund", Currency: "USD", AmountMinor: 650, Approval: record("approved", epoch)}
	if state, err := r.State(); state != RefundExecutionPending || err != nil {
		t.Fatal(state, err)
	}
	e := record("executed", epoch.Add(time.Hour))
	done, err := r.Complete(e)
	if err != nil {
		t.Fatal(err)
	}
	if state, err := done.State(); state != RefundExecutionCompleted || err != nil {
		t.Fatal(state, err)
	}
	if _, err := done.Complete(e); err != nil {
		t.Fatal("duplicate execution rejected", err)
	}
	if _, err := done.Complete(record("changed", e.At)); err == nil {
		t.Fatal("conflicting execution accepted")
	}
	if r.Execution != nil {
		t.Fatal("approval snapshot mutated")
	}
	r.AmountMinor = 0
	if state, err := r.State(); state != RefundExecutionCompleted || err != nil {
		t.Fatal("zero refund must settle on approval", state, err)
	}
	r.AmountMinor = -1
	if _, err := r.State(); err == nil {
		t.Fatal("negative refund accepted")
	}
	r.AmountMinor = 650
	if _, err := r.Complete(record("early", epoch.Add(-time.Second))); err == nil {
		t.Fatal("execution before approval accepted")
	}
}
