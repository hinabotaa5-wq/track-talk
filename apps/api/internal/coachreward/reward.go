// Package coachreward calculates coach rewards in the agreed (base) currency.
//
// The reward base is the coach's agreed base amount. Coupon discounts, tax,
// FX conversion, rounding differences and payment fees are never deducted
// from a reward (Issue #1688 / CM-07, canonical section 6.2).
package coachreward

import (
	"errors"
	"math/big"
	"time"
)

var ErrReward = errors.New("invalid coach reward")

// Money is an amount in minor units of an agreed currency.
// JPY minor unit is 1 yen; USD/GBP minor unit is 0.01.
type Money struct {
	Currency string `json:"currency"`
	Amount   int64  `json:"amount_minor"`
}

func validCurrency(c string) bool {
	return c == "JPY" || c == "USD" || c == "GBP"
}

func (m Money) validatePositive() error {
	if !validCurrency(m.Currency) || m.Amount <= 0 {
		return ErrReward
	}
	return nil
}

// rateOf returns round-half-up(amount * numerator / denominator) exactly.
func rateOf(amount, numerator, denominator int64) int64 {
	n := new(big.Int).Mul(big.NewInt(amount), big.NewInt(numerator))
	d := big.NewInt(denominator)
	// floor((2n + d) / 2d) for non-negative values.
	two := big.NewInt(2)
	num := new(big.Int).Add(new(big.Int).Mul(n, two), d)
	den := new(big.Int).Mul(d, two)
	return new(big.Int).Quo(num, den).Int64()
}

// SingleRateBasisPoints is the single-review reward rate: 70%.
const SingleRateBasisPoints int64 = 7000

// SingleReward is base amount x 70% in the agreed currency.
// Examples: JPY 1,000 -> JPY 700, USD 50 -> USD 35,
// GBP 25 -> GBP 17.50, USD 20 -> USD 14.
func SingleReward(base Money) (Money, error) {
	if err := base.validatePositive(); err != nil {
		return Money{}, err
	}
	return Money{base.Currency, rateOf(base.Amount, SingleRateBasisPoints, 10000)}, nil
}

// OrderAmounts carries the order figures that must NOT reduce a reward.
// They are accepted only so callers can pass the full order record; the
// reward calculation deliberately ignores every field except Base.
type OrderAmounts struct {
	Base           Money // agreed base amount (reward base)
	CouponDiscount Money // never deducted
	Tax            Money // never deducted
	ConvertedPrice Money // billing-currency price P; never the reward base
	PaymentFee     Money // Stripe/Wise fees; operator-borne, never deducted
}

// SingleRewardForOrder proves coupon, tax, conversion and fees do not
// reduce the single-review reward.
func SingleRewardForOrder(o OrderAmounts) (Money, error) {
	return SingleReward(o.Base)
}

// PremiumTerms are the per-coach premium terms that must be confirmed and
// written into the contract before premium sales start. The single-review
// 70% rate is never applied automatically to premium.
type PremiumTerms struct {
	Confirmed           bool
	RateBasisPoints     int64 // coach-specific; 0 means unconfirmed
	UnitAllocationFixed bool  // unit allocation written into the contract
	ExpiryFixed         bool  // expiry handling written into the contract
	RefundFixed         bool  // refund handling written into the contract
	QualityCancelFixed  bool  // quality price-reduction cancellation fixed
}

// PremiumSellable reports whether premium may be sold for this coach.
// Unconfirmed terms block the sale; they are not a launch gate for others.
func (t PremiumTerms) PremiumSellable() bool {
	return t.Confirmed && t.RateBasisPoints > 0 && t.RateBasisPoints <= 10000 &&
		t.UnitAllocationFixed && t.ExpiryFixed && t.RefundFixed && t.QualityCancelFixed
}

// PremiumReward applies the coach-specific confirmed rate to a unit's
// gross allocation in the agreed currency.
func PremiumReward(unitGross Money, t PremiumTerms) (Money, error) {
	if err := unitGross.validatePositive(); err != nil {
		return Money{}, err
	}
	if !t.PremiumSellable() {
		return Money{}, ErrReward
	}
	return Money{unitGross.Currency, rateOf(unitGross.Amount, t.RateBasisPoints, 10000)}, nil
}

// UnitOutcome is the fulfilment outcome that decides reward eligibility.
type UnitOutcome string

const (
	OutcomeCompleted            UnitOutcome = "completed"
	OutcomeDeclined             UnitOutcome = "declined"
	OutcomeExpired              UnitOutcome = "expired"
	OutcomeStatutoryCancel      UnitOutcome = "statutory_cancel_unprovided"
	OutcomeQualityFullReduction UnitOutcome = "quality_full_reduction"
)

// RewardEligible: completion is required. Declined, expired, statutory
// cancellation of an unprovided unit and full quality price reduction
// earn no reward.
func RewardEligible(o UnitOutcome) bool {
	return o == OutcomeCompleted
}

// Cancellation is the result of cancelling (part of) a reward after a
// quality price reduction.
type Cancellation struct {
	Cancelled Money // amount cancelled from the reward
	Remaining Money // reward left after cancellation
	// OffsetDue is the amount to offset against the next payment when the
	// reward was already paid. ClaimDue is the amount to claim from the
	// coach when the offset makes the balance negative.
	OffsetDue Money
	ClaimDue  Money
}

// CancelForQuality cancels reward in proportion to the price reduction:
// reduction ratio = reduction X / unit A-allocation, applied to the unit
// reward. A full reduction (X == A-allocation) cancels the whole reward.
// alreadyPaid is how much of this reward has already been paid out; the
// cancelled part of the paid amount becomes an offset statement, and any
// excess over the next payable balance is handled by the caller via
// OffsetBalance.
func CancelForQuality(reward Money, reduction, unitAAllocation, alreadyPaid Money) (Cancellation, error) {
	if err := reward.validatePositive(); err != nil {
		return Cancellation{}, err
	}
	for _, m := range []Money{reduction, unitAAllocation, alreadyPaid} {
		if m.Currency != reward.Currency || m.Amount < 0 {
			return Cancellation{}, ErrReward
		}
	}
	if unitAAllocation.Amount <= 0 || reduction.Amount > unitAAllocation.Amount ||
		alreadyPaid.Amount > reward.Amount {
		return Cancellation{}, ErrReward
	}
	cancelled := rateOf(reward.Amount, reduction.Amount, unitAAllocation.Amount)
	if reduction.Amount == unitAAllocation.Amount {
		cancelled = reward.Amount
	}
	c := Cancellation{
		Cancelled: Money{reward.Currency, cancelled},
		Remaining: Money{reward.Currency, reward.Amount - cancelled},
		OffsetDue: Money{reward.Currency, 0},
		ClaimDue:  Money{reward.Currency, 0},
	}
	// Cancellation first absorbs the unpaid part; the rest was already
	// paid and is offset against the next payment.
	offset := cancelled - (reward.Amount - alreadyPaid.Amount)
	if offset < 0 {
		offset = 0
	}
	c.OffsetDue.Amount = offset
	return c, nil
}

// OffsetBalance applies an offset to the next payable amount. A negative
// result becomes a claim against the coach under the coach contract.
func OffsetBalance(nextPayable, offset Money) (payable, claim Money, err error) {
	if nextPayable.Currency != offset.Currency || !validCurrency(nextPayable.Currency) ||
		nextPayable.Amount < 0 || offset.Amount < 0 {
		return Money{}, Money{}, ErrReward
	}
	diff := nextPayable.Amount - offset.Amount
	if diff >= 0 {
		return Money{nextPayable.Currency, diff}, Money{nextPayable.Currency, 0}, nil
	}
	return Money{nextPayable.Currency, 0}, Money{nextPayable.Currency, -diff}, nil
}

// Route is the remittance route for a reward payment.
type Route string

const (
	RouteWise           Route = "wise"            // overseas coaches
	RouteDomesticStripe Route = "domestic_stripe" // domestic coaches
)

// PayoutPlan is the closing and payment window for one reward.
type PayoutPlan struct {
	Route       Route
	ClosingDate time.Time // closing date the reward belongs to
	PayEarliest time.Time // earliest payment date (overseas)
	PayLatest   time.Time // latest payment date
	CarriedOver bool      // domestic carry-over applied
	// NoCarryOver is true for overseas coaches: no minimum-amount
	// retention and no carry-over, ever.
	NoCarryOver bool
}

func dateOnly(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

// OverseasPlan: twice-monthly closing (15th and month-end), payment
// from 15 days after completion, no later than the earlier of the 15th of
// the month following completion and 30 days after completion (the promise
// in the work order terms, coach terms and payout screen; #2486), no
// minimum retention, no carry-over.
// Elliot is paid in GBP in principle; Wise fees are operator-borne.
func OverseasPlan(completedAt time.Time) PayoutPlan {
	completed := dateOnly(completedAt)
	var closing time.Time
	if completed.Day() <= 15 {
		closing = time.Date(completed.Year(), completed.Month(), 15, 0, 0, 0, 0, completed.Location())
	} else {
		closing = time.Date(completed.Year(), completed.Month()+1, 0, 0, 0, 0, 0, completed.Location())
	}
	return PayoutPlan{
		Route:       RouteWise,
		ClosingDate: closing,
		PayEarliest: completed.AddDate(0, 0, 15),
		PayLatest:   OverseasPayLatest(completed),
		NoCarryOver: true,
	}
}

// OverseasPayLatest is the latest payment date for an overseas reward:
// the earlier of the 15th of the month following completion and 30 days
// after completion. Never earlier than PayEarliest (completion + 15 days).
func OverseasPayLatest(completedAt time.Time) time.Time {
	completed := dateOnly(completedAt)
	nextMonth15 := time.Date(completed.Year(), completed.Month()+1, 15, 0, 0, 0, 0, completed.Location())
	plus30 := completed.AddDate(0, 0, 30)
	if plus30.Before(nextMonth15) {
		return plus30
	}
	return nextMonth15
}

// DomesticMinPayoutYen is the domestic carry-over threshold.
const DomesticMinPayoutYen int64 = 3000

// DomesticPlan: month-end closing, payment on the 15th of the next month.
// If the unpaid cumulative amount is under JPY 3,000 it may be carried
// over once only, and the full amount is paid on the 15th of the month
// after next regardless of amount.
func DomesticPlan(completedAt time.Time, unpaidCumulativeYen int64, alreadyCarriedOver bool) PayoutPlan {
	completed := dateOnly(completedAt)
	closing := time.Date(completed.Year(), completed.Month()+1, 0, 0, 0, 0, 0, completed.Location())
	pay := time.Date(completed.Year(), completed.Month()+1, 15, 0, 0, 0, 0, completed.Location())
	plan := PayoutPlan{Route: RouteDomesticStripe, ClosingDate: closing, PayEarliest: pay, PayLatest: pay}
	if unpaidCumulativeYen < DomesticMinPayoutYen && !alreadyCarriedOver {
		plan.CarriedOver = true
		plan.PayEarliest = time.Date(completed.Year(), completed.Month()+2, 15, 0, 0, 0, 0, completed.Location())
		plan.PayLatest = plan.PayEarliest
	}
	return plan
}

// RemittanceStatus is the state of one remittance attempt series.
type RemittanceStatus string

const (
	RemittancePending RemittanceStatus = "pending"
	RemittanceSent    RemittanceStatus = "sent"
	RemittanceFailed  RemittanceStatus = "failed"
)

// Remittance is one reward remittance. A failed remittance is resent with
// the same amount and currency; a sent remittance is never resent.
type Remittance struct {
	ID             string
	IdempotencyKey string
	Route          Route
	Amount         Money
	Status         RemittanceStatus
	Attempts       int
	FailureReason  string
	SentAt         *time.Time
}

// Resend prepares a resend after a confirmed failure. It refuses to
// resend a pending or sent remittance, which prevents double payment.
func (r *Remittance) Resend() error {
	if r.Status != RemittanceFailed {
		return ErrReward
	}
	if err := r.Amount.validatePositive(); err != nil {
		return err
	}
	r.Status = RemittancePending
	r.Attempts++
	r.FailureReason = ""
	return nil
}

// StatementLine is one line of the coach reward statement. Every field
// required by the specification is present: order ID, unit, base amount,
// reward rate, reward amount, cancellation, offset, remittance currency,
// remittance amount and remittance date.
type StatementLine struct {
	OrderID            string
	Unit               string
	BaseAmount         Money
	RateBasisPoints    int64
	RewardAmount       Money
	CancellationAmount Money
	OffsetAmount       Money
	RemittanceCurrency string
	RemittanceAmount   Money
	RemittanceDate     *time.Time
}

// Validate checks the statement line carries every required item in one
// currency (the agreed currency; remittance currency may differ only when
// the coach agreed to be paid in another currency).
func (s StatementLine) Validate() error {
	if s.OrderID == "" || s.Unit == "" || s.RateBasisPoints <= 0 || s.RateBasisPoints > 10000 {
		return ErrReward
	}
	if err := s.BaseAmount.validatePositive(); err != nil {
		return err
	}
	for _, m := range []Money{s.RewardAmount, s.CancellationAmount, s.OffsetAmount, s.RemittanceAmount} {
		if m.Currency != s.BaseAmount.Currency || m.Amount < 0 {
			return ErrReward
		}
	}
	if !validCurrency(s.RemittanceCurrency) {
		return ErrReward
	}
	return nil
}

// TaxStatus is the coach tax-status record foundation. Per the
// 2026-12-14 02:06 operator decision, tax-status confirmation is not
// required before sale; it must be complete before the first payment.
// This package only provides the record shape and the payment-side
// gate predicate.
type TaxStatus string

const (
	TaxStatusUnconfirmed TaxStatus = "unconfirmed"
	TaxStatusUSPerson    TaxStatus = "us_person"
	TaxStatusForeign     TaxStatus = "foreign"
)

// CoachTaxRecord records work location and tax status. It holds no
// personal identifiers beyond the coach ID supplied by the caller.
type CoachTaxRecord struct {
	CoachID     string
	WorkCountry string // ISO country of work, e.g. JP, US, GB
	WorkState   string // US state / region when applicable
	WorkCity    string
	TaxStatus   TaxStatus
	ConfirmedAt *time.Time
}

// Sellable reports whether the tax/work-location record is complete
// enough for payment (remittance eligibility and admin display).
// Despite the name (kept for compatibility), this is a payment-side
// predicate: unconfirmed tax status does not block sale, but no
// remittance is made until confirmation completes.
func (r CoachTaxRecord) Sellable() bool {
	if r.CoachID == "" || r.WorkCountry == "" || r.ConfirmedAt == nil {
		return false
	}
	if r.WorkCountry == "US" && r.WorkState == "" {
		return false
	}
	return r.TaxStatus == TaxStatusUSPerson || r.TaxStatus == TaxStatusForeign
}

// WithholdingRequired flags the foreign-person x US-services branch:
// in principle 30% withholding and Form 1042/1042-S must be judged
// before the first payment. This only flags the branch; the procedure
// itself is built by the tax-calendar issue.
func (r CoachTaxRecord) WithholdingRequired() bool {
	return r.TaxStatus == TaxStatusForeign && r.WorkCountry == "US"
}
