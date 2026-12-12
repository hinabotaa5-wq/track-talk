package commerce

import (
	"sort"
	"time"
)

// CM-06 refund engine (issue #1687, canonical §6.1 and §11.3). Pure domain
// logic on top of the CM-00 contracts and the CM-03 state machine: adapters
// persist the order ledger, execute the cash refund against the original
// payment method, and credit the coupon restore (CM-05) atomically with the
// ledger update. No storage, HTTP or PSP side effects here.
//
// All amounts are integers in the billing currency's smallest unit. Refunds
// are never re-converted at a refund-time rate and no refund fee is deducted.

// OrderAmounts is the confirmed checkout total of one order: display price P,
// coupon consumed C, separately collected tax T, charged total A = P-C+T.
type OrderAmounts struct {
	Currency string
	Price    int64 // P
	Coupon   int64 // C
	Tax      int64 // T
}

func (a OrderAmounts) Validate() error {
	if a.Currency == "" || a.Price <= 0 || a.Coupon < 0 || a.Coupon > a.Price || a.Tax < 0 {
		return ErrContract
	}
	return nil
}

// Charged is A, the cash actually collected from the buyer.
func (a OrderAmounts) Charged() int64 { return a.Price - a.Coupon + a.Tax }

// roundHalfUpDiv returns round-half-up(n/d) for n >= 0, d > 0, using integer
// arithmetic only. Ties go up, never banker's rounding.
func roundHalfUpDiv(n, d int64) int64 {
	return (2*n + d) / (2 * d)
}

// GrossAllocations splits total by unit weights with the cumulative method of
// §6.1: cumulative(k) = round-half-up(total*Wk/denominator), unit(k) is the
// difference of successive cumulatives. Units are ordered by declaration with
// the summary last. A single review is weight 1, denominator 1; premium group
// weights are video counts and the summary weight is 1, denominator 7. The
// allocations always sum to total, so refunding every unit returns P (or A
// when total is the charged amount) exactly.
func GrossAllocations(total int64, weights []int64) ([]int64, error) {
	if total < 0 || len(weights) == 0 {
		return nil, ErrContract
	}
	var denom int64
	for _, w := range weights {
		if w <= 0 {
			return nil, ErrContract
		}
		denom += w
	}
	out := make([]int64, len(weights))
	var cumWeight, prev int64
	for i, w := range weights {
		cumWeight += w
		cum := roundHalfUpDiv(total*cumWeight, denom)
		out[i] = cum - prev
		prev = cum
	}
	return out, nil
}

// TaxAdjuster is the country slot for the cumulative tax return at a given
// cumulative refunded gross Gcum. The US default is the Tk_prop formula of
// §6.1/§11.3; a state table that disagrees overrides it, and the difference
// against the proportional amount is borne by the operator, never the buyer.
type TaxAdjuster interface {
	CumulativeTax(tax, gcum, price int64) int64
}

// USTaxAdjuster implements Tk_prop = min(T, round-half-up(T*Gcum/P)).
type USTaxAdjuster struct{}

func (USTaxAdjuster) CumulativeTax(tax, gcum, price int64) int64 {
	if tax <= 0 || gcum <= 0 || price <= 0 {
		return 0
	}
	v := roundHalfUpDiv(tax*gcum, price)
	if v > tax {
		v = tax
	}
	return v
}

// TaxOperatorBurden is the operator-borne difference between the proportional
// tax return shown to the buyer and the actual deductible amount ΔTk_actual
// under the applicable state table (§11.3). It is booked once, as a tax/levy
// or miscellaneous loss, and never double-counted.
func TaxOperatorBurden(proportional, actual int64) int64 {
	return proportional - actual
}

// RefundIncrement is one differential step of the order ledger: gross amount
// newly determined refundable, and how it splits into cash back to the
// original payment method, coupon balance restore, and tax return. Every
// component is non-negative.
type RefundIncrement struct {
	Gross         int64
	Cash          int64
	CouponRestore int64
	Tax           int64
}

// RefundLedger is the order-level cumulative ledger of §6.1. It is the source
// of truth; each refund reason is applied as a differential step. Applied
// event IDs make replays no-ops, so the same determination can never refund
// twice. While a chargeback dispute is open the ledger is frozen: states do
// not move and no refund step is applied (§11.3).
type RefundLedger struct {
	Amounts   OrderAmounts
	Gcum      int64
	CashCum   int64
	CouponCum int64
	TaxCum    int64
	Frozen    bool
	applied   map[string]int64
	adjuster  TaxAdjuster
}

func NewRefundLedger(amounts OrderAmounts, adjuster TaxAdjuster) (RefundLedger, error) {
	if amounts.Validate() != nil {
		return RefundLedger{}, ErrContract
	}
	if adjuster == nil {
		adjuster = USTaxAdjuster{}
	}
	return RefundLedger{Amounts: amounts, applied: map[string]int64{}, adjuster: adjuster}, nil
}

// cumulative splits at gcum: Dcum = round-half-up(C*Gcum/P), tax via the
// country adjuster, cash is the remainder of A proportion.
func (l RefundLedger) cumulative(gcum int64) (cash, coupon, tax int64) {
	a := l.Amounts
	coupon = roundHalfUpDiv(a.Coupon*gcum, a.Price)
	tax = l.adjuster.CumulativeTax(a.Tax, gcum, a.Price)
	cash = gcum - coupon + tax
	return cash, coupon, tax
}

// Apply records gross newly determined refundable (0 < gross, cumulative at
// most P) under an idempotency event ID and returns the differential split.
// Replaying the same event with the same gross returns a zero increment and
// changes nothing; the same event with a different gross is a conflict.
func (l RefundLedger) Apply(eventID string, gross int64) (RefundLedger, RefundIncrement, error) {
	if eventID == "" || gross <= 0 {
		return l, RefundIncrement{}, ErrContract
	}
	if prev, ok := l.applied[eventID]; ok {
		if prev != gross {
			return l, RefundIncrement{}, ErrConflict
		}
		return l, RefundIncrement{}, nil
	}
	if l.Frozen {
		return l, RefundIncrement{}, ErrConflict
	}
	if l.Gcum+gross > l.Amounts.Price {
		return l, RefundIncrement{}, ErrConflict
	}
	cash, coupon, tax := l.cumulative(l.Gcum + gross)
	inc := RefundIncrement{
		Gross:         gross,
		Cash:          cash - l.CashCum,
		CouponRestore: coupon - l.CouponCum,
		Tax:           tax - l.TaxCum,
	}
	if inc.Cash < 0 || inc.CouponRestore < 0 || inc.Tax < 0 {
		return l, RefundIncrement{}, ErrConflict
	}
	applied := make(map[string]int64, len(l.applied)+1)
	for k, v := range l.applied {
		applied[k] = v
	}
	applied[eventID] = gross
	l.applied = applied
	l.Gcum += gross
	l.CashCum, l.CouponCum, l.TaxCum = cash, coupon, tax
	return l, inc, nil
}

// FullyRefunded reports whether the whole price became refundable, in which
// case cash total = A, coupon restore total = C and tax total = T exactly.
func (l RefundLedger) FullyRefunded() bool { return l.Gcum == l.Amounts.Price }

// QualityGross validates a quality-refund determination (§6.1): the operator
// records G with 0 < G <= the unit's remaining gross allocation; automatic
// establishment uses the full remaining allocation. A partial quality refund
// still terminates the unit as refunded.
func QualityGross(remaining, determined int64, automatic bool) (int64, error) {
	if remaining <= 0 {
		return 0, ErrContract
	}
	if automatic {
		return remaining, nil
	}
	if determined <= 0 || determined > remaining {
		return 0, ErrContract
	}
	return determined, nil
}

// RefundEligible is the US default of §11.3: before the answer starts a unit
// cancels with a full refund; after it starts, only deadline expiry,
// non-fulfillment or an upheld major quality claim refund. Provided and
// expired units are not refunded (quality establishment aside).
type RefundReason string

const (
	ReasonCancelBeforeStart RefundReason = "cancel_before_start"
	ReasonDeadline          RefundReason = "deadline"
	ReasonNonfulfillment    RefundReason = "nonfulfillment"
	ReasonQuality           RefundReason = "quality"
	ReasonConsentWithdrawn  RefundReason = "consent_withdrawn"
	ReasonPermanentFailure  RefundReason = "permanent_failure"
)

func RefundEligible(state UnitState, reason RefundReason) bool {
	switch reason {
	case ReasonCancelBeforeStart:
		return state == Unconfirmed || state == AwaitingAnswer
	case ReasonDeadline, ReasonNonfulfillment:
		return state == Unconfirmed || state == AwaitingAnswer || state == AnswerStarted || state == Unfulfilled
	case ReasonQuality:
		return state == Provided || state == QualityReview
	case ReasonConsentWithdrawn, ReasonPermanentFailure:
		// Undelivered portion only; delivered units are excluded by the
		// caller passing their remaining gross as zero.
		return state != Provided && state != Expired && state != Refunded
	}
	return false
}

// RefundInstruction is what the adapter executes against the PSP: the cash
// increment, in the billing currency, back to the original payment method.
// There is deliberately no rate field: refunds are never re-converted.
type RefundInstruction struct {
	OrderID         string
	Currency        string
	PaymentMethodID string
	AmountMinor     int64
}

// Instruction validates that the refund goes to the original payment method
// in the billing currency (§6.1) and pairs it with the CM-00 approval record.
// A zero amount completes on approval with no PSP execution (§6.1: a
// zero-amount unit becomes refunded without execution).
func Instruction(orderID, billingCurrency, originalMethod, method string, inc RefundIncrement, approval Record) (RefundInstruction, Refund, error) {
	if orderID == "" || billingCurrency == "" || originalMethod == "" || method != originalMethod || inc.Cash < 0 {
		return RefundInstruction{}, Refund{}, ErrContract
	}
	refund := Refund{ID: approval.RefundID, Currency: billingCurrency, AmountMinor: inc.Cash, Approval: approval}
	if refund.Validate() != nil {
		return RefundInstruction{}, Refund{}, ErrContract
	}
	ins := RefundInstruction{OrderID: orderID, Currency: billingCurrency, PaymentMethodID: method, AmountMinor: inc.Cash}
	return ins, refund, nil
}

// ExecutionRequired reports whether a PSP refund call is needed at all.
func (i RefundInstruction) ExecutionRequired() bool { return i.AmountMinor > 0 }

// CouponRestoreExpiry is max(original expiry, order terminal + 30 days,
// refund determination + 30 days) (§6.1). The restore credits the same coupon
// record at its issued face value and currency; partial restored balance
// stays unusable until the order terminates (CM-05 adapter concern).
func CouponRestoreExpiry(original, orderTerminalAt, determinedAt time.Time) time.Time {
	expiry := original
	if v := orderTerminalAt.Add(30 * 24 * time.Hour); v.After(expiry) {
		expiry = v
	}
	if v := determinedAt.Add(30 * 24 * time.Hour); v.After(expiry) {
		expiry = v
	}
	return expiry
}

// AutoRefundStartDeadline: automatic refunds start processing within 24 hours
// of the deadline-expiry detection (§6.1). Operator processing overall is
// within 5 business days; adapters own the business-day calendar.
func AutoRefundStartDeadline(detectedAt time.Time) time.Time {
	return detectedAt.Add(24 * time.Hour)
}

// ExecutionStale flags an approved-but-unexecuted refund older than 14 days,
// excluding time under a chargeback dispute (§6.1 warning threshold).
func ExecutionStale(approvedAt, now time.Time, underDispute bool) bool {
	if underDispute || approvedAt.IsZero() {
		return false
	}
	return now.After(approvedAt.Add(14 * 24 * time.Hour))
}

// --- Chargeback freeze and loss allocation (§11.3) ---

// ChargebackUnit is one allocatable slice of an order at dispute loss time.
// CashExposure is the unit's remaining charged-amount allocation (A allocation
// minus cash already refunded for the unit). Expired and refunded units are
// not allocatable: their share of a full dispute becomes operator loss.
type ChargebackUnit struct {
	ID              string
	Kind            UnitKind
	State           UnitState
	DeclarationIdx  int
	CashExposure    int64
	UndeclaredOrder bool // the whole undeclared order, allocated last
}

// ChargebackOutcome is the per-unit result of a lost dispute. Allocated is
// the cash amount absorbed; additional cash refund is always zero for
// allocated units. Unallocated units resume fulfillment and keep their slots.
type ChargebackOutcome struct {
	UnitID            string
	Allocated         int64
	FullyAllocated    bool
	PartiallyAllocate bool
	ToState           UnitState // "" means no transition (resume / stays provided)
	CancelOrder       bool      // undeclared order terminates as canceled (chargeback)
	ReleaseSlots      bool
	CountsRolling     bool
	RewardReversed    bool
}

// chargebackPriority is the allocation order of §11.3.
func chargebackPriority(u ChargebackUnit) int {
	if u.UndeclaredOrder {
		return 8
	}
	switch u.State {
	case RefundApproved:
		return 0
	case Unfulfilled:
		return 1
	case CanceledBeforeStart:
		return 2
	case QualityReview:
		return 3
	case Provided:
		return 4
	case AnswerStarted:
		return 5
	case AwaitingAnswer:
		return 6
	case Unconfirmed:
		return 7
	}
	return 9 // Expired, Refunded: not allocatable
}

// Freeze returns the ledger frozen for the dispute: unit states do not move
// and refund steps are rejected until the dispute resolves. Referral coupon
// offsetting also only triggers at loss determination; during the dispute
// only pending confirmation freezes (adapter concern).
func (l RefundLedger) Freeze() RefundLedger {
	l.Frozen = true
	return l
}

func (l RefundLedger) Unfreeze() RefundLedger {
	l.Frozen = false
	return l
}

// AllocateChargebackLoss distributes a lost dispute amount over units in the
// §11.3 order (same state: declaration order, groups before summary). Fully
// or partially allocated undelivered units stop fulfillment and move to their
// transition target with zero additional cash refund; provided units stay
// provided and their reward is reversed only for fraud or unauthorized
// payment. Amount beyond total exposure (e.g. the expired units' share of a
// full dispute) is operator loss. Slots of allocated units are released and
// count toward the rolling window.
func AllocateChargebackLoss(units []ChargebackUnit, amount int64, fraudOrUnauthorized bool) ([]ChargebackOutcome, int64, error) {
	if amount < 0 {
		return nil, 0, ErrContract
	}
	sorted := make([]ChargebackUnit, len(units))
	copy(sorted, units)
	for _, u := range sorted {
		if u.ID == "" || u.CashExposure < 0 {
			return nil, 0, ErrContract
		}
	}
	sort.SliceStable(sorted, func(i, j int) bool {
		pi, pj := chargebackPriority(sorted[i]), chargebackPriority(sorted[j])
		if pi != pj {
			return pi < pj
		}
		return sorted[i].DeclarationIdx < sorted[j].DeclarationIdx
	})
	remaining := amount
	outcomes := make([]ChargebackOutcome, 0, len(sorted))
	for _, u := range sorted {
		oc := ChargebackOutcome{UnitID: u.ID}
		if chargebackPriority(u) < 9 && remaining > 0 && u.CashExposure > 0 {
			oc.Allocated = u.CashExposure
			if oc.Allocated > remaining {
				oc.Allocated = remaining
			}
			remaining -= oc.Allocated
			oc.FullyAllocated = oc.Allocated == u.CashExposure
			oc.PartiallyAllocate = !oc.FullyAllocated
		}
		if oc.Allocated > 0 {
			oc.CountsRolling = true
			oc.ReleaseSlots = true
			switch {
			case u.UndeclaredOrder:
				// Fully allocated undeclared order terminates as
				// canceled (chargeback) and can no longer declare.
				oc.CancelOrder = oc.FullyAllocated
				oc.ToState = Refunded
			case u.State == Provided:
				oc.ToState = ""
				oc.RewardReversed = fraudOrUnauthorized
			case u.State == Unconfirmed || u.State == AwaitingAnswer:
				if u.Kind == UnitSummary {
					oc.ToState = Unfulfilled
				} else {
					oc.ToState = CanceledBeforeStart
				}
			case u.State == AnswerStarted:
				oc.ToState = Unfulfilled
			default:
				// RefundApproved, Unfulfilled, CanceledBeforeStart,
				// QualityReview: the dispute cash replaces the refund;
				// proceed to refunded with zero additional cash.
				oc.ToState = Refunded
			}
		}
		outcomes = append(outcomes, oc)
	}
	return outcomes, remaining, nil
}

// FailureReason classifies a failed unit for the rolling capacity window
// (§11.3): user cancellation, quality refund and chargeback count; coach
// decline/timeout, operator cancellation, translation failure and impossible
// health screening do not. Applied only to future acceptance decisions from
// the failure determination time.
type FailureReason string

const (
	FailureUserCancel      FailureReason = "user_cancel"
	FailureQualityRefund   FailureReason = "quality_refund"
	FailureChargeback      FailureReason = "chargeback"
	FailureCoachDecline    FailureReason = "coach_decline"
	FailureCoachTimeout    FailureReason = "coach_timeout"
	FailureOperatorCancel  FailureReason = "operator_cancel"
	FailureTranslation     FailureReason = "translation_failure"
	FailureHealthScreening FailureReason = "health_screening_impossible"
)

func (r FailureReason) CountsTowardRolling() bool {
	switch r {
	case FailureUserCancel, FailureQualityRefund, FailureChargeback:
		return true
	}
	return false
}
