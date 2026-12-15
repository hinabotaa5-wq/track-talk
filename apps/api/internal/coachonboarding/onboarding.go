// Package coachonboarding holds the domain rules for CM-10: base-currency
// price applications and their approval procedure, other-currency previews,
// coach qualification and reception state, capacity display, the US daily
// listing rotation, and the separation between "qualified to sell" and
// "purchasable right now".
//
// Persistence, HTTP handlers, and screens are adapters around these rules.
// The existing price application storage and approval flow (CM-02) remain
// the system of record; this package decides what those records mean.
package coachonboarding

import (
	"errors"
	"sort"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/baseprice"
)

// Plan is a sellable product. Premium is up to five videos in theme groups plus
// one overall summary; it is never a subscription.
type Plan string

const (
	PlanStandard Plan = "standard"
	PlanPremium  Plan = "premium"
)

func (p Plan) Valid() bool { return p == PlanStandard || p == PlanPremium }

// ApplicationStatus is the lifecycle of one coach price application.
type ApplicationStatus string

const (
	StatusPending    ApplicationStatus = "pending"
	StatusApproved   ApplicationStatus = "approved"
	StatusApplied    ApplicationStatus = "applied"
	StatusRejected   ApplicationStatus = "rejected"
	StatusWithdrawn  ApplicationStatus = "withdrawn"
	StatusSuperseded ApplicationStatus = "superseded"
)

// Actor identifies who performs a price-application transition.
type Actor string

const (
	ActorCoach  Actor = "coach"
	ActorAdmin  Actor = "admin"
	ActorSystem Actor = "system"
)

var ErrTransition = errors.New("invalid price application transition")

// ValidateTransition encodes the approval procedure. A coach applies and
// may withdraw or rewrite only while pending. Only the operator approves
// or rejects a pending application; rejection never touches the effective
// price or an already approved application, and the coach may reapply
// immediately. An approved application becomes applied by the system once
// its switching condition is met, and a newer approval supersedes an
// approved-but-not-yet-applied application.
func ValidateTransition(from, to ApplicationStatus, actor Actor) error {
	allowed := false
	switch {
	case from == StatusPending && to == StatusPending && actor == ActorCoach:
		allowed = true // rewrite of a pending application
	case from == StatusPending && to == StatusWithdrawn && actor == ActorCoach:
		allowed = true
	case from == StatusPending && to == StatusApproved && actor == ActorAdmin:
		allowed = true
	case from == StatusPending && to == StatusRejected && actor == ActorAdmin:
		allowed = true
	case from == StatusApproved && to == StatusApplied && actor == ActorSystem:
		allowed = true
	case from == StatusApproved && to == StatusSuperseded && actor == ActorSystem:
		allowed = true
	}
	if !allowed {
		return ErrTransition
	}
	return nil
}

// PriceApplication is one coach-set base-currency price awaiting or having
// received operator approval. The coach decides the base currency and
// amount and may change it freely through a new application.
type PriceApplication struct {
	Plan       Plan
	Price      baseprice.Price
	Status     ApplicationStatus
	ApprovedAt *time.Time
}

// EffectiveBasePrice returns the base price that a new order placed now
// must use. An approved application takes effect only after the orders
// that were in progress at approval time have all finished
// (activeOrdersRemaining == 0); until then new orders keep the current
// price. Pending, rejected, withdrawn, and superseded applications never
// change the price. Orders already placed keep their own snapshot and are
// never repriced.
func EffectiveBasePrice(current *baseprice.Price, approved *PriceApplication, activeOrdersRemaining int) *baseprice.Price {
	if approved != nil && approved.Status == StatusApplied {
		price := approved.Price
		return &price
	}
	if approved != nil && approved.Status == StatusApproved && activeOrdersRemaining <= 0 {
		price := approved.Price
		return &price
	}
	return current
}

// NewOrderQuote prices a new order in the buyer's billing country using
// the effective base price and the adopted monthly rates.
func NewOrderQuote(plan Plan, current *baseprice.Price, approved *PriceApplication, activeOrdersRemaining int, country string, rates baseprice.Rates, elliotException bool) (baseprice.Quote, error) {
	return baseprice.Calculate(string(plan), EffectiveBasePrice(current, approved, activeOrdersRemaining), country, rates, elliotException)
}

// Preview converts a candidate base price into the billing currencies a
// buyer can actually be charged in (JPY for Japan, USD for the US) using
// the adopted monthly rates. It is exactly the CM-02 calculation, so the
// preview a coach sees while applying matches the price a new order
// would be quoted. GBP is a base currency only; UK billing is deferred,
// so no GBP preview is produced.
func Preview(plan Plan, price baseprice.Price, rates baseprice.Rates, elliotException bool) (map[string]baseprice.Quote, error) {
	if !plan.Valid() {
		return nil, baseprice.ErrPrice
	}
	if err := baseprice.Validate(string(plan), price); err != nil {
		return nil, err
	}
	out := make(map[string]baseprice.Quote, 2)
	for _, country := range []string{"JP", "US"} {
		quote, err := baseprice.Calculate(string(plan), &price, country, rates, elliotException)
		if err != nil {
			return nil, err
		}
		out[country] = quote
	}
	return out, nil
}

// Coach is the qualification and reception state of one coach. It carries
// no personal data beyond the coach ID.
type Coach struct {
	ID string
	// ApprovedAt is when the operator approved the coach. The US listing
	// rotation is ordered by this time.
	ApprovedAt *time.Time
	// Registered means the coach account and profile exist and are approved.
	Registered bool
	// StandardPriceSet means an effective single-review base price exists.
	// A coach who has not decided a price yet simply has none; no
	// substitute price is invented.
	StandardPriceSet bool
	// Consent means the current coach terms are agreed.
	Consent bool
	// ReceptionOn is the coach's own on-duty switch.
	ReceptionOn bool
	// PayoutReady means a payout destination is registered.
	PayoutReady bool
	// TaxDetermined means work location and tax status are determined.
	TaxDetermined bool
	// PremiumPriceSet and PremiumRewardRateSet gate premium sales only.
	PremiumPriceSet      bool
	PremiumRewardRateSet bool
	// CapacityLimit is the maximum concurrent single reviews the coach
	// accepts. Zero or less means no capacity limit is configured.
	CapacityLimit int
	// ActiveSingles is the number of single reviews currently occupying
	// capacity.
	ActiveSingles int
}

// MissingQualifications lists why a coach is not qualified to sell single
// reviews, in a stable order. An empty result means qualified.
func MissingQualifications(c Coach) []string {
	var missing []string
	if !c.Registered {
		missing = append(missing, "registration")
	}
	if !c.StandardPriceSet {
		missing = append(missing, "standard_price")
	}
	if !c.Consent {
		missing = append(missing, "consent")
	}
	if !c.ReceptionOn {
		missing = append(missing, "reception_off")
	}
	if !c.PayoutReady {
		missing = append(missing, "payout")
	}
	if !c.TaxDetermined {
		missing = append(missing, "tax")
	}
	return missing
}

// Sellable reports whether the coach is qualified to sell: registered,
// single price decided, consent current, reception on, payout ready, and
// tax status determined. Capacity does not affect qualification.
func Sellable(c Coach) bool { return len(MissingQualifications(c)) == 0 }

// LaunchGateMissing lists what blocks the US launch for one of the seven
// accepted coaches. Coach prices are decided by the coaches themselves
// and are not a launch gate (operator decision, 2026-12-12): a coach
// whose price is undecided is simply not purchasable yet. Premium
// readiness and the reception switch are likewise not launch gates.
// Registration, consent, payout destination, and tax determination are.
func LaunchGateMissing(c Coach) []string {
	var missing []string
	if !c.Registered {
		missing = append(missing, "registration")
	}
	if !c.Consent {
		missing = append(missing, "consent")
	}
	if !c.PayoutReady {
		missing = append(missing, "payout")
	}
	if !c.TaxDetermined {
		missing = append(missing, "tax")
	}
	return missing
}

// LaunchReady reports whether every required coach clears the launch
// gate, with per-coach missing items for those who do not. A required
// coach absent from the list blocks the launch.
func LaunchReady(coaches []Coach, requiredIDs []string) (bool, map[string][]string) {
	byID := make(map[string]Coach, len(coaches))
	for _, c := range coaches {
		byID[c.ID] = c
	}
	missing := map[string][]string{}
	for _, id := range requiredIDs {
		c, ok := byID[id]
		if !ok {
			missing[id] = []string{"registration"}
			continue
		}
		if m := LaunchGateMissing(c); len(m) > 0 {
			missing[id] = m
		}
	}
	return len(missing) == 0, missing
}

// CapacityFull reports whether the coach's single-review capacity is
// exhausted. An unconfigured limit never fills.
func CapacityFull(c Coach) bool {
	return c.CapacityLimit > 0 && c.ActiveSingles >= c.CapacityLimit
}

// Entry is the display state of one coach in a listing. Qualification
// (Sellable) and current purchasability are separate: a qualified coach
// whose capacity is full stays listed with the single-review purchase
// disabled, while premium remains purchasable with a queue notice.
type Entry struct {
	CoachID string
	// Sellable is the current qualification state.
	Sellable bool
	// StandardPurchasable is true only when qualified and capacity remains.
	StandardPurchasable bool
	// PremiumListed is true only when qualified and premium price and
	// reward rate are both decided. Undecided premium is not listed.
	PremiumListed bool
	// PremiumPurchasable follows PremiumListed; capacity does not block
	// premium purchase.
	PremiumPurchasable bool
	// PremiumQueueNotice warns that submission may wait for capacity.
	PremiumQueueNotice bool
	// CapacityFull mirrors the capacity state behind the display.
	CapacityFull bool
	// Reason is the first qualification gap, or "capacity_full" when the
	// coach is qualified but single reviews cannot be bought right now.
	Reason string
}

// Display derives the listing entry for one coach from current state.
func Display(c Coach) Entry {
	entry := Entry{CoachID: c.ID, CapacityFull: CapacityFull(c)}
	missing := MissingQualifications(c)
	entry.Sellable = len(missing) == 0
	if !entry.Sellable {
		entry.Reason = missing[0]
		return entry
	}
	entry.StandardPurchasable = !entry.CapacityFull
	if entry.CapacityFull {
		entry.Reason = "capacity_full"
	}
	entry.PremiumListed = c.PremiumPriceSet && c.PremiumRewardRateSet
	entry.PremiumPurchasable = entry.PremiumListed
	entry.PremiumQueueNotice = entry.PremiumListed && entry.CapacityFull
	return entry
}

var jst = time.FixedZone("JST", 9*60*60)

func jstDate(t time.Time) time.Time {
	y, m, d := t.In(jst).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, jst)
}

// RotateUSOrder returns the US listing order for the JST calendar day of
// on: qualified coaches (reception on and all conditions met, capacity
// full included) sorted by approval time, ties by coach ID, rotated left
// by the number of days since the US launch date modulo the number of
// qualified coaches. With no qualified coach the listing is empty.
func RotateUSOrder(coaches []Coach, launchDate, on time.Time) []Coach {
	qualified := make([]Coach, 0, len(coaches))
	for _, c := range coaches {
		if Sellable(c) {
			qualified = append(qualified, c)
		}
	}
	sort.Slice(qualified, func(i, j int) bool {
		a, b := qualified[i], qualified[j]
		switch {
		case a.ApprovedAt == nil && b.ApprovedAt == nil:
		case a.ApprovedAt == nil:
			return false
		case b.ApprovedAt == nil:
			return true
		case !a.ApprovedAt.Equal(*b.ApprovedAt):
			return a.ApprovedAt.Before(*b.ApprovedAt)
		}
		return a.ID < b.ID
	})
	n := len(qualified)
	if n == 0 {
		return qualified
	}
	days := int(jstDate(on).Sub(jstDate(launchDate)) / (24 * time.Hour))
	if days < 0 {
		days = 0
	}
	offset := days % n
	out := make([]Coach, 0, n)
	out = append(out, qualified[offset:]...)
	out = append(out, qualified[:offset]...)
	return out
}

// BuildUSListing combines the JST 0:00 snapshot with current state. The
// snapshot fixes membership and order for the day: a coach who loses
// qualification during the day keeps their place but immediately becomes
// unpurchasable, and a coach who gains qualification during the day
// appears only from the next day's snapshot.
func BuildUSListing(snapshot, current []Coach, launchDate, on time.Time) []Entry {
	currentByID := make(map[string]Coach, len(current))
	for _, c := range current {
		currentByID[c.ID] = c
	}
	ordered := RotateUSOrder(snapshot, launchDate, on)
	entries := make([]Entry, 0, len(ordered))
	for _, snap := range ordered {
		now, ok := currentByID[snap.ID]
		if !ok {
			entries = append(entries, Entry{CoachID: snap.ID, Reason: "qualification_lost"})
			continue
		}
		entries = append(entries, Display(now))
	}
	return entries
}
