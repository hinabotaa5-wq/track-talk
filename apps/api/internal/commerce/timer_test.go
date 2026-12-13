package commerce

import (
	"testing"
	"time"
)

func TestDueUnitTransitionExactDeadlines(t *testing.T) {
	submitted := t0
	u := Unit{ID: "u", OrderID: "o", Kind: UnitSingle, State: AwaitingAnswer, SubmittedAt: submitted}
	if _, due, err := DueUnitTransition(u, time.Time{}, submitted.Add(AnswerAllowance), nil); err != nil || due {
		t.Fatalf("exact 48h must still be in time: due=%v err=%v", due, err)
	}
	action, due, err := DueUnitTransition(u, time.Time{}, submitted.Add(AnswerAllowance+time.Second), nil)
	if err != nil || !due || action.To != Unfulfilled {
		t.Fatalf("past 48h must be unfulfilled: %+v due=%v err=%v", action, due, err)
	}
	// Operator pause is excluded from the allowance.
	paused := map[Clock]time.Duration{AnswerClock: 10 * time.Hour}
	if _, due, err := DueUnitTransition(u, time.Time{}, submitted.Add(AnswerAllowance+9*time.Hour), paused); err != nil || due {
		t.Fatalf("pause-extended answer clock expired early: due=%v err=%v", due, err)
	}
	// Unsubmitted premium group: exact 720h in time, past it expired.
	g := Unit{ID: "g", OrderID: "o", Kind: UnitGroup, State: Unconfirmed}
	if _, due, _ := DueUnitTransition(g, t0, t0.Add(SubmissionAllowance), nil); due {
		t.Fatal("exact 720h must still be in time")
	}
	action, due, err = DueUnitTransition(g, t0, t0.Add(SubmissionAllowance+time.Second), nil)
	if err != nil || !due || action.To != Expired {
		t.Fatalf("past 720h must expire: %+v due=%v err=%v", action, due, err)
	}
	// Quality deadline: exact instant still claimable, after it terminal attaches.
	p := Unit{ID: "p", OrderID: "o", Kind: UnitSingle, State: Provided,
		ProvidedAt: t0, QualityDeadline: t0.Add(14 * 24 * time.Hour)}
	if _, due, _ := DueUnitTransition(p, time.Time{}, p.QualityDeadline, nil); due {
		t.Fatal("exact quality deadline must still be claimable")
	}
	action, due, err = DueUnitTransition(p, time.Time{}, p.QualityDeadline.Add(time.Second), nil)
	if err != nil || !due || action.To != Provided {
		t.Fatalf("past quality deadline must attach terminal: %+v due=%v err=%v", action, due, err)
	}
}

func TestDueUnitTransitionAcrossDST(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip(err)
	}
	// Spring forward 2026-03-08: wall clock jumps 02:00 -> 03:00.
	submitted := time.Date(2026, 3, 7, 12, 0, 0, 0, ny)
	u := Unit{ID: "u", OrderID: "o", Kind: UnitSingle, State: AwaitingAnswer, SubmittedAt: submitted}
	// 48h of real time ends 2026-03-09 13:00 EDT, not 12:00 wall time.
	if _, due, err := DueUnitTransition(u, time.Time{}, time.Date(2026, 3, 9, 12, 30, 0, 0, ny), nil); err != nil || due {
		t.Fatalf("DST wall-clock expiry fired early: due=%v err=%v", due, err)
	}
	if _, due, err := DueUnitTransition(u, time.Time{}, time.Date(2026, 3, 9, 13, 0, 1, 0, ny), nil); err != nil || !due {
		t.Fatalf("past real 48h across DST must expire: due=%v err=%v", due, err)
	}
}

func TestDueOrderCancelPauseExcluded(t *testing.T) {
	o := PremiumOrder{ID: "o", State: OrderUndeclared, PaidAt: t0}
	if due, err := DueOrderCancel(o, t0.Add(DeclarationAllowance), 0); err != nil || due {
		t.Fatalf("exact 240h must still be in time: due=%v err=%v", due, err)
	}
	if due, err := DueOrderCancel(o, t0.Add(DeclarationAllowance+20*time.Hour), 21*time.Hour); err != nil || due {
		t.Fatalf("operator pause must extend declaration: due=%v err=%v", due, err)
	}
	if due, err := DueOrderCancel(o, t0.Add(DeclarationAllowance+time.Second), 0); err != nil || !due {
		t.Fatalf("past 240h must auto-cancel: due=%v err=%v", due, err)
	}
}
