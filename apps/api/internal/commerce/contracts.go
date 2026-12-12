package commerce

import (
	"errors"
	"time"
)

var ErrContract = errors.New("invalid commerce contract")
var ErrConflict = errors.New("commerce event conflict")

// Flag deliberately distinguishes missing input from a known false value.
type Flag uint8

const (
	Unknown Flag = iota
	No
	Yes
)

type ActorKind string

const (
	ActorUser     ActorKind = "user"
	ActorCoach    ActorKind = "coach"
	ActorOperator ActorKind = "operator"
	ActorSystem   ActorKind = "system"
)

// Record is append-only. IDs are opaque references, never names, DOB or health
// information. Corrections append a new record referencing ReversesEventID.
// At is the server-recorded instant; adapters serialize it as RFC3339 in UTC.
type Record struct {
	ID              string    `json:"id"`
	IdempotencyKey  string    `json:"idempotency_key"`
	ReasonCode      string    `json:"reason_code"`
	ActorKind       ActorKind `json:"actor_kind"`
	ActorID         string    `json:"actor_id"`
	At              time.Time `json:"at"`
	RefundID        string    `json:"refund_id,omitempty"`
	CouponID        string    `json:"coupon_id,omitempty"`
	TaxAdjustmentID string    `json:"tax_adjustment_id,omitempty"`
	ReversesEventID string    `json:"reverses_event_id,omitempty"`
}

func (r Record) Validate() error {
	if r.ID == "" || r.IdempotencyKey == "" || r.ReasonCode == "" || r.ActorID == "" || r.At.IsZero() {
		return ErrContract
	}
	switch r.ActorKind {
	case ActorUser, ActorCoach, ActorOperator, ActorSystem:
		return nil
	}
	return ErrContract
}

type Aggregate string

const (
	Sales    Aggregate = "sales"
	Referral Aggregate = "referral"
	Capacity Aggregate = "capacity"
	Reward   Aggregate = "reward"
)

type OrderFlags struct {
	IsTest Flag `json:"is_test"`
}

// EligibleFor is the shared filter for all four aggregation boundaries.
// Missing classification and unknown aggregation categories fail closed.
func (o OrderFlags) EligibleFor(kind Aggregate) bool {
	if o.IsTest != No {
		return false
	}
	switch kind {
	case Sales, Referral, Capacity, Reward:
		return true
	}
	return false
}

// SaleInputs are inputs, not deployment configuration. ReleaseReady is the
// conjunction of the required US launch checks owned by downstream issues.
// Price approval and DMCA registration are not launch gates (operator decision).
// These inputs gate new registration/purchase only, never existing fulfillment.
type SaleInputs struct {
	PurchaseSwitch Flag `json:"purchase_switch"`
	ReleaseReady   Flag `json:"release_ready"`
	Tier1Stopped   Flag `json:"tier1_stopped"`
}

func (s SaleInputs) CanSell() bool {
	return s.PurchaseSwitch == Yes && s.ReleaseReady == Yes && s.Tier1Stopped == No
}

// RequiredFlagsReady computes a conjunction without silently treating an absent
// check as ready. The manifest is versioned by the downstream launch contract;
// an empty or duplicated manifest is invalid. Extra supplied flags do not count.
func RequiredFlagsReady(required []string, supplied map[string]Flag) Flag {
	if len(required) == 0 {
		return Unknown
	}
	seen := make(map[string]bool, len(required))
	for _, key := range required {
		if key == "" || seen[key] {
			return Unknown
		}
		seen[key] = true
	}
	result := Yes
	for _, key := range required {
		switch supplied[key] {
		case No:
			result = No
		case Yes:
		default:
			return Unknown
		}
	}
	return result
}
