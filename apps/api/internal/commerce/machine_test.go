package commerce

import (
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)

func rec(id string, actor ActorKind, at time.Time) Record {
	return Record{ID: id, IdempotencyKey: id, ReasonCode: "test", ActorKind: actor, ActorID: "actor", At: at}
}

// Test item 1: transitions outside the table are impossible.
func TestMachineTransitionTable(t *testing.T) {
	states := []UnitState{Unconfirmed, AwaitingAnswer, AnswerStarted, Provided, QualityReview, RefundApproved, Expired, CanceledBeforeStart, Unfulfilled, Refunded}
	allowed := map[[2]UnitState]bool{}
	for _, e := range [][2]UnitState{
		{Unconfirmed, AwaitingAnswer}, {Unconfirmed, Expired}, {Unconfirmed, CanceledBeforeStart}, {Unconfirmed, Unfulfilled},
		{AwaitingAnswer, AnswerStarted}, {AwaitingAnswer, CanceledBeforeStart}, {AwaitingAnswer, Unfulfilled},
		{AnswerStarted, Provided}, {AnswerStarted, Unfulfilled},
		{Provided, QualityReview}, {Provided, RefundApproved}, {Provided, Provided},
		{QualityReview, RefundApproved}, {QualityReview, Provided},
		{RefundApproved, Refunded}, {CanceledBeforeStart, RefundApproved}, {Unfulfilled, RefundApproved},
	} {
		allowed[e] = true
	}
	for _, from := range states {
		for _, to := range states {
			u := Unit{ID: "u", OrderID: "o", State: from}
			_, _, err := u.Transition(to, rec("r", ActorCoach, t0))
			if allowed[[2]UnitState{from, to}] && err != nil {
				t.Errorf("%s->%s should be allowed: %v", from, to, err)
			}
			if !allowed[[2]UnitState{from, to}] && err == nil {
				t.Errorf("%s->%s should be rejected", from, to)
			}
		}
	}
	// Terminal units never move.
	u := Unit{ID: "u", OrderID: "o", State: Expired, Terminal: true}
	if _, _, err := u.Transition(RefundApproved, rec("r", ActorSystem, t0)); err == nil {
		t.Fatal("terminal transition allowed")
	}
	// Answer start requires the coach's explicit action.
	u = Unit{ID: "u", OrderID: "o", State: AwaitingAnswer}
	if _, _, err := u.Transition(AnswerStarted, rec("r", ActorUser, t0)); err == nil {
		t.Fatal("non-coach answer start allowed")
	}
	// Quarantine blocks sharing until released.
	if !Quarantined.BlocksSharing() || QuarantineReleased.BlocksSharing() {
		t.Fatal("quarantine sharing gate wrong")
	}
}

// Test item 2: declaration past 240h auto-cancels with full refund.
func TestMachineDeclarationExpiry(t *testing.T) {
	o := PremiumOrder{ID: "o", State: OrderUndeclared, PaidAt: t0}
	out, err := o.DeclarationOutcomeAt(t0.Add(240*time.Hour), 0)
	if err != nil || out.Cancel {
		t.Fatalf("exact 240h must still be in time: %+v %v", out, err)
	}
	out, err = o.DeclarationOutcomeAt(t0.Add(240*time.Hour+time.Second), 0)
	if err != nil || !out.Cancel || !out.FullRefund || out.SummaryDuty {
		t.Fatalf("past 240h must cancel with full refund, no summary duty: %+v %v", out, err)
	}
	// Operator pause extends the deadline.
	out, _ = o.DeclarationOutcomeAt(t0.Add(250*time.Hour), 20*time.Hour)
	if out.Cancel {
		t.Fatal("pause-extended declaration canceled early")
	}
	// Declaration shape: 1-5 groups, 1-5 videos in total (本体 #1882).
	for _, good := range [][]GroupDeclaration{{{"a", 1}}, {{"a", 5}}, {{"a", 3}, {"b", 2}}} {
		if err := Declare(good); err != nil {
			t.Fatalf("good declaration rejected: %+v %v", good, err)
		}
	}
	for _, bad := range [][]GroupDeclaration{{}, {{"a", 0}}, {{"a", 6}}, {{"a", 3}, {"b", 3}},
		{{"a", 1}, {"b", 1}, {"c", 1}, {"d", 1}, {"e", 1}, {"f", 1}}} {
		if err := Declare(bad); err == nil {
			t.Fatalf("bad declaration accepted: %+v", bad)
		}
	}
	// Submission expiry at 720h, exact deadline in time, no US refund implied.
	exp, _ := SubmissionExpired(t0, t0.Add(720*time.Hour), 0)
	if exp {
		t.Fatal("exact 720h expired")
	}
	exp, _ = SubmissionExpired(t0, t0.Add(720*time.Hour+time.Second), 0)
	if !exp {
		t.Fatal("past 720h not expired")
	}
}

// Test item 3: summary truth table, zero-provided branches.
func TestMachineSummaryTruthTable(t *testing.T) {
	mk := func(state UnitState) Unit {
		return Unit{ID: "u", OrderID: "o", State: state, FinalizedAt: t0}
	}
	cases := []struct {
		groups   []Unit
		provided []bool
		want     SummaryOutcome
	}{
		{[]Unit{mk(Provided), mk(Expired)}, []bool{true, false}, SummaryProvide},
		{[]Unit{mk(CanceledBeforeStart), mk(CanceledBeforeStart)}, []bool{false, false}, SummaryCanceled},
		{[]Unit{mk(Expired), mk(Expired)}, []bool{false, false}, SummaryExpired},
		{[]Unit{mk(CanceledBeforeStart), mk(Expired)}, []bool{false, false}, SummaryUnfulfilled},
		{[]Unit{mk(CanceledBeforeStart), mk(Unfulfilled)}, []bool{false, false}, SummaryUnfulfilled},
		// Quality-refunded before decision: history but not provided.
		{[]Unit{mk(Provided), mk(Expired)}, []bool{false, false}, SummaryUnfulfilled},
		{[]Unit{{ID: "u", OrderID: "o", State: AwaitingAnswer}}, []bool{false}, SummaryNotYet},
	}
	for i, c := range cases {
		if got := SummaryDecision(c.groups, c.provided); got != c.want {
			t.Errorf("case %d: got %s want %s", i, got, c.want)
		}
	}
	start := SummaryStartAt(t0, t0.Add(time.Hour), t0.Add(2*time.Hour))
	if !start.Equal(t0.Add(2 * time.Hour)) {
		t.Fatal("summary start must be latest of the three instants")
	}
	// Sequential submission.
	groups := []Unit{
		{ID: "1", OrderID: "o", State: Provided, FinalizedAt: t0},
		{ID: "2", OrderID: "o", State: Unconfirmed},
		{ID: "3", OrderID: "o", State: Unconfirmed},
	}
	if !SequentialSubmission(groups, 1) || SequentialSubmission(groups, 2) {
		t.Fatal("sequential submission gate wrong")
	}
}

// Test item 4: simultaneous 3, rolling 168h/7, same user-coach 1.
func TestMachineCapacity(t *testing.T) {
	now := t0.Add(200 * time.Hour)
	rolling := make([]time.Time, 7)
	for i := range rolling {
		rolling[i] = now.Add(-time.Duration(i) * time.Hour)
	}
	s := CapacitySnapshot{SimultaneousActive: 2, RollingAccepted: rolling}
	if s.Admit(CapacityRequest{Now: now}) {
		t.Fatal("rolling cap 7 not enforced")
	}
	s.RollingAccepted = rolling[:6]
	if !s.Admit(CapacityRequest{Now: now}) {
		t.Fatal("under caps should admit")
	}
	s.SimultaneousActive = 3
	if s.Admit(CapacityRequest{Now: now}) {
		t.Fatal("simultaneous cap 3 not enforced")
	}
	// Summary start ignores rolling/same-user but takes a simultaneous slot.
	s.SameUserCoachActive = 1
	s.RollingAccepted = rolling
	if s.Admit(CapacityRequest{Summary: true, Now: now}) {
		t.Fatal("summary must still respect simultaneous cap")
	}
	s.SimultaneousActive = 2
	if !s.Admit(CapacityRequest{Summary: true, Now: now}) {
		t.Fatal("summary should ignore rolling/same-user gates")
	}
	if s.Admit(CapacityRequest{Now: now}) {
		t.Fatal("same user-coach cap 1 not enforced")
	}
	// Reservation counts for 30 minutes, then frees.
	s = CapacitySnapshot{SimultaneousActive: 2, ActiveReservations: []time.Time{now.Add(-29 * time.Minute)}}
	if s.Admit(CapacityRequest{Now: now}) {
		t.Fatal("active reservation must count as consumed")
	}
	s.ActiveReservations = []time.Time{now.Add(-30 * time.Minute)}
	if !s.Admit(CapacityRequest{Now: now}) {
		t.Fatal("expired reservation must free the slot")
	}
	// Premium caps.
	s = CapacitySnapshot{PremiumUnfinished: 10}
	if s.Admit(CapacityRequest{PremiumSale: true, Now: now}) {
		t.Fatal("premium unfinished cap 10 not enforced")
	}
	s = CapacitySnapshot{AllCoachPremium: 35}
	if s.Admit(CapacityRequest{PremiumSale: true, Now: now}) {
		t.Fatal("all-coach premium cap 35 not enforced")
	}
	// Rolling window boundary: exactly 168h old has left.
	if RollingCount([]time.Time{now.Add(-168 * time.Hour)}, now) != 0 {
		t.Fatal("rolling boundary wrong")
	}
}

// Test item 5: stop clock only for operator causes; 720h cap -> choice period.
func TestMachineStopClock(t *testing.T) {
	pause := func(id string, reason PauseReason, action PauseAction, at time.Time) PauseEvent {
		return PauseEvent{Record: rec(id, ActorSystem, at), IntervalID: "i1", OrderID: "o", Reason: reason, Action: action, EffectiveAt: at, PreventsSubmission: true}
	}
	events := []PauseEvent{
		pause("a", CapacityFull, PauseStart, t0),
		pause("b", CapacityFull, PauseEnd, t0.Add(800*time.Hour)),
	}
	d, err := StopClock(t0, t0.Add(800*time.Hour), events, "o")
	if err != nil || !d.ChoicePeriod || !d.DefaultRefund {
		t.Fatalf("720h pause cap must enter choice period: %+v %v", d, err)
	}
	// Overlapping operator pauses count as union, not sum.
	events = []PauseEvent{
		pause("a", CapacityFull, PauseStart, t0),
		{Record: rec("c", ActorSystem, t0), IntervalID: "i2", OrderID: "o", Reason: PlatformIncident, Action: PauseStart, EffectiveAt: t0, PreventsSubmission: true},
		pause("b", CapacityFull, PauseEnd, t0.Add(10*time.Hour)),
		{Record: rec("d", ActorSystem, t0.Add(10*time.Hour)), IntervalID: "i2", OrderID: "o", Reason: PlatformIncident, Action: PauseEnd, EffectiveAt: t0.Add(10 * time.Hour), PreventsSubmission: true},
	}
	d, err = StopClock(t0, t0.Add(10*time.Hour), events, "o")
	if err != nil || d.PausedTotal != 10*time.Hour || d.ChoicePeriod {
		t.Fatalf("union pause wrong: %+v %v", d, err)
	}
	// Answer clock pause cap 72h.
	exp, _ := AnswerClockExpired(t0, t0.Add(10*time.Hour), 73*time.Hour)
	if !exp {
		t.Fatal("answer pause over 72h must be unfulfilled")
	}
}

// Test item 6: clarification pauses 48h clock, resumes at reply or 72h.
func TestMachineClarification(t *testing.T) {
	c := Clarification{AskedAt: t0.Add(10 * time.Hour), Used: true}
	if _, paused := c.PauseUntil(t0.Add(82 * time.Hour)); !paused {
		t.Fatal("exact 72h must still be waiting")
	}
	if _, paused := c.PauseUntil(t0.Add(82*time.Hour + time.Second)); paused {
		t.Fatal("past 72h must resume")
	}
	// Asked at +10h, now +82h: 72h paused, elapsed 10h, remaining 38h.
	rem, err := AnswerRemaining(t0, t0.Add(82*time.Hour), c)
	if err != nil || rem != 38*time.Hour {
		t.Fatalf("remaining after 72h resume: %v %v", rem, err)
	}
	// Reply at +20h resumes then; at +30h elapsed is 20h, remaining 28h.
	c.RepliedAt = t0.Add(20 * time.Hour)
	rem, err = AnswerRemaining(t0, t0.Add(30*time.Hour), c)
	if err != nil || rem != 28*time.Hour {
		t.Fatalf("remaining after reply resume: %v %v", rem, err)
	}
}

// Test item 7: exact-deadline-is-in-time across all deadlines.
func TestMachineDeadlineBoundaries(t *testing.T) {
	for _, allowance := range []time.Duration{DeclarationAllowance, SubmissionAllowance, AnswerAllowance, ChoiceAllowance} {
		if !WithinDeadline(allowance, allowance) || WithinDeadline(allowance+time.Second, allowance) {
			t.Fatalf("boundary wrong for %v", allowance)
		}
	}
	u := Unit{ID: "u", OrderID: "o", State: Provided, ProvidedAt: t0, QualityDeadline: t0.Add(14 * 24 * time.Hour)}
	if !u.QualityClaimTimely(t0.Add(14*24*time.Hour)) || u.QualityClaimTimely(t0.Add(14*24*time.Hour+time.Second)) {
		t.Fatal("quality claim boundary wrong")
	}
	exp, _ := AnswerClockExpired(t0, t0.Add(48*time.Hour), 0)
	if exp {
		t.Fatal("exact 48h must be in time")
	}
	exp, _ = AnswerClockExpired(t0, t0.Add(48*time.Hour+time.Second), 0)
	if !exp {
		t.Fatal("past 48h must expire")
	}
}
