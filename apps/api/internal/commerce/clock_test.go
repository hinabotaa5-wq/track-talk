package commerce

import (
	"testing"
	"time"
)

func pause(id, interval string, action PauseAction, reason PauseReason, hour int) PauseEvent {
	at := epoch.Add(time.Duration(hour) * time.Hour)
	return PauseEvent{Record: record(id, at), IntervalID: interval, OrderID: "order", UnitID: "group", Reason: reason, Action: action, EffectiveAt: at, PreventsSubmission: true}
}

func TestPauseEventsUnionAndResume(t *testing.T) {
	// Capacity [1,5], incident [3,7], masking [8,open]: 6+2 hours.
	events := []PauseEvent{
		pause("a-start", "a", PauseStart, CapacityFull, 1),
		pause("b-start", "b", PauseStart, PlatformIncident, 3),
		pause("a-end", "a", PauseEnd, CapacityFull, 5),
		pause("b-end", "b", PauseEnd, PlatformIncident, 7),
		pause("c-start", "c", PauseStart, HealthMasking, 8),
	}
	events = append(events, events[0], events[2])
	until := epoch.Add(10 * time.Hour)
	paused, err := PausedDuration(events, "order", "group", SubmissionClock, epoch, until)
	if err != nil || paused != 8*time.Hour {
		t.Fatal(paused, err)
	}
	elapsed, err := Elapsed(epoch, until, paused)
	if err != nil || elapsed != 2*time.Hour {
		t.Fatal(elapsed, err)
	}
	clipped, err := PausedDuration(events, "order", "group", SubmissionClock, epoch.Add(4*time.Hour), epoch.Add(6*time.Hour))
	if err != nil || clipped != 2*time.Hour {
		t.Fatal("clipping", clipped, err)
	}
	ended := append(events, pause("c-end", "c", PauseEnd, HealthMasking, 9))
	paused, err = PausedDuration(ended, "order", "group", SubmissionClock, epoch, until)
	if err != nil || paused != 7*time.Hour {
		t.Fatal("resume", paused, err)
	}
	for _, scope := range [][2]string{{"other-order", "group"}, {"order", "other-group"}} {
		got, err := PausedDuration(events, scope[0], scope[1], AnswerClock, epoch, until)
		if err != nil || got != 0 {
			t.Fatal("scope leaked", got, err)
		}
	}
}

func TestPauseOrderUnionAndClockApplicability(t *testing.T) {
	events := []PauseEvent{
		pause("a", "a", PauseStart, PlatformIncident, 1),
		pause("b", "b", PauseStart, Tier1Stop, 2),
	}
	events[0].PreventsSubmission = false
	events[1].UnitID = "" // entire order includes all affected units
	until := epoch.Add(4 * time.Hour)
	for clock, want := range map[Clock]time.Duration{
		DeclarationClock: 2 * time.Hour, SubmissionClock: 2 * time.Hour, AnswerClock: 3 * time.Hour,
		QualityClaimClock: 3 * time.Hour, CouponExpiryClock: 2 * time.Hour,
	} {
		got, err := PausedDuration(events, "order", "group", clock, epoch, until)
		if err != nil || got != want {
			t.Fatalf("%s: %s %v", clock, got, err)
		}
	}
	got, err := PausedDuration(events, "order", "another-group", AnswerClock, epoch, until)
	if err != nil || got != 2*time.Hour {
		t.Fatal("order-wide pause missing", got, err)
	}
	events[1].UnitID = "another-group"
	got, err = PausedDuration(events, "order", "", AnswerClock, epoch, until)
	if err != nil || got != 3*time.Hour {
		t.Fatal("order-wide union double counted", got, err)
	}
}

func TestPauseInvalidEventsAndRetrospectiveEvidence(t *testing.T) {
	start := pause("start", "a", PauseStart, TranslationIncident, 1)
	end := pause("end", "a", PauseEnd, TranslationIncident, 2)
	for name, mutate := range map[string]func(*PauseEvent){
		"changed-key-payload": func(e *PauseEvent) { e.Record.IdempotencyKey = start.Record.IdempotencyKey },
		"duplicate-id":        func(e *PauseEvent) { e.Record.ID = start.Record.ID },
		"wrong-order":         func(e *PauseEvent) { e.OrderID = "other" },
		"wrong-unit":          func(e *PauseEvent) { e.UnitID = "other" },
		"wrong-reason":        func(e *PauseEvent) { e.Reason = CapacityFull },
		"wrong-applicability": func(e *PauseEvent) { e.PreventsSubmission = false },
		"earlier-end":         func(e *PauseEvent) { e.Record.At = epoch; e.EffectiveAt = epoch },
		"future-effective":    func(e *PauseEvent) { e.EffectiveAt = e.Record.At.Add(time.Second) },
		"no-evidence":         func(e *PauseEvent) { e.EffectiveAt = e.Record.At.Add(-time.Second) },
		"bad-reason":          func(e *PauseEvent) { e.Reason = "coach_busy" },
		"bad-action":          func(e *PauseEvent) { e.Action = "unknown" },
		"bad-record":          func(e *PauseEvent) { e.Record.ActorKind = "unknown" },
		"missing-interval":    func(e *PauseEvent) { e.IntervalID = "" },
		"bad-notification":    func(e *PauseEvent) { e.UserNotifiedAt = epoch },
	} {
		t.Run(name, func(t *testing.T) {
			bad := end
			mutate(&bad)
			if _, err := PausedDuration([]PauseEvent{start, bad}, "order", "group", AnswerClock, epoch, epoch.Add(4*time.Hour)); err == nil {
				t.Fatal("invalid pause accepted")
			}
		})
	}
	for _, events := range [][]PauseEvent{{end}, {start, pause("second-start", "a", PauseStart, TranslationIncident, 2)}, {start, end, pause("second-end", "a", PauseEnd, TranslationIncident, 3)}} {
		if _, err := PausedDuration(events, "order", "group", AnswerClock, epoch, epoch.Add(4*time.Hour)); err == nil {
			t.Fatal("unpaired or repeated interval accepted")
		}
	}
	retro := start
	retro.Record.ActorKind, retro.EvidenceID, retro.EffectiveAt = ActorOperator, "evidence", epoch
	if got, err := PausedDuration([]PauseEvent{retro, end}, "order", "group", AnswerClock, epoch, epoch.Add(4*time.Hour)); err != nil || got != 2*time.Hour {
		t.Fatal("evidenced correction", got, err)
	}
	retro.Record.ActorKind = ActorCoach
	if _, err := PausedDuration([]PauseEvent{retro}, "order", "group", AnswerClock, epoch, epoch.Add(4*time.Hour)); err == nil {
		t.Fatal("non-operator retroactive recognition accepted")
	}
}

func TestRealTimeDeadlineBoundaries(t *testing.T) {
	for _, allowance := range []time.Duration{48 * time.Hour, 72 * time.Hour, 240 * time.Hour, 720 * time.Hour, 14 * 24 * time.Hour} {
		if !WithinDeadline(allowance, allowance) || WithinDeadline(allowance+time.Second, allowance) {
			t.Fatal("deadline equality", allowance)
		}
	}
	if WithinDeadline(-time.Second, time.Hour) || WithinDeadline(time.Hour, -time.Hour) {
		t.Fatal("negative deadline accepted")
	}
	// US DST spring-forward: 01:00-05:00 to 04:00-04:00 is two real hours.
	from, err := time.Parse(time.RFC3339, "2026-03-08T01:00:00-05:00")
	if err != nil {
		t.Fatal(err)
	}
	until, err := time.Parse(time.RFC3339, "2026-03-08T04:00:00-04:00")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Elapsed(from, until, 0); err != nil || got != 2*time.Hour {
		t.Fatal("DST", got, err)
	}
	for _, paused := range []time.Duration{-1, 3 * time.Hour} {
		if _, err := Elapsed(from, until, paused); err == nil {
			t.Fatal("invalid elapsed accepted")
		}
	}
	if _, err := Elapsed(until, from, 0); err == nil {
		t.Fatal("reversed range accepted")
	}
	if _, err := PausedDuration(nil, "order", "group", "unknown", epoch, epoch); err == nil {
		t.Fatal("unknown clock accepted")
	}
	if _, err := PausedDuration(nil, "order", "group", AnswerClock, epoch, epoch.Add(-time.Second)); err == nil {
		t.Fatal("reversed pause range accepted")
	}
}
