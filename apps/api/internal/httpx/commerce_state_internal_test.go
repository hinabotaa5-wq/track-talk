package httpx

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/commerce"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/migrate"
	"github.com/jackc/pgx/v5/pgxpool"
)

func commerceTestServer(t *testing.T) *Server {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://tracktalk:tracktalk@127.0.0.1:55432/tracktalk?sslmode=disable"
	}
	if err := config.RequireLocalDatabase(dsn); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(ctx); err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	if err := migrate.Up(dsn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := pool.Exec(ctx, `TRUNCATE commerce_capacity_reservations, commerce_pause_events,
		commerce_order_transitions, commerce_unit_transitions, commerce_units, commerce_orders,
		commerce_coupon_events, commerce_coupon_clock_stops, commerce_coupons,
		commerce_referral_counts, commerce_coupon_pairs, commerce_referral_attributions CASCADE`); err != nil {
		t.Fatal(err)
	}
	return &Server{pool: pool, q: db.New(pool)}
}

func commerceRec(id string, actor commerce.ActorKind, at time.Time) commerce.Record {
	return commerce.Record{ID: id, IdempotencyKey: id, ReasonCode: "test", ActorKind: actor, ActorID: "actor", At: at}
}

func TestCommerceStatePersistenceTransitions(t *testing.T) {
	s := commerceTestServer(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	paid := now
	if _, err := s.createCommerceOrder(ctx, commerceOrderInput{
		OrderID: "ord-1", UserID: uuid.New(), CoachID: uuid.New(), Product: "standard",
		State: commerce.OrderInProgress, IsTest: commerce.No, PaidAt: &paid,
		Units: []commerceUnitInput{{UnitID: "unit-1", Kind: commerce.UnitSingle}},
	}); err != nil {
		t.Fatal(err)
	}
	// Unclassified test flag is rejected (fail closed for aggregation).
	if _, err := s.createCommerceOrder(ctx, commerceOrderInput{
		OrderID: "ord-x", UserID: uuid.New(), CoachID: uuid.New(), Product: "standard",
		State: commerce.OrderInProgress, IsTest: commerce.Unknown,
	}); !errors.Is(err, commerce.ErrContract) {
		t.Fatalf("unknown is_test accepted: %v", err)
	}
	// Invalid transition is rejected and leaves no partial state.
	if _, err := s.transitionCommerceUnit(ctx, "unit-1", commerce.Provided, commerceRec("r-bad", commerce.ActorCoach, now)); err == nil {
		t.Fatal("unconfirmed -> provided accepted")
	}
	unit, err := s.transitionCommerceUnit(ctx, "unit-1", commerce.AwaitingAnswer, commerceRec("r-1", commerce.ActorUser, now))
	if err != nil || unit.State != string(commerce.AwaitingAnswer) {
		t.Fatalf("awaiting: %+v %v", unit, err)
	}
	// Idempotent replay of the same record is a no-op; key reuse for a
	// different transition conflicts.
	if _, err := s.transitionCommerceUnit(ctx, "unit-1", commerce.AwaitingAnswer, commerceRec("r-1", commerce.ActorUser, now)); err != nil {
		t.Fatalf("idempotent replay: %v", err)
	}
	if _, err := s.transitionCommerceUnit(ctx, "unit-1", commerce.CanceledBeforeStart, commerceRec("r-1", commerce.ActorUser, now)); !errors.Is(err, commerce.ErrConflict) {
		t.Fatalf("key reuse not conflict: %v", err)
	}
	// Concurrent transitions: exactly one wins.
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, id := range []string{"r-2a", "r-2b"} {
		wg.Add(1)
		go func(i int, id string) {
			defer wg.Done()
			_, errs[i] = s.transitionCommerceUnit(ctx, "unit-1", commerce.AnswerStarted, commerceRec(id, commerce.ActorCoach, now.Add(time.Hour)))
		}(i, id)
	}
	wg.Wait()
	wins := 0
	for _, err := range errs {
		if err == nil {
			wins++
		}
	}
	if wins != 1 {
		t.Fatalf("concurrent transitions wins=%d errs=%v", wins, errs)
	}
	if _, err := s.transitionCommerceUnit(ctx, "unit-1", commerce.Provided, commerceRec("r-3", commerce.ActorCoach, now.Add(2*time.Hour))); err != nil {
		t.Fatal(err)
	}
	order, err := s.q.GetCommerceOrder(ctx, "ord-1")
	if err != nil || order.ProvisionCompletedAt == nil {
		t.Fatalf("provision completion not fixed: %+v %v", order, err)
	}
}

func TestCommerceCapacityReservationAndTestExclusion(t *testing.T) {
	s := commerceTestServer(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	coach := uuid.New()
	// Fill the simultaneous cap (3) with concurrent reservations; the rest
	// must be refused, never double-booked.
	const attempts = 8
	var wg sync.WaitGroup
	errs := make([]error, attempts)
	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = s.reserveCommerceCapacity(ctx, commerceReservationInput{
				ReservationID: uuid.NewString(), IdempotencyKey: uuid.NewString(),
				CoachID: coach, UserID: uuid.New(), IsTest: commerce.No, Now: now,
			})
		}(i)
	}
	wg.Wait()
	admitted := 0
	for _, err := range errs {
		if err == nil {
			admitted++
		} else if !errors.Is(err, errCommerceCapacityFull) {
			t.Fatalf("unexpected reservation error: %v", err)
		}
	}
	if admitted != commerce.SimultaneousCap {
		t.Fatalf("admitted=%d want cap %d", admitted, commerce.SimultaneousCap)
	}
	// Test orders neither consume capacity nor enter aggregation counts.
	if _, err := s.reserveCommerceCapacity(ctx, commerceReservationInput{
		ReservationID: "res-test", IdempotencyKey: "res-test", CoachID: coach,
		UserID: uuid.New(), IsTest: commerce.Yes, Now: now,
	}); err != nil {
		t.Fatalf("test reservation blocked by capacity: %v", err)
	}
	paid := now
	for _, tc := range []struct {
		id     string
		isTest commerce.Flag
	}{{"ord-real", commerce.No}, {"ord-test", commerce.Yes}} {
		if _, err := s.createCommerceOrder(ctx, commerceOrderInput{
			OrderID: tc.id, UserID: uuid.New(), CoachID: coach, Product: "standard",
			State: commerce.OrderInProgress, IsTest: tc.isTest, PaidAt: &paid,
		}); err != nil {
			t.Fatal(err)
		}
	}
	count, err := s.q.CountCommerceAggregateOrders(ctx, coach)
	if err != nil || count != 1 {
		t.Fatalf("aggregate count=%d err=%v, test order must be excluded", count, err)
	}
	// Expiry returns capacity: after 30 minutes a new reservation fits.
	result, err := s.runCommerceTick(ctx, now.Add(commerce.ReservationWindow))
	if err != nil || result.ReservationsExpired != admitted+1 {
		t.Fatalf("tick expiry: %+v %v", result, err)
	}
	if _, err := s.reserveCommerceCapacity(ctx, commerceReservationInput{
		ReservationID: "res-after", IdempotencyKey: "res-after", CoachID: coach,
		UserID: uuid.New(), IsTest: commerce.No, Now: now.Add(commerce.ReservationWindow),
	}); err != nil {
		t.Fatalf("capacity did not return after expiry: %v", err)
	}
}

func TestCommerceTickTimersAndPauseExclusion(t *testing.T) {
	s := commerceTestServer(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	paid := now
	// Undeclared premium past 240h auto-cancels; exact deadline does not.
	if _, err := s.createCommerceOrder(ctx, commerceOrderInput{
		OrderID: "ord-premium", UserID: uuid.New(), CoachID: uuid.New(), Product: "premium",
		State: commerce.OrderUndeclared, IsTest: commerce.No, PaidAt: &paid,
	}); err != nil {
		t.Fatal(err)
	}
	result, err := s.runCommerceTick(ctx, now.Add(commerce.DeclarationAllowance))
	if err != nil || result.OrdersCanceled != 0 {
		t.Fatalf("exact declaration deadline canceled: %+v %v", result, err)
	}
	result, err = s.runCommerceTick(ctx, now.Add(commerce.DeclarationAllowance+time.Second))
	if err != nil || result.OrdersCanceled != 1 {
		t.Fatalf("past declaration deadline not canceled: %+v %v", result, err)
	}
	// Re-running the tick is a no-op (deterministic idempotency keys).
	result, err = s.runCommerceTick(ctx, now.Add(commerce.DeclarationAllowance+time.Hour))
	if err != nil || result.OrdersCanceled != 0 {
		t.Fatalf("tick rerun double-canceled: %+v %v", result, err)
	}

	// Answer clock with an operator pause: 48h allowance + 10h pause.
	if _, err := s.createCommerceOrder(ctx, commerceOrderInput{
		OrderID: "ord-answer", UserID: uuid.New(), CoachID: uuid.New(), Product: "standard",
		State: commerce.OrderInProgress, IsTest: commerce.No, PaidAt: &paid,
		Units: []commerceUnitInput{{UnitID: "unit-answer", Kind: commerce.UnitSingle}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.transitionCommerceUnit(ctx, "unit-answer", commerce.AwaitingAnswer, commerceRec("ra-1", commerce.ActorUser, now)); err != nil {
		t.Fatal(err)
	}
	pauseStart := commerce.PauseEvent{
		Record:     commerceRec("pause-1", commerce.ActorSystem, now.Add(time.Hour)),
		IntervalID: "int-1", OrderID: "ord-answer", UnitID: "unit-answer",
		Reason: commerce.PlatformIncident, Action: commerce.PauseStart, EffectiveAt: now.Add(time.Hour),
	}
	pauseEnd := commerce.PauseEvent{
		Record:     commerceRec("pause-2", commerce.ActorSystem, now.Add(11*time.Hour)),
		IntervalID: "int-1", OrderID: "ord-answer", UnitID: "unit-answer",
		Reason: commerce.PlatformIncident, Action: commerce.PauseEnd, EffectiveAt: now.Add(11 * time.Hour),
	}
	if err := s.recordCommercePause(ctx, pauseStart); err != nil {
		t.Fatal(err)
	}
	if err := s.recordCommercePause(ctx, pauseStart); err != nil {
		t.Fatalf("pause replay: %v", err)
	}
	if err := s.recordCommercePause(ctx, pauseEnd); err != nil {
		t.Fatal(err)
	}
	// At 48h+9h wall time the pause keeps the unit alive; at 48h+10h+1s it ends.
	result, err = s.runCommerceTick(ctx, now.Add(commerce.AnswerAllowance+9*time.Hour))
	if err != nil || result.UnitsTransitioned != 0 {
		t.Fatalf("pause-extended answer clock fired early: %+v %v", result, err)
	}
	result, err = s.runCommerceTick(ctx, now.Add(commerce.AnswerAllowance+10*time.Hour+time.Second))
	if err != nil || result.UnitsTransitioned != 1 {
		t.Fatalf("answer deadline did not fire: %+v %v", result, err)
	}
	units, err := s.q.ListCommerceUnits(ctx, "ord-answer")
	if err != nil || len(units) != 1 || units[0].State != string(commerce.Unfulfilled) {
		t.Fatalf("unit state after tick: %+v %v", units, err)
	}
}

func TestUSDReturnedUnits(t *testing.T) {
	for _, scenario := range []string{"standard", "premium", "rollback"} {
		t.Run(scenario, func(t *testing.T) {
			s := commerceTestServer(t)
			ctx := context.Background()
			id, coach := uuid.New(), uuid.New()
			now := time.Now().UTC().Truncate(time.Second)
			product := "standard"
			units := []commerceUnitInput{{UnitID: id.String() + ":single", Kind: commerce.UnitSingle}}
			if scenario != "standard" {
				product = "premium"
				units = []commerceUnitInput{{UnitID: id.String() + ":group:1", Kind: commerce.UnitGroup}, {UnitID: id.String() + ":group:2", Kind: commerce.UnitGroup}, {UnitID: id.String() + ":summary", Kind: commerce.UnitSummary}}
			}
			if _, err := s.createCommerceOrder(ctx, commerceOrderInput{OrderID: id.String(), CoachID: coach, UserID: uuid.New(), Product: product, Units: units, IsTest: commerce.No, State: commerce.OrderInProgress, PaidAt: &now}); err != nil {
				t.Fatal(err)
			}
			for _, u := range units {
				if _, err := s.transitionCommerceUnit(ctx, u.UnitID, commerce.AwaitingAnswer, commerceRec("submit:"+u.UnitID, commerce.ActorUser, now)); err != nil {
					t.Fatal(err)
				}
			}
			complete := func(q *db.Queries) error { return s.markUSDOrderProvidedQ(ctx, q, id, now.Add(time.Minute), coach) }
			if scenario == "rollback" {
				if _, err := s.transitionCommerceUnit(ctx, units[2].UnitID, commerce.Unfulfilled, commerceRec("timeout", commerce.ActorSystem, now.Add(49*time.Hour))); err != nil {
					t.Fatal(err)
				}
				if err := s.tx(ctx, complete); !errors.Is(err, commerce.ErrContract) {
					t.Fatalf("unexpected return: %v", err)
				}
				row, err := s.q.GetCommerceUnitForUpdate(ctx, units[0].UnitID)
				if err != nil || row.State != "awaiting_answer" {
					t.Fatalf("partial return: %s %v", row.State, err)
				}
				return
			}
			for i := 0; i < 2; i++ {
				if err := s.tx(ctx, complete); err != nil {
					t.Fatal(err)
				}
			}
			out, err := s.runCommerceTick(ctx, now.Add(49*time.Hour))
			if err != nil || out.RefundsExecuted != 0 {
				t.Fatalf("tick %+v %v", out, err)
			}
			order, err := s.q.GetCommerceOrder(ctx, id.String())
			if err != nil || order.ProvisionCompletedAt == nil {
				t.Fatalf("completion %v", err)
			}
			for _, u := range units {
				row, err := s.q.GetCommerceUnitForUpdate(ctx, u.UnitID)
				if err != nil || row.State != "provided" {
					t.Fatalf("unit after tick %s %v", row.State, err)
				}
			}
		})
	}
}
