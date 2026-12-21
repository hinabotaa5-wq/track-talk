// Package orderrecord is the accounting foundation for CM-09: one record per
// order, an append-only event ledger, premium deferred revenue, and JPY
// conversion at the recognition-date TTM. Monthly pricing rates (CM-01) are
// never accounting rates and are rejected here.
package orderrecord

import (
	"errors"
	"math/big"
	"regexp"
	"time"
)

var ErrRecord = errors.New("invalid order record")

// RateScale is micro-yen per one major unit of the billing currency.
const RateScale int64 = 1_000_000

var (
	countryRe = regexp.MustCompile(`^[A-Z]{2}$`)
	stateRe   = regexp.MustCompile(`^[A-Z]{2}$`)
)

// Capture is everything §6.3 requires at contract time. Amounts are integer
// minor units of Currency (JPY: yen, USD/GBP: cents/pence).
type Capture struct {
	OrderID         string
	UserID          string
	CoachID         string
	Product         string // standard | premium
	ContractedAt    time.Time
	DeclaredCountry string
	DeclaredState   string // US state etc; empty when not applicable
	Currency        string // JPY | USD | GBP
	PriceMinor      int64  // P
	CouponMinor     int64  // C
	TaxRateBps      int64
	TaxMinor        int64 // T
	ChargedMinor    int64 // A = P - C + T
	CouponID        string
	// ReferralDiscount は紹介コード割引（20%OFF）。割引額 C はあるがクーポンは無い（#2160）。
	ReferralDiscount bool
	PaymentID        string // Stripe payment intent / charge id
	CheckoutID       string
}

// Separation splits one capture into accounting buckets. The coupon discount
// is deducted exactly once: net sales = P - C, tax is a payable, never sales.
type Separation struct {
	GrossSalesMinor     int64 // P
	CouponDiscountMinor int64 // C
	NetSalesMinor       int64 // P - C
	TaxPayableMinor     int64 // T
	ChargedMinor        int64 // A
}

func (c Capture) Validate() error {
	if c.OrderID == "" || c.UserID == "" || c.CoachID == "" || c.ContractedAt.IsZero() {
		return ErrRecord
	}
	if c.Product != "standard" && c.Product != "premium" {
		return ErrRecord
	}
	if !countryRe.MatchString(c.DeclaredCountry) {
		return ErrRecord
	}
	if c.DeclaredState != "" && !stateRe.MatchString(c.DeclaredState) {
		return ErrRecord
	}
	if Scale(c.Currency) == 0 {
		return ErrRecord
	}
	if c.PriceMinor <= 0 || c.CouponMinor < 0 || c.CouponMinor > c.PriceMinor ||
		c.TaxMinor < 0 || c.TaxRateBps < 0 || c.TaxRateBps > 10000 {
		return ErrRecord
	}
	if c.ChargedMinor != c.PriceMinor-c.CouponMinor+c.TaxMinor {
		return ErrRecord
	}
	if c.CouponMinor > 0 && c.CouponID == "" && !c.ReferralDiscount {
		return ErrRecord
	}
	if c.ReferralDiscount && (c.CouponID != "" || c.CouponMinor <= 0) {
		return ErrRecord
	}
	return nil
}

func (c Capture) Separate() (Separation, error) {
	if err := c.Validate(); err != nil {
		return Separation{}, err
	}
	return Separation{
		GrossSalesMinor:     c.PriceMinor,
		CouponDiscountMinor: c.CouponMinor,
		NetSalesMinor:       c.PriceMinor - c.CouponMinor,
		TaxPayableMinor:     c.TaxMinor,
		ChargedMinor:        c.ChargedMinor,
	}, nil
}

func Scale(currency string) int64 {
	switch currency {
	case "JPY":
		return 1
	case "USD", "GBP":
		return 100
	}
	return 0
}

// Event kinds in the append-only ledger. Coach reward is a separate expense
// bucket; fees and FX differences never net against sales.
const (
	EventPayment       = "payment"
	EventDelivery      = "delivery"
	EventExpiry        = "expiry"
	EventRefund        = "refund"
	EventCouponReturn  = "coupon_return"
	EventTaxAdjustment = "tax_adjustment"
	EventCoachReward   = "coach_reward"
	EventStripeFee     = "stripe_fee"
	EventFXDifference  = "fx_difference"
	EventPayout        = "payout"
	// Issue #1754 §4-3 の補完。chargeback と付随仕訳（売主課税・
	// Wise 手数料・税納付）。集計は internal/accounting が担う。
	EventChargeback = "chargeback"
	EventSellerTax  = "seller_tax"
	EventWiseFee    = "wise_fee"
	EventTaxPayment = "tax_payment"
)

var eventKinds = map[string]bool{
	EventPayment: true, EventDelivery: true, EventExpiry: true,
	EventRefund: true, EventCouponReturn: true, EventTaxAdjustment: true,
	EventCoachReward: true, EventStripeFee: true, EventFXDifference: true,
	EventPayout: true, EventChargeback: true, EventSellerTax: true,
	EventWiseFee: true, EventTaxPayment: true,
}

// RateSourceTTM is the only accepted accounting rate source. A monthly
// pricing rate must never be recorded as an accounting rate.
const RateSourceTTM = "ttm"

// Event is one ledger line. JPYAmount is converted at the TTM of OccurredAt
// (the recognition date), recorded with the rate actually applied.
type Event struct {
	OrderID        string
	Kind           string
	UnitIndex      int // -1 when not unit-scoped
	OccurredAt     time.Time
	Currency       string
	AmountMinor    int64
	TTMRateMicros  int64 // micro-yen per major unit; 1_000_000 for JPY
	RateSource     string
	JPYAmount      int64
	StripeObjectID string // payment / refund / charge id for reconciliation
	ReceivedJPY    int64  // actual yen received, payment events only
	Sign           int64  // -1 only for an fx_difference loss; 0 means +1
	ReasonCode     string // refund / chargeback reason classification
}

func (e Event) Validate() error {
	if e.OrderID == "" || !eventKinds[e.Kind] || e.OccurredAt.IsZero() {
		return ErrRecord
	}
	if Scale(e.Currency) == 0 || e.AmountMinor < 0 {
		return ErrRecord
	}
	if e.RateSource != RateSourceTTM || e.TTMRateMicros <= 0 {
		return ErrRecord
	}
	if e.Currency == "JPY" && e.TTMRateMicros != RateScale {
		return ErrRecord
	}
	jpy, err := ConvertJPY(e.Currency, e.AmountMinor, e.TTMRateMicros)
	if err != nil || jpy != e.JPYAmount {
		return ErrRecord
	}
	if (e.Kind == EventPayment || e.Kind == EventRefund ||
		e.Kind == EventChargeback) && e.StripeObjectID == "" {
		return ErrRecord
	}
	if e.Sign != 0 && e.Sign != 1 && e.Sign != -1 {
		return ErrRecord
	}
	if e.Sign == -1 && e.Kind != EventFXDifference {
		return ErrRecord
	}
	return nil
}

// ConvertJPY converts minor units to whole yen at a TTM rate, round-half-up,
// with exact integer arithmetic.
func ConvertJPY(currency string, amountMinor, ttmRateMicros int64) (int64, error) {
	scale := Scale(currency)
	if scale == 0 || amountMinor < 0 || ttmRateMicros <= 0 {
		return 0, ErrRecord
	}
	// yen = amountMinor/scale * rateMicros/RateScale
	num := new(big.Int).Mul(big.NewInt(amountMinor), big.NewInt(ttmRateMicros))
	den := new(big.Int).Mul(big.NewInt(scale), big.NewInt(RateScale))
	q, r := new(big.Int).QuoRem(num, den, new(big.Int))
	if new(big.Int).Mul(r, big.NewInt(2)).Cmp(den) >= 0 {
		q.Add(q, big.NewInt(1))
	}
	if !q.IsInt64() {
		return 0, ErrRecord
	}
	return q.Int64(), nil
}

// NewEvent builds a validated event, deriving the JPY amount from the TTM.
func NewEvent(orderID, kind string, unitIndex int, occurredAt time.Time,
	currency string, amountMinor, ttmRateMicros int64, stripeObjectID string) (Event, error) {
	jpy, err := ConvertJPY(currency, amountMinor, ttmRateMicros)
	if err != nil {
		return Event{}, err
	}
	e := Event{
		OrderID: orderID, Kind: kind, UnitIndex: unitIndex, OccurredAt: occurredAt,
		Currency: currency, AmountMinor: amountMinor, TTMRateMicros: ttmRateMicros,
		RateSource: RateSourceTTM, JPYAmount: jpy, StripeObjectID: stripeObjectID,
	}
	if err := e.Validate(); err != nil {
		return Event{}, err
	}
	return e, nil
}

// Unit is one premium delivery unit held as deferred revenue until it is
// delivered or expires. Weights follow §6.1 (group = video count, summary
// = 1, denominator 7 for the standard premium shape).
type Unit struct {
	Index           int
	Weight          int64
	AllocationMinor int64  // share of net sales P - C
	Status          string // pending | delivered | expired | refunded
	RecognizedAt    *time.Time
}

// AllocateUnits splits net sales across units by cumulative round-half-up,
// so the allocations always sum to the net sales amount exactly.
func AllocateUnits(netSalesMinor int64, weights []int64) ([]Unit, error) {
	if netSalesMinor < 0 || len(weights) == 0 {
		return nil, ErrRecord
	}
	var total int64
	for _, w := range weights {
		if w <= 0 {
			return nil, ErrRecord
		}
		total += w
	}
	units := make([]Unit, len(weights))
	var cumWeight, cumAlloc int64
	for i, w := range weights {
		cumWeight += w
		cum := roundHalfUpDiv(netSalesMinor*cumWeight, total)
		units[i] = Unit{Index: i, Weight: w, AllocationMinor: cum - cumAlloc, Status: "pending"}
		cumAlloc = cum
	}
	return units, nil
}

func roundHalfUpDiv(num, den int64) int64 {
	q, r := num/den, num%den
	if 2*r >= den {
		q++
	}
	return q
}

// Deferred tracks premium deferred revenue for one order.
type Deferred struct {
	Units           []Unit
	DeferredMinor   int64
	RecognizedMinor int64
	RefundedMinor   int64
}

func NewDeferred(netSalesMinor int64, weights []int64) (Deferred, error) {
	units, err := AllocateUnits(netSalesMinor, weights)
	if err != nil {
		return Deferred{}, err
	}
	return Deferred{Units: units, DeferredMinor: netSalesMinor}, nil
}

// Recognize moves one pending unit from deferred revenue to sales, on
// delivery or on expiry (refund obligation extinguished).
func (d *Deferred) Recognize(unitIndex int, at time.Time, expired bool) error {
	if unitIndex < 0 || unitIndex >= len(d.Units) || at.IsZero() {
		return ErrRecord
	}
	u := &d.Units[unitIndex]
	if u.Status != "pending" {
		return ErrRecord
	}
	if expired {
		u.Status = "expired"
	} else {
		u.Status = "delivered"
	}
	u.RecognizedAt = &at
	d.DeferredMinor -= u.AllocationMinor
	d.RecognizedMinor += u.AllocationMinor
	return nil
}

// RefundUnit draws a refunded pending unit out of deferred revenue. A unit
// already recognized is reversed out of sales instead.
func (d *Deferred) RefundUnit(unitIndex int) error {
	if unitIndex < 0 || unitIndex >= len(d.Units) {
		return ErrRecord
	}
	u := &d.Units[unitIndex]
	switch u.Status {
	case "pending":
		d.DeferredMinor -= u.AllocationMinor
	case "delivered", "expired":
		d.RecognizedMinor -= u.AllocationMinor
	default:
		return ErrRecord
	}
	u.Status = "refunded"
	d.RefundedMinor += u.AllocationMinor
	return nil
}

// StripeLine is one line of a Stripe statement used for reconciliation.
type StripeLine struct {
	ObjectID    string
	Kind        string // payment | refund
	Currency    string
	AmountMinor int64
}

// Reconcile matches ledger payment/refund events against Stripe lines by
// object id, kind, currency and amount. It returns the ids that do not
// match on either side; an empty result means the order reconciles.
func Reconcile(events []Event, lines []StripeLine) []string {
	type key struct{ id, kind string }
	ledger := map[key]Event{}
	for _, e := range events {
		if e.Kind == EventPayment || e.Kind == EventRefund {
			ledger[key{e.StripeObjectID, e.Kind}] = e
		}
	}
	var unmatched []string
	seen := map[key]bool{}
	for _, l := range lines {
		k := key{l.ObjectID, l.Kind}
		seen[k] = true
		e, ok := ledger[k]
		if !ok || e.Currency != l.Currency || e.AmountMinor != l.AmountMinor {
			unmatched = append(unmatched, l.ObjectID)
		}
	}
	for k := range ledger {
		if !seen[k] {
			unmatched = append(unmatched, k.id)
		}
	}
	return unmatched
}

// RetentionUntil returns the earliest deletion date for order, payment,
// refund, coupon and accounting records: at least 6 years from the
// transaction, and for US tax records 7 years from two months after the
// tax period (calendar year) end, whichever is later (§9).
func RetentionUntil(declaredCountry string, contractedAt time.Time) time.Time {
	sixYears := contractedAt.AddDate(6, 0, 0)
	if declaredCountry != "US" {
		return sixYears
	}
	// Two months after 31 Dec is the end of February, clamped, not March;
	// seven years from there lands in February of year+8.
	year := contractedAt.Year() + 8
	day := 28
	if year%4 == 0 && (year%100 != 0 || year%400 == 0) {
		day = 29
	}
	usTax := time.Date(year, time.February, day, 0, 0, 0, 0, contractedAt.Location())
	if usTax.After(sixYears) {
		return usTax
	}
	return sixYears
}
