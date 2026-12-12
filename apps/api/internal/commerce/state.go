package commerce

import "time"

type UnitState string

const (
	Unconfirmed         UnitState = "unconfirmed"
	AwaitingAnswer      UnitState = "awaiting_answer"
	AnswerStarted       UnitState = "answer_started"
	Provided            UnitState = "provided"
	QualityReview       UnitState = "quality_review"
	RefundApproved      UnitState = "refund_approved_awaiting_execution"
	Expired             UnitState = "expired"
	CanceledBeforeStart UnitState = "canceled_before_start"
	Unfulfilled         UnitState = "unfulfilled_awaiting_refund"
	Refunded            UnitState = "refunded"
)

// UnitTransition is the append-only transition record. TerminalBefore is read
// from the locked unit snapshot, never from a client request. Fulfillment,
// quality, refund and reward projections can evolve independently of State.
type UnitTransition struct {
	Record         Record    `json:"record"`
	OrderID        string    `json:"order_id"`
	UnitID         string    `json:"unit_id"`
	From           UnitState `json:"from"`
	To             UnitState `json:"to"`
	TerminalBefore bool      `json:"terminal_before"`
}

func (e UnitTransition) Validate() error {
	if e.Record.Validate() != nil || e.OrderID == "" || e.UnitID == "" || !CanTransitionUnit(e.From, e.To, e.TerminalBefore) {
		return ErrContract
	}
	return nil
}

// CanTransitionUnit checks exactly the structural edges in issue #1681 §4.3.
// Reason-specific authorization/deadlines belong to the caller. Provided->Provided
// is only the quality-period-expiry event that attaches the terminal attribute.
func CanTransitionUnit(from, to UnitState, terminal bool) bool {
	if terminal {
		return false
	}
	switch from {
	case Unconfirmed:
		return to == AwaitingAnswer || to == Expired || to == CanceledBeforeStart || to == Unfulfilled
	case AwaitingAnswer:
		return to == AnswerStarted || to == CanceledBeforeStart || to == Unfulfilled
	case AnswerStarted:
		return to == Provided || to == Unfulfilled
	case Provided:
		return to == QualityReview || to == RefundApproved || to == Provided
	case QualityReview:
		return to == RefundApproved || to == Provided
	case RefundApproved:
		return to == Refunded
	case CanceledBeforeStart, Unfulfilled:
		return to == RefundApproved
	}
	return false
}

// Terminal is an attribute, not an eleventh state. At the exact quality deadline
// a complaint is still timely; quality review itself is never terminal.
func IsTerminal(state UnitState, qualityDeadline, now time.Time) bool {
	return state == Expired || state == Refunded ||
		(state == Provided && !qualityDeadline.IsZero() && now.After(qualityDeadline))
}

func FixGroupFinalizedAt(existing time.Time, state UnitState, at time.Time) time.Time {
	if !existing.IsZero() {
		return existing
	}
	switch state {
	case Provided, Expired, CanceledBeforeStart, Unfulfilled:
		return at
	}
	return time.Time{}
}

// FixProvisionCompletedAt never rolls back the first provision-completion time.
// All units must be provided/expired/canceled/refunded; approval and quality
// review block completion. An undeclared premium order has no units yet.
func FixProvisionCompletedAt(existing time.Time, states []UnitState, at time.Time) time.Time {
	if !existing.IsZero() {
		return existing
	}
	if len(states) == 0 {
		return time.Time{}
	}
	for _, state := range states {
		switch state {
		case Provided, Expired, CanceledBeforeStart, Refunded:
		default:
			return time.Time{}
		}
	}
	return at
}

type OrderState string

const (
	OrderUndeclared     OrderState = "undeclared"
	OrderInProgress     OrderState = "in_progress"
	OrderTerminal       OrderState = "terminal"
	OrderCancelPending  OrderState = "canceled_awaiting_refund"
	OrderCancelRefunded OrderState = "canceled_refunded"
)

func CanTransitionOrder(from, to OrderState) bool {
	switch from {
	case OrderUndeclared:
		return to == OrderInProgress || to == OrderCancelPending
	case OrderInProgress:
		return to == OrderTerminal
	case OrderCancelPending:
		return to == OrderCancelRefunded
	}
	return false
}

type RefundExecutionState string

const (
	RefundExecutionPending   RefundExecutionState = "awaiting_execution"
	RefundExecutionCompleted RefundExecutionState = "completed"
)

// Refund separates amount approval from payment-provider execution. AmountMinor
// is an integer in the billing currency's smallest unit. Zero requires no PSP call.
type Refund struct {
	ID          string  `json:"id"`
	Currency    string  `json:"currency"`
	AmountMinor int64   `json:"amount_minor"`
	Approval    Record  `json:"approval"`
	Execution   *Record `json:"execution,omitempty"`
}

func (r Refund) Validate() error {
	if r.ID == "" || r.Currency == "" || r.AmountMinor < 0 || r.Approval.Validate() != nil {
		return ErrContract
	}
	if r.Execution != nil && (r.Execution.Validate() != nil || r.Execution.At.Before(r.Approval.At)) {
		return ErrContract
	}
	return nil
}

func (r Refund) State() (RefundExecutionState, error) {
	if err := r.Validate(); err != nil {
		return "", err
	}
	if r.AmountMinor == 0 || r.Execution != nil {
		return RefundExecutionCompleted, nil
	}
	return RefundExecutionPending, nil
}

func (r Refund) Complete(event Record) (Refund, error) {
	if r.Validate() != nil || event.Validate() != nil || event.At.Before(r.Approval.At) {
		return r, ErrContract
	}
	if r.Execution != nil {
		if *r.Execution == event {
			return r, nil
		}
		return r, ErrConflict
	}
	r.Execution = &event
	return r, nil
}
