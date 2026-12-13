package commerce

import "time"

// Validate reports whether a pause event may be persisted. It is the exported
// form of the replay validation PausedDuration applies to stored events.
func (e PauseEvent) Validate() error {
	if !e.valid() {
		return ErrContract
	}
	return nil
}

// TimerAction is one automatic transition the tick adapter must apply. The
// adapter persists it through the same atomic transition path as manual
// events, with a deterministic idempotency key, so a repeated tick is a no-op.
type TimerAction struct {
	UnitID string
	To     UnitState
	Reason string
}

// DueUnitTransition decides the automatic transition for one unit at now.
// paused holds the operator-stop duration already excluded per clock; the
// caller computes it from persisted pause events with PausedDuration, so
// operator stops never consume the user's or coach's allowance. Deadlines
// use real elapsed time (DST-safe) and the exact deadline is still in time.
func DueUnitTransition(u Unit, paidAt, now time.Time, paused map[Clock]time.Duration) (TimerAction, bool, error) {
	if u.ID == "" || u.OrderID == "" || now.IsZero() {
		return TimerAction{}, false, ErrContract
	}
	if u.Terminal {
		return TimerAction{}, false, nil
	}
	switch u.State {
	case Unconfirmed:
		// Unsubmitted premium group past the 720h submission deadline expires.
		if u.Kind != UnitGroup || paidAt.IsZero() {
			return TimerAction{}, false, nil
		}
		expired, err := SubmissionExpired(paidAt, now, paused[SubmissionClock])
		if err != nil || !expired {
			return TimerAction{}, false, err
		}
		return TimerAction{UnitID: u.ID, To: Expired, Reason: "submission_deadline"}, true, nil
	case AwaitingAnswer, AnswerStarted:
		if u.SubmittedAt.IsZero() {
			return TimerAction{}, false, nil
		}
		expired, err := AnswerClockExpired(u.SubmittedAt, now, paused[AnswerClock])
		if err != nil || !expired {
			return TimerAction{}, false, err
		}
		return TimerAction{UnitID: u.ID, To: Unfulfilled, Reason: "answer_deadline"}, true, nil
	case Provided:
		// Quality-period expiry attaches the terminal attribute only; a claim
		// at the exact deadline is still timely.
		if IsTerminal(u.State, u.QualityDeadline, now) {
			return TimerAction{UnitID: u.ID, To: Provided, Reason: "quality_deadline"}, true, nil
		}
	}
	return TimerAction{}, false, nil
}

// DueOrderCancel reports whether an undeclared premium order past the 240h
// declaration deadline (pause-extended, exact deadline still in time) must
// auto-cancel into canceled_awaiting_refund with a full refund.
func DueOrderCancel(o PremiumOrder, now time.Time, paused time.Duration) (bool, error) {
	out, err := o.DeclarationOutcomeAt(now, paused)
	if err != nil {
		return false, err
	}
	return out.Cancel && out.FullRefund && !out.SummaryDuty, nil
}
