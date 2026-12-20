package commerce

import (
	"errors"
	"fmt"
	"time"
)

// CM-05 coupon foundation (issue #1686, canonical §5.3 and §11.2). Pure
// domain judgments on top of the CM-00 CouponLedger: attribution, pairing,
// pending activation, face/minimum/expiry parameters, reservation holds,
// residence-change clock stops and refund offsets. Adapters persist these
// snapshots and the append-only records atomically under the owner's lock;
// no storage, HTTP or payment side effects happen here. The existing
// domestic JPY flow in internal/httpx keeps its current conditions; this
// package is the shared judgment layer the US flow (and later the domestic
// migration) calls before moving balances through CouponLedger.

var (
	ErrCouponUnusable = errors.New("coupon cannot be used for this order")
	ErrCouponExpired  = errors.New("coupon expired")
)

// CouponCurrency is a billing currency a coupon can be denominated in. GBP is
// deliberately absent: the UK launch is deferred (2026-12-12) and no UK
// coupon may be issued or used.
type CouponCurrency string

const (
	CurrencyJPY CouponCurrency = "JPY"
	CurrencyUSD CouponCurrency = "USD"
)

func (c CouponCurrency) valid() bool { return c == CurrencyJPY || c == CurrencyUSD }

// MinorPerMajor returns minor units per major unit (yen are integral).
func (c CouponCurrency) MinorPerMajor() int64 {
	switch c {
	case CurrencyJPY:
		return 1
	case CurrencyUSD:
		return 100
	}
	return 0
}

// CouponTerms are the issue-time parameters of one coupon. They are fixed at
// grant: later rate, price or tax changes never rewrite an issued coupon.
type CouponTerms struct {
	Currency        CouponCurrency
	DiscountPercent *int16 // nil for fixed-value terms
	FaceMinor       int64  // face value of ONE coupon, minor units
	MinPriceMinor   int64  // minimum order price P, minor units
	ExpiryMonths    int    // calendar months from activation
}

// ReferralDiscountPercent は新規付与の割引率（#2088）。発行済み25%は行の値で保持する。
const ReferralDiscountPercent int16 = 20

func PercentageReferralTerms(currency CouponCurrency) CouponTerms {
	percent := ReferralDiscountPercent
	return CouponTerms{Currency: currency, DiscountPercent: &percent, ExpiryMonths: 6}
}

// JapanCouponTerms describes the legacy split fixed-value terms: ¥1,000 × 2, P ≥ ¥3,000,
// 6 calendar months. It matches the live domestic conditions.
func JapanCouponTerms() CouponTerms {
	return CouponTerms{Currency: CurrencyJPY, FaceMinor: 1000, MinPriceMinor: 3000, ExpiryMonths: 6}
}

// LegacyJapanCouponTerms is the already-issued ¥2,000 × 1 coupon. It stays
// valid as issued (P ≥ ¥3,000, expiry as granted); splitting applies only to
// new grants and a restore/reissue never reduces the face.
func LegacyJapanCouponTerms() CouponTerms {
	return CouponTerms{Currency: CurrencyJPY, FaceMinor: 2000, MinPriceMinor: 3000, ExpiryMonths: 6}
}

// USCouponTerms reconstructs the legacy US fixed-value terms from the adopted monthly
// USD/JPY rate (micro-yen per dollar, CM-01). The pair total is
// max($2, min(half-up to $1 of ¥2,000 ÷ rate, $20)) and one coupon is half
// of it, so the initial rate 160 gives $13 total and $6.50 × 2. The minimum
// order price is fixed at P ≥ $20.00 and expiry is 6 calendar months from
// activation. Exact integer arithmetic; no intermediate rounding.
func USCouponTerms(usdJPYMicro int64) (CouponTerms, error) {
	if usdJPYMicro <= 0 {
		return CouponTerms{}, ErrContract
	}
	// total dollars = half-up(2000 yen / (rate micro-yen per dollar))
	//               = floor((4e9 + rate) / (2*rate))
	total := (4_000_000_000 + usdJPYMicro) / (2 * usdJPYMicro)
	if total < 2 {
		total = 2
	}
	if total > 20 {
		total = 20
	}
	return CouponTerms{
		Currency:      CurrencyUSD,
		FaceMinor:     total * 50, // half of the total, in cents
		MinPriceMinor: 2000,
		ExpiryMonths:  6,
	}, nil
}

// jst is the expiry timezone: a coupon expires at 23:59:59 JST on its
// calendar expiry date (§11.2).
var jst = time.FixedZone("Asia/Tokyo", 9*60*60)

// AddCalendarMonths returns t plus the given calendar months in JST, clamped
// to the last day of a month that has no corresponding day, at 23:59:59 JST.
// It is the coupon expiry date for an activation instant t.
func AddCalendarMonths(t time.Time, months int) time.Time {
	local := t.In(jst)
	year, month, day := local.Date()
	total := int(month) - 1 + months
	year += total / 12
	month = time.Month(total%12 + 1)
	if last := daysIn(year, month); day > last {
		day = last
	}
	return time.Date(year, month, day, 23, 59, 59, 0, jst)
}

func daysIn(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// Attribution is a recorded referral attribution for one new account. It is
// valid for purchases made within 90 days of registration.
type Attribution struct {
	ReferrerID   string
	RefereeID    string
	RegisteredAt time.Time
}

// AttributionWindow is the referral attribution validity (§5.3).
const AttributionWindow = 90 * 24 * time.Hour

// CountsPurchase reports whether a purchase at the given instant counts for
// this attribution. Only new accounts are attributed (the adapter records an
// Attribution only then), self-referral never counts, and a purchase exactly
// at the 90-day boundary is inside the window.
func (a Attribution) CountsPurchase(purchasedAt time.Time) bool {
	if a.ReferrerID == "" || a.RefereeID == "" || a.ReferrerID == a.RefereeID {
		return false
	}
	if purchasedAt.Before(a.RegisteredAt) {
		return false
	}
	return !purchasedAt.After(a.RegisteredAt.Add(AttributionWindow))
}

// ReferralCount is one counted purchase toward a pair. CouponUsed orders
// never count; the adapter must not submit them, and AddCount rejects them.
type ReferralCount struct {
	ID          string
	OrderID     string
	RefereeID   string
	PurchasedAt time.Time
	CouponUsed  bool
}

// CarryoverWindow is how long an unpaired count is carried (§5.3): 12 months
// from the purchase, after which it expires unpaired.
const CarryoverWindow = 365 * 24 * time.Hour

// CouponStatus is the lifecycle of one issued coupon.
type CouponStatus string

const (
	CouponPending   CouponStatus = "pending"
	CouponAvailable CouponStatus = "available"
	CouponReserved  CouponStatus = "reserved"
	CouponUsed      CouponStatus = "used"
	CouponExpired   CouponStatus = "expired"
	CouponCanceled  CouponStatus = "canceled"
)

// ReservationHold is the 30-minute hold placed at Checkout Session creation.
const ReservationHold = 30 * time.Minute

// Coupon is one issued coupon snapshot. BalanceMinor is the spendable
// remainder; a discount larger than the order price leaves the excess in the
// balance. Terms are fixed at grant.
type Coupon struct {
	ID           string
	OwnerID      string
	Terms        CouponTerms
	BalanceMinor int64
	Status       CouponStatus
	PairKey      string // idempotency key of the issuing pair, "" for legacy/manual grants
	IssuedAt     time.Time
	AvailableAt  time.Time // zero while pending
	ExpiresAt    time.Time // zero while pending; set at activation

	// Reservation fields, meaningful only while Status == CouponReserved.
	ReservationID     string
	ReservedOrderID   string
	ReservedMinor     int64
	ReservationEndsAt time.Time

	// ClockStops are residence-currency mismatch intervals (§5.3). An open
	// interval has a zero End.
	ClockStops []ClockStop
	// ExpirySuspended stops expiry entirely while a state-level restriction
	// on expiry/offset is undetermined (§11.2). The adapter sets it from the
	// owner's declared state; it is not a user-controlled flag.
	ExpirySuspended bool
}

// ClockStop is one interval during which the owner's residence currency did
// not match the coupon currency, so the expiry clock was stopped.
type ClockStop struct {
	Start time.Time
	End   time.Time // zero while still stopped
}

// ClockStopCapMonths caps the total stopped time at 12 calendar months,
// across round trips; the cap never resets (§5.3).
const ClockStopCapMonths = 12

// stoppedDuration returns the total stopped time up to now, capped at 12
// calendar months measured from the first stop.
func (c Coupon) stoppedDuration(now time.Time) time.Duration {
	if len(c.ClockStops) == 0 {
		return 0
	}
	var total time.Duration
	first := c.ClockStops[0].Start
	for _, s := range c.ClockStops {
		if s.Start.Before(first) {
			first = s.Start
		}
		end := s.End
		if end.IsZero() || end.After(now) {
			end = now
		}
		if end.After(s.Start) {
			total += end.Sub(s.Start)
		}
	}
	cap := AddCalendarMonths(first, ClockStopCapMonths).Sub(first)
	if total > cap {
		return cap
	}
	return total
}

// EffectiveExpiry is the expiry instant including stopped time. Once the
// 12-month cap is reached the clock runs again even if the owner still
// resides in a mismatched currency.
func (c Coupon) EffectiveExpiry(now time.Time) time.Time {
	if c.ExpiresAt.IsZero() {
		return time.Time{}
	}
	return c.ExpiresAt.Add(c.stoppedDuration(now))
}

// IsExpiredAt reports whether the coupon has expired by now. The expiry
// instant itself (23:59:59 JST) is still valid; one second later is not.
func (c Coupon) IsExpiredAt(now time.Time) bool {
	if c.ExpirySuspended || c.ExpiresAt.IsZero() {
		return false
	}
	return now.After(c.EffectiveExpiry(now))
}

// StartClockStop opens a stop interval when the owner moves to a residence
// whose currency differs from the coupon currency. Starting an already-open
// stop is a no-op (idempotent residence-change replay).
func (c *Coupon) StartClockStop(at time.Time) {
	for _, s := range c.ClockStops {
		if s.End.IsZero() {
			return
		}
	}
	c.ClockStops = append(c.ClockStops, ClockStop{Start: at})
}

// EndClockStop closes the open stop interval when the owner returns to a
// matching-currency residence. Ending with no open stop is a no-op.
func (c *Coupon) EndClockStop(at time.Time) {
	for i := range c.ClockStops {
		if c.ClockStops[i].End.IsZero() {
			if at.After(c.ClockStops[i].Start) {
				c.ClockStops[i].End = at
			} else {
				c.ClockStops[i].End = c.ClockStops[i].Start
			}
			return
		}
	}
}

// Estimate is the pre-checkout quote for using one coupon on one order.
type Estimate struct {
	CouponID      string
	DiscountMinor int64 // C = min(balance, P)
	PriceMinor    int64 // P
}

// EstimateUse validates one-coupon-per-order, owner-only, same-currency and
// minimum-price rules and returns the discount C. It does not mutate the
// coupon. priceMinor is P in the order currency; tax T is added afterwards
// by the caller (A = P − C + T) and never counts toward the minimum.
func (c Coupon) EstimateUse(ownerID string, orderCurrency CouponCurrency, priceMinor int64, orderAlreadyUsesCoupon bool, now time.Time) (Estimate, error) {
	if orderAlreadyUsesCoupon {
		return Estimate{}, fmt.Errorf("%w: one coupon per order", ErrCouponUnusable)
	}
	if ownerID == "" || ownerID != c.OwnerID {
		return Estimate{}, fmt.Errorf("%w: owner only", ErrCouponUnusable)
	}
	if !orderCurrency.valid() || orderCurrency != c.Terms.Currency {
		return Estimate{}, fmt.Errorf("%w: currency mismatch", ErrCouponUnusable)
	}
	if c.Status != CouponAvailable {
		return Estimate{}, fmt.Errorf("%w: status %s", ErrCouponUnusable, c.Status)
	}
	if c.IsExpiredAt(now) {
		return Estimate{}, ErrCouponExpired
	}
	if priceMinor <= 0 || priceMinor < c.Terms.MinPriceMinor {
		return Estimate{}, fmt.Errorf("%w: price below minimum", ErrCouponUnusable)
	}
	discount := min(c.BalanceMinor, priceMinor)
	if c.Terms.DiscountPercent != nil {
		// Percentage is the issued coupon's own rate (20 new / 25 legacy).
		discount = priceMinor * int64(*c.Terms.DiscountPercent) / 100
	}
	if discount <= 0 {
		return Estimate{}, fmt.Errorf("%w: no balance", ErrCouponUnusable)
	}
	return Estimate{CouponID: c.ID, DiscountMinor: discount, PriceMinor: priceMinor}, nil
}

// Reserve places the 30-minute hold for a Checkout Session. The held amount
// leaves the spendable balance; any excess over the price stays in the
// balance. Replaying the same reservation ID for the same order and amount
// is idempotent; a different hold on a reserved coupon conflicts.
func (c *Coupon) Reserve(reservationID, orderID string, est Estimate, now time.Time) error {
	if reservationID == "" || orderID == "" || est.CouponID != c.ID || est.DiscountMinor <= 0 {
		return ErrContract
	}
	if c.Status == CouponReserved {
		if c.ReservationID == reservationID && c.ReservedOrderID == orderID && c.ReservedMinor == est.DiscountMinor {
			return nil
		}
		return ErrConflict
	}
	if c.Status != CouponAvailable {
		return ErrConflict
	}
	if c.Terms.DiscountPercent != nil {
		if est.DiscountMinor != est.PriceMinor*int64(*c.Terms.DiscountPercent)/100 {
			return ErrConflict
		}
	} else if c.BalanceMinor < est.DiscountMinor {
		return ErrConflict
	}
	if c.IsExpiredAt(now) {
		return ErrCouponExpired
	}
	if c.Terms.DiscountPercent == nil {
		c.BalanceMinor -= est.DiscountMinor
	}
	c.Status = CouponReserved
	c.ReservationID = reservationID
	c.ReservedOrderID = orderID
	c.ReservedMinor = est.DiscountMinor
	c.ReservationEndsAt = now.Add(ReservationHold)
	return nil
}

// Commit consumes the held amount when payment succeeds. A remaining balance
// returns to available (unless expired); a fully consumed coupon is used.
// Replaying a commit of the same reservation after it consumed is a no-op
// only while the coupon still records that reservation.
func (c *Coupon) Commit(reservationID string, now time.Time) error {
	if c.Status == CouponUsed && c.ReservationID == reservationID && reservationID != "" {
		return nil
	}
	if c.Status != CouponReserved || c.ReservationID != reservationID {
		return ErrConflict
	}
	c.ReservedMinor = 0
	c.ReservationEndsAt = time.Time{}
	if c.BalanceMinor > 0 && !c.IsExpiredAt(now) {
		c.Status = CouponAvailable
		c.ReservationID = ""
		c.ReservedOrderID = ""
		return nil
	}
	if c.BalanceMinor > 0 {
		// The remainder expired during the hold; it does not revive.
		c.BalanceMinor = 0
		c.Status = CouponExpired
		return nil
	}
	c.Status = CouponUsed
	return nil
}

// Release returns the held amount to the balance when the session expires or
// the buyer leaves. If the coupon expired during the hold, the returned
// amount expires instead of reviving (the adapter may reissue for
// operator/coach-caused endings, mirroring the domestic rule).
func (c *Coupon) Release(reservationID string, now time.Time) error {
	if c.Status != CouponReserved || c.ReservationID != reservationID {
		return ErrConflict
	}
	if c.Terms.DiscountPercent == nil {
		c.BalanceMinor += c.ReservedMinor
	}
	c.ReservedMinor = 0
	c.ReservationID = ""
	c.ReservedOrderID = ""
	c.ReservationEndsAt = time.Time{}
	if c.IsExpiredAt(now) {
		c.BalanceMinor = 0
		c.Status = CouponExpired
		return nil
	}
	c.Status = CouponAvailable
	return nil
}

// ExpireReservation releases a hold whose 30 minutes have elapsed. It reports
// whether a release happened. The boundary instant is still held.
func (c *Coupon) ExpireReservation(now time.Time) bool {
	if c.Status != CouponReserved || !now.After(c.ReservationEndsAt) {
		return false
	}
	_ = c.Release(c.ReservationID, now)
	return true
}

// Expire moves an available coupon past its effective expiry to expired.
// Pending coupons have no expiry clock yet and reserved coupons settle
// through Commit/Release. It reports whether the coupon expired.
func (c *Coupon) Expire(now time.Time) bool {
	if c.Status != CouponAvailable || !c.IsExpiredAt(now) {
		return false
	}
	c.BalanceMinor = 0
	c.Status = CouponExpired
	return true
}

// RestoreOffset returns a refund-offset amount to the balance (§5.3 相殺):
// the amount the refund engine (CM-06) determined was coupon-funded. The
// balance never exceeds the face, so a legacy ¥2,000 coupon is never reduced
// or inflated by a restore. A used coupon with a restored amount becomes
// available again unless it has expired, in which case the caller decides
// on reissue (operator/coach-caused) or cash substitution.
func (c *Coupon) RestoreOffset(amountMinor int64, now time.Time) error {
	if amountMinor <= 0 {
		return ErrContract
	}
	switch c.Status {
	case CouponAvailable, CouponUsed:
	default:
		return ErrConflict
	}
	if c.Terms.DiscountPercent == nil {
		c.BalanceMinor = min(c.BalanceMinor+amountMinor, c.Terms.FaceMinor)
	}
	if c.IsExpiredAt(now) {
		c.BalanceMinor = 0
		c.Status = CouponExpired
		return ErrCouponExpired
	}
	if c.Terms.DiscountPercent != nil {
		c.ReservationID, c.ReservedOrderID = "", ""
	}
	c.Status = CouponAvailable
	return nil
}

// ReissueExpired creates the replacement coupon for one that expired during
// an operator/coach-caused ending. The face and terms carry over unchanged
// (¥2,000 stays ¥2,000) and the new expiry is 6 calendar months from now.
func ReissueExpired(old Coupon, newID string, now time.Time) (Coupon, error) {
	if old.Status != CouponExpired || newID == "" {
		return Coupon{}, ErrConflict
	}
	return Coupon{
		ID:           newID,
		OwnerID:      old.OwnerID,
		Terms:        old.Terms,
		BalanceMinor: old.Terms.FaceMinor,
		Status:       CouponAvailable,
		IssuedAt:     now,
		AvailableAt:  now,
		ExpiresAt:    AddCalendarMonths(now, old.Terms.ExpiryMonths),
	}, nil
}

// Pair is a formed referral pair and its pending coupons.
type Pair struct {
	Key       string // idempotency key: referrer ID + pair sequence
	Seq       int
	Counts    [2]ReferralCount
	Coupons   []Coupon
	Formed    time.Time
	Active    bool // coupons activated
	Dissolved bool // pair dissolved before activation (A06 persistence)
}

// ReferralProgram is the per-referrer pairing state. Counts that have not
// paired carry over for 12 months; every two counts form a pair and issue
// its pending coupons. All transitions are idempotent by count/order ID so
// webhook replays cannot double-issue.
type ReferralProgram struct {
	ReferrerID string
	Terms      CouponTerms // terms for new grants, fixed by residence at pair formation
	unpaired   []ReferralCount
	pairs      []*Pair
	seen       map[string]bool // count IDs and order IDs already accepted
	nextSeq    int
}

// NewReferralProgram starts pairing for one referrer. terms are the grant
// terms for pairs formed while the referrer resides in that currency; the
// adapter passes PercentageReferralTerms at pair formation
// time by updating Terms before AddCount.
func NewReferralProgram(referrerID string, terms CouponTerms) *ReferralProgram {
	return &ReferralProgram{ReferrerID: referrerID, Terms: terms, seen: map[string]bool{}, nextSeq: 1}
}

// Unpaired returns the counts still waiting for a partner.
func (p *ReferralProgram) Unpaired() []ReferralCount {
	return append([]ReferralCount(nil), p.unpaired...)
}

// Pairs returns the formed pairs in sequence order.
func (p *ReferralProgram) Pairs() []*Pair { return p.pairs }

// AddCount accepts one counted purchase. It returns the pair formed by this
// count, or nil if the count is carried over. Replays of the same count or
// order return the already-formed pair (or nil) without changing state.
// Counts older than the 12-month carryover at acceptance time, and unpaired
// counts that have aged out, are dropped before pairing.
func (p *ReferralProgram) AddCount(count ReferralCount, now time.Time) (*Pair, error) {
	if count.ID == "" || count.OrderID == "" || count.PurchasedAt.IsZero() {
		return nil, ErrContract
	}
	if count.CouponUsed {
		return nil, fmt.Errorf("%w: coupon orders do not count", ErrCouponUnusable)
	}
	if p.seen[count.ID] || p.seen["order:"+count.OrderID] {
		for _, pair := range p.pairs {
			if pair.Counts[0].ID == count.ID || pair.Counts[1].ID == count.ID ||
				pair.Counts[0].OrderID == count.OrderID || pair.Counts[1].OrderID == count.OrderID {
				return pair, nil
			}
		}
		return nil, nil
	}
	p.seen[count.ID] = true
	p.seen["order:"+count.OrderID] = true
	// Drop carried counts whose 12 months have elapsed.
	kept := p.unpaired[:0]
	for _, u := range p.unpaired {
		if !now.After(u.PurchasedAt.Add(CarryoverWindow)) {
			kept = append(kept, u)
		}
	}
	p.unpaired = kept
	if now.After(count.PurchasedAt.Add(CarryoverWindow)) {
		return nil, nil // already aged out; recorded as seen, never pairs
	}
	p.unpaired = append(p.unpaired, count)
	return p.formFromCarryover(now)
}

// OrderOutcome is what the adapter reports about one counted order for
// pending activation: when provision completed, how many units were actually
// provided, and whether the order was canceled/refunded.
type OrderOutcome struct {
	OrderID              string
	ProvisionCompletedAt time.Time // zero while not completed
	ProvidedUnits        int
	Canceled             bool
}

// QualityClaimWindow is the 14-day quality claim period after provision
// completion that must elapse before pending coupons activate (§5.3).
const QualityClaimWindow = 14 * 24 * time.Hour

// EvaluatePair advances one pair from the outcomes of its two orders:
//
//   - If either order was canceled before activation, or completed with zero
//     provided units, that count is removed and the pair dissolves: the
//     pending coupons are canceled and the surviving count returns to the
//     unpaired carryover with its original 12-month deadline. It returns
//     dissolved=true.
//   - If both orders completed provision with at least one provided unit and
//     14 days have elapsed since each completion, the coupons activate
//     together with expiry 6 calendar months from activation.
//   - Otherwise the pair stays pending.
//
// Evaluating an already-active or dissolved pair is a no-op.
func (p *ReferralProgram) EvaluatePair(pair *Pair, outcomes [2]OrderOutcome, now time.Time) (dissolved bool, err error) {
	if pair == nil {
		return false, ErrContract
	}
	if pair.Active || pair.Dissolved {
		return false, nil
	}
	byOrder := map[string]OrderOutcome{outcomes[0].OrderID: outcomes[0], outcomes[1].OrderID: outcomes[1]}
	removedCount := 0
	var survivor *ReferralCount
	ready := true
	for i, count := range pair.Counts {
		outcome, ok := byOrder[count.OrderID]
		if !ok {
			return false, ErrContract
		}
		removed := outcome.Canceled ||
			(!outcome.ProvisionCompletedAt.IsZero() && outcome.ProvidedUnits == 0)
		if removed {
			removedCount++
			other := pair.Counts[1-i]
			survivor = &other
			ready = false
			continue
		}
		if outcome.ProvisionCompletedAt.IsZero() ||
			now.Before(outcome.ProvisionCompletedAt.Add(QualityClaimWindow)) {
			ready = false
		}
	}
	if survivor != nil {
		pair.Dissolved = true
		for i := range pair.Coupons {
			pair.Coupons[i].Status = CouponCanceled
			pair.Coupons[i].BalanceMinor = 0
		}
		// The surviving count may pair again; its seen marks stay so the same
		// purchase cannot be submitted twice, but pairing uses the carried
		// copy directly.
		if removedCount == 1 && !now.After(survivor.PurchasedAt.Add(CarryoverWindow)) {
			p.unpaired = append([]ReferralCount{*survivor}, p.unpaired...)
			if len(p.unpaired) >= 2 {
				// Form the next pair immediately from the carryover head.
				_, err := p.formFromCarryover(now)
				if err != nil {
					return true, err
				}
			}
		}
		return true, nil
	}
	if !ready {
		return false, nil
	}
	for i := range pair.Coupons {
		pair.Coupons[i].Status = CouponAvailable
		pair.Coupons[i].AvailableAt = now
		pair.Coupons[i].ExpiresAt = AddCalendarMonths(now, pair.Coupons[i].Terms.ExpiryMonths)
	}
	pair.Active = true
	return false, nil
}

// formFromCarryover pairs the two oldest unpaired counts, if any.
func (p *ReferralProgram) formFromCarryover(now time.Time) (*Pair, error) {
	if len(p.unpaired) < 2 {
		return nil, nil
	}
	first, second := p.unpaired[0], p.unpaired[1]
	p.unpaired = p.unpaired[2:]
	pair := &Pair{
		Key:    fmt.Sprintf("%s#%d", p.ReferrerID, p.nextSeq),
		Seq:    p.nextSeq,
		Counts: [2]ReferralCount{first, second},
		Formed: now,
	}
	p.nextSeq++
	couponCount := 2
	if p.Terms.DiscountPercent != nil {
		couponCount = 1
	}
	pair.Coupons = make([]Coupon, couponCount)
	for i := range pair.Coupons {
		pair.Coupons[i] = Coupon{
			ID:           fmt.Sprintf("%s-%d", pair.Key, i+1),
			OwnerID:      p.ReferrerID,
			Terms:        p.Terms,
			BalanceMinor: p.Terms.FaceMinor,
			Status:       CouponPending,
			PairKey:      pair.Key,
			IssuedAt:     now,
		}
	}
	p.pairs = append(p.pairs, pair)
	return pair, nil
}

// OnSourceRefundAfterActivation handles a refund/chargeback of a counted
// order after activation (§11.2): one unused coupon of the pair expires;
// a used coupon is never recovered from the referrer (fraud excepted, which
// the adapter handles outside this judgment). It reports whether a coupon
// was expired. Replays after both coupons are settled change nothing.
func (p *ReferralProgram) OnSourceRefundAfterActivation(pair *Pair, now time.Time) bool {
	if pair == nil || !pair.Active {
		return false
	}
	for i := range pair.Coupons {
		c := &pair.Coupons[i]
		if c.Status == CouponAvailable {
			c.BalanceMinor = 0
			c.Status = CouponExpired
			return true
		}
	}
	return false
}

// CloseAccountCoupons expires every unused coupon at account closure (§5.3).
// Amounts that would return through statutory cancellation or quality
// refunds are substituted in cash by the caller, not revived here.
func CloseAccountCoupons(coupons []*Coupon) int {
	n := 0
	for _, c := range coupons {
		if c == nil {
			continue
		}
		switch c.Status {
		case CouponPending, CouponAvailable:
			c.BalanceMinor = 0
			c.Status = CouponExpired
			n++
		}
	}
	return n
}
