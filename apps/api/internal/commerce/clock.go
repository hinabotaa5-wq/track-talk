package commerce

import (
	"sort"
	"time"
)

type PauseReason string

const (
	CapacityFull        PauseReason = "capacity_full"
	PlatformIncident    PauseReason = "platform_incident"
	TranslationIncident PauseReason = "translation_incident"
	HealthMasking       PauseReason = "health_masking"
	Tier1Stop           PauseReason = "tier1_stop"
)

func (r PauseReason) valid() bool {
	switch r {
	case CapacityFull, PlatformIncident, TranslationIncident, HealthMasking, Tier1Stop:
		return true
	}
	return false
}

type PauseAction string

const (
	PauseStart PauseAction = "start"
	PauseEnd   PauseAction = "end"
)

// PauseEvent records an operational stop, not user delay or ordinary coach
// workload. Each affected unit has its own interval ID; UnitID empty means the
// entire order. Notification instants may be appended later by the adapter.
// EffectiveAt may precede Record.At only with operator evidence. Intervals
// otherwise begin/end at the server's detection/resolution record instant.
type PauseEvent struct {
	Record             Record      `json:"record"`
	IntervalID         string      `json:"interval_id"`
	OrderID            string      `json:"order_id"`
	UnitID             string      `json:"unit_id,omitempty"`
	Reason             PauseReason `json:"reason"`
	Action             PauseAction `json:"action"`
	EffectiveAt        time.Time   `json:"effective_at"`
	EvidenceID         string      `json:"evidence_id,omitempty"`
	UserNotifiedAt     time.Time   `json:"user_notified_at,omitempty"`
	PreventsSubmission bool        `json:"prevents_submission"`
}

func (e PauseEvent) valid() bool {
	return e.Record.Validate() == nil && e.IntervalID != "" && e.OrderID != "" && e.Reason.valid() &&
		!e.EffectiveAt.IsZero() && !e.EffectiveAt.After(e.Record.At) &&
		(e.EffectiveAt.Equal(e.Record.At) || (e.Record.ActorKind == ActorOperator && e.EvidenceID != "")) &&
		(e.UserNotifiedAt.IsZero() || !e.UserNotifiedAt.Before(e.Record.At)) &&
		(e.Action == PauseStart || e.Action == PauseEnd)
}

type Clock string

const (
	DeclarationClock  Clock = "declaration_240h"
	SubmissionClock   Clock = "submission_720h"
	AnswerClock       Clock = "answer_48h"
	QualityClaimClock Clock = "quality_claim_14d"
	CouponExpiryClock Clock = "coupon_expiry"
)

func (c Clock) valid() bool {
	return c == DeclarationClock || c == SubmissionClock || c == AnswerClock || c == QualityClaimClock || c == CouponExpiryClock
}

func affects(e PauseEvent, c Clock) bool {
	switch c {
	case DeclarationClock, SubmissionClock:
		return e.PreventsSubmission || e.Reason == Tier1Stop
	case AnswerClock, QualityClaimClock:
		return true
	case CouponExpiryClock:
		return e.Reason == Tier1Stop
	}
	return false
}

type pauseInterval struct {
	start PauseEvent
	end   *PauseEvent
}
type timeInterval struct{ start, end time.Time }

// PausedDuration validates/replays append-only start/end events and clips their
// union to [from, until]. Open intervals stop at until. Overlaps across reasons
// or affected units count once. unitID empty requests the order-wide union.
// Persisted events must be in recording order. A repeated identical event is
// harmless; a reused key, changed scope or unmatched end is an error.
func PausedDuration(events []PauseEvent, orderID, unitID string, clock Clock, from, until time.Time) (time.Duration, error) {
	if orderID == "" || !clock.valid() || from.IsZero() || until.Before(from) {
		return 0, ErrContract
	}
	intervals := map[string]pauseInterval{}
	keys := map[string]PauseEvent{}
	ids := map[string]bool{}
	for _, e := range events {
		if !e.valid() {
			return 0, ErrContract
		}
		if old, ok := keys[e.Record.IdempotencyKey]; ok {
			if old == e {
				continue
			}
			return 0, ErrConflict
		}
		if ids[e.Record.ID] {
			return 0, ErrConflict
		}
		keys[e.Record.IdempotencyKey] = e
		ids[e.Record.ID] = true
		interval, exists := intervals[e.IntervalID]
		if e.Action == PauseStart {
			if exists {
				return 0, ErrConflict
			}
			intervals[e.IntervalID] = pauseInterval{start: e}
		} else {
			if !exists || interval.end != nil || e.OrderID != interval.start.OrderID ||
				e.UnitID != interval.start.UnitID || e.Reason != interval.start.Reason ||
				e.PreventsSubmission != interval.start.PreventsSubmission ||
				e.Record.At.Before(interval.start.Record.At) || e.EffectiveAt.Before(interval.start.EffectiveAt) {
				return 0, ErrConflict
			}
			interval.end = &e
			intervals[e.IntervalID] = interval
		}
	}
	var spans []timeInterval
	for _, interval := range intervals {
		e := interval.start
		if e.OrderID != orderID || (unitID != "" && e.UnitID != "" && e.UnitID != unitID) || !affects(e, clock) {
			continue
		}
		start, end := e.EffectiveAt, until
		if interval.end != nil {
			end = interval.end.EffectiveAt
		}
		if start.Before(from) {
			start = from
		}
		if end.After(until) {
			end = until
		}
		if start.Before(end) {
			spans = append(spans, timeInterval{start, end})
		}
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].start.Before(spans[j].start) })
	var total time.Duration
	var end time.Time
	for _, span := range spans {
		start := span.start
		if start.Before(end) {
			start = end
		}
		if span.end.After(start) {
			total += span.end.Sub(start)
		}
		if span.end.After(end) {
			end = span.end
		}
	}
	return total, nil
}

// Elapsed excludes the union, not a sum per stop cause. Deadlines use real time
// (including across DST); the exact deadline remains within the allowed period.
func Elapsed(from, until time.Time, paused time.Duration) (time.Duration, error) {
	if from.IsZero() || until.Before(from) || paused < 0 || paused > until.Sub(from) {
		return 0, ErrContract
	}
	return until.Sub(from) - paused, nil
}

func WithinDeadline(elapsed, allowance time.Duration) bool {
	return elapsed >= 0 && allowance >= 0 && elapsed <= allowance
}

const (
	DeclarationAllowance = 240 * time.Hour
	SubmissionAllowance  = 720 * time.Hour
	AnswerAllowance      = 48 * time.Hour
	SubmissionPauseCap   = 720 * time.Hour
	AnswerPauseCap       = 72 * time.Hour
	ChoiceAllowance      = 14 * 24 * time.Hour
)
