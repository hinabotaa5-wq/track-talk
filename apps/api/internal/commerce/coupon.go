package commerce

import "math"

type CouponAction string

const (
	ConfirmPending  CouponAction = "confirm_pending"
	ReserveCoupon   CouponAction = "reserve"
	CommitCoupon    CouponAction = "commit"
	ReleaseCoupon   CouponAction = "release"
	RestoreConsumed CouponAction = "restore_consumed"
	ExpireCoupon    CouponAction = "expire"
	CancelCoupon    CouponAction = "cancel"
)

type CouponBalance struct {
	Pending   int64 `json:"pending"`
	Available int64 `json:"available"`
	Reserved  int64 `json:"reserved"`
	Consumed  int64 `json:"consumed"`
	Expired   int64 `json:"expired"`
	Canceled  int64 `json:"canceled"`
}

type CouponEvent struct {
	Record        Record       `json:"record"`
	Action        CouponAction `json:"action"`
	ReservationID string       `json:"reservation_id,omitempty"`
	AmountMinor   int64        `json:"amount_minor"`
}

type couponReservation struct {
	amount int64
	state  CouponAction
}

// CouponLedger is an immutable reducer for ONE coupon and currency. Rebuild it
// from its initial grant and persisted events. Persist accepted event + balances
// + order/capacity reservation in one transaction under the coupon owner's lock.
// The database adapter must enforce unique event IDs/idempotency keys, including
// across competing workers. This reducer is not a replacement for that lock.
type CouponLedger struct {
	balance      CouponBalance
	reservations map[string]couponReservation
	events       map[string]CouponEvent
	ids          map[string]string
}

func NewCouponLedger(pending, available int64) (CouponLedger, error) {
	if pending < 0 || available < 0 || pending > math.MaxInt64-available {
		return CouponLedger{}, ErrContract
	}
	return CouponLedger{
		balance:      CouponBalance{Pending: pending, Available: available},
		reservations: map[string]couponReservation{}, events: map[string]CouponEvent{}, ids: map[string]string{},
	}, nil
}

func (l CouponLedger) Balance() CouponBalance { return l.balance }

func (l CouponLedger) Apply(e CouponEvent) (CouponLedger, error) {
	if l.events == nil || e.Record.Validate() != nil || e.AmountMinor <= 0 {
		return l, ErrContract
	}
	if old, ok := l.events[e.Record.IdempotencyKey]; ok {
		if old == e {
			return l, nil
		}
		return l, ErrConflict
	}
	if _, exists := l.ids[e.Record.ID]; exists {
		return l, ErrConflict
	}
	b := l.balance
	hold, exists := l.reservations[e.ReservationID]
	changeHold := false
	switch e.Action {
	case ReserveCoupon:
		if e.ReservationID == "" || exists || b.Available < e.AmountMinor {
			return l, ErrConflict
		}
		b.Available -= e.AmountMinor
		b.Reserved += e.AmountMinor
		hold = couponReservation{e.AmountMinor, ReserveCoupon}
		changeHold = true
	case CommitCoupon, ReleaseCoupon:
		if !exists || hold.amount != e.AmountMinor {
			return l, ErrConflict
		}
		if hold.state != e.Action {
			if hold.state != ReserveCoupon {
				return l, ErrConflict
			}
			b.Reserved -= hold.amount
			if e.Action == CommitCoupon {
				b.Consumed += hold.amount
			} else {
				b.Available += hold.amount
			}
			hold.state = e.Action
			changeHold = true
		}
	case ConfirmPending, RestoreConsumed, ExpireCoupon, CancelCoupon:
		if e.ReservationID != "" {
			return l, ErrContract
		}
		switch e.Action {
		case ConfirmPending:
			if b.Pending < e.AmountMinor {
				return l, ErrConflict
			}
			b.Pending -= e.AmountMinor
			b.Available += e.AmountMinor
		case RestoreConsumed:
			if b.Consumed < e.AmountMinor {
				return l, ErrConflict
			}
			b.Consumed -= e.AmountMinor
			b.Available += e.AmountMinor
		case ExpireCoupon, CancelCoupon:
			if b.Available < e.AmountMinor {
				return l, ErrConflict
			}
			b.Available -= e.AmountMinor
			if e.Action == ExpireCoupon {
				b.Expired += e.AmountMinor
			} else {
				b.Canceled += e.AmountMinor
			}
		}
	default:
		return l, ErrContract
	}
	// Clone before writing so rejection and speculative transitions cannot mutate
	// a caller's snapshot. Reservation tombstones prevent stale reserve replays.
	next := l
	next.balance = b
	next.reservations = make(map[string]couponReservation, len(l.reservations)+1)
	for key, value := range l.reservations {
		next.reservations[key] = value
	}
	if changeHold {
		next.reservations[e.ReservationID] = hold
	}
	next.events = make(map[string]CouponEvent, len(l.events)+1)
	for key, value := range l.events {
		next.events[key] = value
	}
	next.events[e.Record.IdempotencyKey] = e
	next.ids = make(map[string]string, len(l.ids)+1)
	for key, value := range l.ids {
		next.ids[key] = value
	}
	next.ids[e.Record.ID] = e.Record.IdempotencyKey
	return next, nil
}
