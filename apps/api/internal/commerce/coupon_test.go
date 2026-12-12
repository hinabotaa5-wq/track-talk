package commerce

import (
	"math"
	"testing"
)

func couponEvent(id string, action CouponAction, reservation string, amount int64) CouponEvent {
	return CouponEvent{Record: record(id, epoch), Action: action, ReservationID: reservation, AmountMinor: amount}
}

func applyCoupon(t *testing.T, l CouponLedger, e CouponEvent) CouponLedger {
	t.Helper()
	next, err := l.Apply(e)
	if err != nil {
		t.Fatalf("%s: %v", e.Action, err)
	}
	return next
}

func TestCouponReservationIdempotency(t *testing.T) {
	for _, finish := range []CouponAction{CommitCoupon, ReleaseCoupon} {
		t.Run(string(finish), func(t *testing.T) {
			initial, err := NewCouponLedger(0, 1300)
			if err != nil {
				t.Fatal(err)
			}
			reserve := couponEvent("reserve", ReserveCoupon, "checkout", 650)
			l := applyCoupon(t, initial, reserve)
			if l.Balance() != (CouponBalance{Available: 650, Reserved: 650}) {
				t.Fatal(l.Balance())
			}
			l = applyCoupon(t, l, reserve)
			complete := couponEvent("complete", finish, "checkout", 650)
			l = applyCoupon(t, l, complete)
			before := l.Balance()
			l = applyCoupon(t, l, complete)
			l = applyCoupon(t, l, reserve) // late checkout retry cannot recreate a hold
			l = applyCoupon(t, l, couponEvent("semantic-retry", finish, "checkout", 650))
			if l.Balance() != before {
				t.Fatal("duplicate changed balance", l.Balance(), before)
			}
			if finish == CommitCoupon && before != (CouponBalance{Available: 650, Consumed: 650}) {
				t.Fatal(before)
			}
			if finish == ReleaseCoupon && before != (CouponBalance{Available: 1300}) {
				t.Fatal(before)
			}
			if initial.Balance() != (CouponBalance{Available: 1300}) {
				t.Fatal("input snapshot mutated")
			}
			opposite := CommitCoupon
			if finish == CommitCoupon {
				opposite = ReleaseCoupon
			}
			if _, err := l.Apply(couponEvent("opposite", opposite, "checkout", 650)); err == nil {
				t.Fatal("commit/release race both succeeded")
			}
			if _, err := l.Apply(couponEvent("stale", ReserveCoupon, "checkout", 650)); err == nil {
				t.Fatal("reservation tombstone reused")
			}
			if _, err := l.Apply(couponEvent("wrong-amount", finish, "checkout", 1)); err == nil {
				t.Fatal("changed amount accepted")
			}
		})
	}
}

func TestCouponBalancesAndConflicts(t *testing.T) {
	l, err := NewCouponLedger(1300, 0)
	if err != nil {
		t.Fatal(err)
	}
	steps := []struct {
		event CouponEvent
		want  CouponBalance
	}{
		{couponEvent("pending", ConfirmPending, "", 650), CouponBalance{Pending: 650, Available: 650}},
		{couponEvent("reserve", ReserveCoupon, "hold", 650), CouponBalance{Pending: 650, Reserved: 650}},
		{couponEvent("commit", CommitCoupon, "hold", 650), CouponBalance{Pending: 650, Consumed: 650}},
		{couponEvent("restore", RestoreConsumed, "", 200), CouponBalance{Pending: 650, Available: 200, Consumed: 450}},
		{couponEvent("expire", ExpireCoupon, "", 100), CouponBalance{Pending: 650, Available: 100, Consumed: 450, Expired: 100}},
		{couponEvent("cancel", CancelCoupon, "", 100), CouponBalance{Pending: 650, Consumed: 450, Expired: 100, Canceled: 100}},
	}
	for _, step := range steps {
		l = applyCoupon(t, l, step.event)
		if l.Balance() != step.want {
			t.Fatalf("%s: %+v want %+v", step.event.Action, l.Balance(), step.want)
		}
		duplicate := applyCoupon(t, l, step.event)
		if duplicate.Balance() != step.want {
			t.Fatal("duplicate balance transfer")
		}
	}
	conflict := steps[0].event
	conflict.AmountMinor++
	idReuse := couponEvent("pending", ConfirmPending, "", 1)
	idReuse.Record.IdempotencyKey = "new-key"
	invalidRecord := couponEvent("invalid", ConfirmPending, "", 1)
	invalidRecord.Record.ActorID = ""
	for _, bad := range []CouponEvent{
		conflict, idReuse, invalidRecord,
		couponEvent("overdraw", ReserveCoupon, "other", 1),
		couponEvent("overconfirm", ConfirmPending, "", 651),
		couponEvent("overrestore", RestoreConsumed, "", 451),
		couponEvent("overexpire", ExpireCoupon, "", 1),
		couponEvent("overcancel", CancelCoupon, "", 1),
		couponEvent("unknown", "unknown", "", 1),
		couponEvent("missing-reservation", ReserveCoupon, "", 1),
		couponEvent("unknown-reservation", ReleaseCoupon, "missing", 1),
		couponEvent("negative", ConfirmPending, "", -1),
		couponEvent("zero", ConfirmPending, "", 0),
		couponEvent("wrong-scope", ConfirmPending, "hold", 1),
	} {
		before := l.Balance()
		got, err := l.Apply(bad)
		if err == nil || got.Balance() != before || l.Balance() != before {
			t.Errorf("invalid event mutated balance: %+v", bad)
		}
	}
	for _, amounts := range [][2]int64{{-1, 0}, {0, -1}, {math.MaxInt64, 1}} {
		if _, err := NewCouponLedger(amounts[0], amounts[1]); err == nil {
			t.Fatal("invalid grant accepted")
		}
	}
	var uninitialized CouponLedger
	if _, err := uninitialized.Apply(steps[0].event); err == nil {
		t.Fatal("zero ledger accepted")
	}
}
