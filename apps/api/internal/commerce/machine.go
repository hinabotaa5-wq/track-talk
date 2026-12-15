package commerce

import "time"

// CM-03 state machine (issue #1684, canonical §4). Pure domain logic on top of
// the CM-00 contracts: adapters persist Unit/Order snapshots and the append-only
// transition records atomically. No storage or HTTP side effects here.

// Sub-states evolve independently of the unit state (§4.3).
type FulfillmentState string

const (
	FulfillmentPending  FulfillmentState = "pending"
	FulfillmentProvided FulfillmentState = "provided"
	FulfillmentFailed   FulfillmentState = "failed"
	FulfillmentExpired  FulfillmentState = "expired"
	FulfillmentCanceled FulfillmentState = "canceled"
)

type QualityState string

const (
	QualityNone     QualityState = "none"
	QualityClaimed  QualityState = "claimed"
	QualityUpheld   QualityState = "upheld"
	QualityRejected QualityState = "rejected"
)

type RefundState string

const (
	RefundNone          RefundState = "none"
	RefundApprovedState RefundState = "approved_awaiting_execution"
	RefundDone          RefundState = "refunded"
)

type RewardState string

const (
	RewardNone     RewardState = "none"
	RewardAccrued  RewardState = "accrued"
	RewardReversed RewardState = "reversed"
)

// QuarantineState is the upload quarantine sub-state (§3-6, §4 scope):
// freshly uploaded material is not passed to coach, translation or analytics
// until released.
type QuarantineState string

const (
	QuarantineNone     QuarantineState = "none"
	Quarantined        QuarantineState = "quarantined"
	QuarantineReleased QuarantineState = "released"
)

func (q QuarantineState) BlocksSharing() bool { return q == Quarantined }

type UnitKind string

const (
	UnitSingle  UnitKind = "single"
	UnitGroup   UnitKind = "group"
	UnitSummary UnitKind = "summary"
)

type Unit struct {
	ID              string
	OrderID         string
	Kind            UnitKind
	State           UnitState
	Terminal        bool
	Fulfillment     FulfillmentState
	Quality         QualityState
	Refund          RefundState
	Reward          RewardState
	Quarantine      QuarantineState
	SubmittedAt     time.Time
	AnswerStartedAt time.Time
	ProvidedAt      time.Time
	QualityDeadline time.Time
	FinalizedAt     time.Time
}

// Transition applies one structural edge from the §4.3 table. Edges not in the
// table, and any move out of a terminal unit, are rejected. The returned
// record is append-only; corrections append a reversing record, never delete.
func (u Unit) Transition(to UnitState, rec Record) (Unit, UnitTransition, error) {
	if u.ID == "" || u.OrderID == "" || rec.Validate() != nil {
		return u, UnitTransition{}, ErrContract
	}
	if !CanTransitionUnit(u.State, to, u.Terminal) {
		return u, UnitTransition{}, ErrConflict
	}
	tr := UnitTransition{Record: rec, OrderID: u.OrderID, UnitID: u.ID, From: u.State, To: to, TerminalBefore: u.Terminal}
	if err := tr.Validate(); err != nil {
		return u, UnitTransition{}, err
	}
	u.State = to
	switch to {
	case AwaitingAnswer:
		if u.SubmittedAt.IsZero() {
			u.SubmittedAt = rec.At
		}
	case AnswerStarted:
		// Only the coach's explicit start action counts; viewing does not.
		if rec.ActorKind != ActorCoach {
			return u, UnitTransition{}, ErrContract
		}
		u.AnswerStartedAt = rec.At
	case Provided:
		if u.ProvidedAt.IsZero() {
			u.ProvidedAt = rec.At
			u.QualityDeadline = rec.At.Add(14 * 24 * time.Hour)
		}
		u.Fulfillment = FulfillmentProvided
		if u.Quality == QualityClaimed {
			u.Quality = QualityRejected
		}
		u.Terminal = IsTerminal(u.State, u.QualityDeadline, rec.At)
	case QualityReview:
		u.Quality = QualityClaimed
	case RefundApproved:
		u.Refund = RefundApprovedState
		if u.Quality == QualityClaimed {
			u.Quality = QualityUpheld
		}
	case Refunded:
		u.Refund = RefundDone
		u.Terminal = true
	case Expired:
		u.Fulfillment = FulfillmentExpired
		u.Terminal = true
	case CanceledBeforeStart:
		u.Fulfillment = FulfillmentCanceled
	case Unfulfilled:
		u.Fulfillment = FulfillmentFailed
	}
	u.FinalizedAt = FixGroupFinalizedAt(u.FinalizedAt, to, rec.At)
	return u, tr, nil
}

// QualityClaimTimely: a claim at the exact 14-day deadline is still timely.
func (u Unit) QualityClaimTimely(at time.Time) bool {
	return u.State == Provided && !u.Terminal && !u.ProvidedAt.IsZero() &&
		!at.Before(u.ProvidedAt) && !at.After(u.QualityDeadline)
}

// --- Premium order: undeclared state, declaration, expiry (§4.1) ---

type GroupDeclaration struct {
	Theme      string
	VideoCount int
}

// Declare validates a premium declaration: 1-5 groups, each 1-5 videos,
// 1-5 videos in total. The summary unit is fixed last and is not part
// of the declaration. Declaration needs no upload.
func Declare(groups []GroupDeclaration) error {
	if len(groups) < 1 || len(groups) > 5 {
		return ErrContract
	}
	total := 0
	for _, g := range groups {
		if g.VideoCount < 1 || g.VideoCount > 5 {
			return ErrContract
		}
		total += g.VideoCount
	}
	if total < 1 || total > 5 {
		return ErrContract
	}
	return nil
}

type PremiumOrder struct {
	ID         string
	State      OrderState
	PaidAt     time.Time
	DeclaredAt time.Time
	Groups     []GroupDeclaration
}

// DeclarationOutcome is the batch decision for an undeclared order. Past the
// 240h declaration deadline (exact deadline still in time) the order is
// auto-canceled with a full order-level refund; no summary duty arises and
// no unit gross allocation is used.
type DeclarationOutcome struct {
	Cancel      bool
	FullRefund  bool
	SummaryDuty bool
}

func (o PremiumOrder) DeclarationOutcomeAt(now time.Time, paused time.Duration) (DeclarationOutcome, error) {
	if o.State != OrderUndeclared || o.PaidAt.IsZero() {
		return DeclarationOutcome{}, ErrContract
	}
	elapsed, err := Elapsed(o.PaidAt, now, paused)
	if err != nil {
		return DeclarationOutcome{}, err
	}
	if WithinDeadline(elapsed, DeclarationAllowance) {
		return DeclarationOutcome{}, nil
	}
	return DeclarationOutcome{Cancel: true, FullRefund: true, SummaryDuty: false}, nil
}

// SubmissionExpired: an unsubmitted group past the 720h submission deadline
// (pause-extended) expires. US default: no refund for expiry (C-1 US side).
func SubmissionExpired(paidAt, now time.Time, paused time.Duration) (bool, error) {
	elapsed, err := Elapsed(paidAt, now, paused)
	if err != nil {
		return false, err
	}
	return !WithinDeadline(elapsed, SubmissionAllowance), nil
}

// SequentialSubmission: group i may be submitted only after every earlier
// group is finalized; at most one unanswered unit at a time.
func SequentialSubmission(groups []Unit, index int) bool {
	if index < 0 || index >= len(groups) {
		return false
	}
	for i, g := range groups {
		if i < index && g.FinalizedAt.IsZero() {
			return false
		}
		if i != index && (g.State == AwaitingAnswer || g.State == AnswerStarted) {
			return false
		}
	}
	return groups[index].State == Unconfirmed
}

// --- Summary duty truth table (§4.2, US side) ---

type SummaryOutcome string

const (
	SummaryProvide     SummaryOutcome = "provide"
	SummaryCanceled    SummaryOutcome = "canceled_before_start_refund"
	SummaryUnfulfilled SummaryOutcome = "unfulfilled_awaiting_refund"
	SummaryExpired     SummaryOutcome = "expired_no_refund"
	SummaryNotYet      SummaryOutcome = "not_yet_all_groups_finalized"
)

// SummaryDecision is made once, when all groups are finalized. A group whose
// quality refund was upheld before that instant has provision history but
// does not count as provided; quality refunds after the decision do not
// remove the duty. providedBeforeDecision marks groups still counting.
func SummaryDecision(groups []Unit, providedBeforeDecision []bool) SummaryOutcome {
	if len(groups) == 0 || len(groups) != len(providedBeforeDecision) {
		return SummaryNotYet
	}
	provided, canceled, expired, failed := 0, 0, 0, 0
	for i, g := range groups {
		if g.FinalizedAt.IsZero() {
			return SummaryNotYet
		}
		switch {
		case providedBeforeDecision[i]:
			provided++
		case g.State == CanceledBeforeStart || g.Fulfillment == FulfillmentCanceled:
			canceled++
		case g.State == Expired || g.Fulfillment == FulfillmentExpired:
			expired++
		default:
			failed++
		}
	}
	switch {
	case provided > 0:
		return SummaryProvide
	case canceled == len(groups):
		return SummaryCanceled
	case expired == len(groups):
		return SummaryExpired
	default:
		// Zero provided with cancellation mixed with expiry/failure.
		return SummaryUnfulfilled
	}
}

// SummaryStartAt is the latest of all-groups-finalized, pause release and
// simultaneous-slot acquisition. Starting puts the summary into
// awaiting-answer and starts its 48h clock; no user submission is needed.
func SummaryStartAt(finalizedAt, pauseReleasedAt, slotAcquiredAt time.Time) time.Time {
	start := finalizedAt
	if pauseReleasedAt.After(start) {
		start = pauseReleasedAt
	}
	if slotAcquiredAt.After(start) {
		start = slotAcquiredAt
	}
	return start
}

// --- Capacity (§4.4) ---

const (
	SimultaneousCap      = 3
	RollingCap           = 7
	RollingWindow        = 168 * time.Hour
	ReservationWindow    = 30 * time.Minute
	PremiumUnfinishedCap = 10
	AllCoachPremiumCap   = 35
)

// CapacitySnapshot is counted atomically by the adapter under lock; this
// function is the shared decision. Reservations younger than 30 minutes
// count as consumed for every check.
type CapacitySnapshot struct {
	SimultaneousActive  int // awaiting-answer + answer-started units of the coach
	RollingAccepted     []time.Time
	SameUserCoachActive int
	PremiumUnfinished   int
	AllCoachPremium     int
	ActiveReservations  []time.Time
}

func activeReservations(at []time.Time, now time.Time) int {
	n := 0
	for _, t := range at {
		if !t.After(now) && now.Before(t.Add(ReservationWindow)) {
			n++
		}
	}
	return n
}

// RollingCount counts acceptances in (now-168h, now]; an acceptance exactly
// 168h old has left the window.
func RollingCount(accepted []time.Time, now time.Time) int {
	n := 0
	for _, t := range accepted {
		if t.After(now.Add(-RollingWindow)) && !t.After(now) {
			n++
		}
	}
	return n
}

type CapacityRequest struct {
	Summary     bool // summary start: rolling/same-user gates do not apply
	PremiumSale bool
	Now         time.Time
}

func (s CapacitySnapshot) Admit(req CapacityRequest) bool {
	res := activeReservations(s.ActiveReservations, req.Now)
	if s.SimultaneousActive+res >= SimultaneousCap {
		return false
	}
	if req.Summary {
		return true
	}
	if RollingCount(s.RollingAccepted, req.Now)+res >= RollingCap {
		return false
	}
	if s.SameUserCoachActive >= 1 {
		return false
	}
	if req.PremiumSale {
		if s.PremiumUnfinished+res >= PremiumUnfinishedCap {
			return false
		}
		if s.AllCoachPremium+res >= AllCoachPremiumCap {
			return false
		}
	}
	return true
}

// --- Stop clock and choice period (§4.5) ---

// StopClockDecision evaluates the premium submission clock. Only operator-side
// pauses count (PauseEvent reasons); user delay never pauses. Cumulative
// pause is capped at 720h; reaching the cap enters a 14-day refund/resume
// choice period, defaulting to refund of unprovided groups plus summary.
type StopClockDecision struct {
	PausedTotal   time.Duration
	ChoicePeriod  bool
	ChoiceEndsAt  time.Time
	DefaultRefund bool
}

func StopClock(paidAt, now time.Time, events []PauseEvent, orderID string) (StopClockDecision, error) {
	paused, err := PausedDuration(events, orderID, "", SubmissionClock, paidAt, now)
	if err != nil {
		return StopClockDecision{}, err
	}
	d := StopClockDecision{PausedTotal: paused}
	if paused >= SubmissionPauseCap {
		d.ChoicePeriod = true
		// Choice period runs 14 days from cap reach; approximated from now
		// for the batch decision, adapters persist the exact cap instant.
		d.ChoiceEndsAt = now.Add(ChoiceAllowance)
		d.DefaultRefund = true
	}
	return d, nil
}

// AnswerClockExpired: the 48h answer clock pauses at most 72h cumulatively;
// beyond that the unit is unfulfilled (translation/masking priority in §4.3
// is applied by the caller before this decision).
func AnswerClockExpired(submittedAt, now time.Time, paused time.Duration) (bool, error) {
	if paused > AnswerPauseCap {
		return true, nil
	}
	elapsed, err := Elapsed(submittedAt, now, paused)
	if err != nil {
		return false, err
	}
	return !WithinDeadline(elapsed, AnswerAllowance), nil
}

// --- Clarification question (§4.1) ---

// Clarification pauses the 48h clock once, before answer start. The user's
// single supplement reply resumes with the remaining time; no reply within
// 72h also resumes with the remaining time. Exact 72h is still waiting.
type Clarification struct {
	AskedAt   time.Time
	RepliedAt time.Time
	Used      bool
}

func (c Clarification) PauseUntil(now time.Time) (resumeAt time.Time, paused bool) {
	if !c.Used || c.AskedAt.IsZero() {
		return time.Time{}, false
	}
	if !c.RepliedAt.IsZero() {
		return c.RepliedAt, now.Before(c.RepliedAt)
	}
	deadline := c.AskedAt.Add(72 * time.Hour)
	return deadline, !now.After(deadline)
}

// AnswerRemaining returns remaining answer time excluding the clarification
// pause, so the clock resumes from where it stopped.
func AnswerRemaining(submittedAt, now time.Time, c Clarification) (time.Duration, error) {
	paused := time.Duration(0)
	if c.Used && !c.AskedAt.IsZero() {
		end := now
		if resumeAt, _ := c.PauseUntil(now); !resumeAt.IsZero() && resumeAt.Before(end) {
			end = resumeAt
		}
		if end.After(c.AskedAt) {
			paused = end.Sub(c.AskedAt)
		}
	}
	elapsed, err := Elapsed(submittedAt, now, paused)
	if err != nil {
		return 0, err
	}
	if elapsed >= AnswerAllowance {
		return 0, nil
	}
	return AnswerAllowance - elapsed, nil
}
