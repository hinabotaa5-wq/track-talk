package httpx

import (
	"context"
	"errors"
	"fmt"
	"github.com/hinata/track-talk/apps/api/internal/commerce"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/migrate"
	"github.com/jackc/pgx/v5/pgxpool"
)

func exposureTestServer(t *testing.T) (*Server, *pgxpool.Pool) {
	t.Helper()
	dsn := testDBDSN(t)
	if err := migrate.Up(dsn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(context.Background()); err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	ctx := context.Background()
	for _, sql := range []string{
		`TRUNCATE us_exposure_intents, cost_events`,
		`UPDATE us_exposure_state SET started_at=NULL, warned_at=NULL WHERE id=1`,
		`UPDATE us_auto_cutoff_state SET active=false, trigger_kind='', reason='', activated_at=NULL WHERE id=1`,
	} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatalf("reset: %v", err)
		}
	}
	return &Server{pool: pool, q: db.New(pool)}, pool
}

func TestUSExposureCounter(t *testing.T) {
	s, pool := exposureTestServer(t)
	ctx := context.Background()
	now := time.Now().UTC()

	// 期間未開始（ON前）は数えず止めない。
	if _, err := s.claimUSExposureIntent(ctx, s.q, uuid.New(), "order-pre", now); err != nil {
		t.Fatalf("pre-start claim: %v", err)
	}
	var count int64
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM us_exposure_intents`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("pre-start count=%d err=%v", count, err)
	}

	if _, err := pool.Exec(ctx, `UPDATE us_exposure_state SET started_at=$1 WHERE id=1`, now); err != nil {
		t.Fatal(err)
	}
	warns := 0
	for i := 1; i <= 10; i++ {
		warn, err := s.claimUSExposureIntent(ctx, s.q, uuid.New(), fmt.Sprintf("order-%d", i), now)
		if err != nil {
			t.Fatalf("claim %d: %v", i, err)
		}
		if warn {
			warns++
			if i != 8 {
				t.Fatalf("warn at %d, want 8", i)
			}
		}
	}
	if warns != 1 {
		t.Fatalf("warns=%d, want 1", warns)
	}
	// 11件目は止まる。既に数えた注文のリトライは通る。
	if _, err := s.claimUSExposureIntent(ctx, s.q, uuid.New(), "order-11", now); !errors.Is(err, errUSExposureLimit) {
		t.Fatalf("11th err=%v, want limit", err)
	}
	if _, err := s.claimUSExposureIntent(ctx, s.q, uuid.New(), "order-1", now); err != nil {
		t.Fatalf("retry counted order: %v", err)
	}
	// 168時間経過後は新規を止める。
	if _, err := pool.Exec(ctx, `TRUNCATE us_exposure_intents`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.claimUSExposureIntent(ctx, s.q, uuid.New(), "order-late", now.Add(168*time.Hour)); !errors.Is(err, errUSExposureWindow) {
		t.Fatalf("late err=%v, want window", err)
	}
}

func TestUSAutoCutoffByCost(t *testing.T) {
	s, _ := exposureTestServer(t)
	ctx := context.Background()

	if err := s.requireUSAutoCutoffOpen(ctx, s.q); err != nil {
		t.Fatalf("open before cutoff: %v", err)
	}
	s.recordCostEvent(ctx, "translation", 60)
	if err := s.requireUSAutoCutoffOpen(ctx, s.q); err != nil {
		t.Fatalf("60 yen should not cut off: %v", err)
	}
	s.recordCostEvent(ctx, "mail", 41)
	if err := s.requireUSAutoCutoffOpen(ctx, s.q); !errors.Is(err, errUSAutoCutoff) {
		t.Fatalf("101 yen err=%v, want cutoff", err)
	}
	if !s.translationCutoffActive(ctx) {
		t.Fatal("translation should stop on cost cutoff")
	}
	if _, err := s.q.ReleaseUSAutoCutoff(ctx, "operator"); err != nil {
		t.Fatal(err)
	}
	if err := s.requireUSAutoCutoffOpen(ctx, s.q); err != nil {
		t.Fatalf("after release: %v", err)
	}
}

func TestUSExposurePerUser(t *testing.T) {
	s, pool := exposureTestServer(t)
	ctx := context.Background()
	owner, other := uuid.New(), uuid.New()
	now := time.Now().UTC()
	if _, err := s.q.StartUSExposure(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	claim := func(user, id uuid.UUID) error {
		return s.tx(ctx, func(q *db.Queries) error {
			_, err := s.claimUSExposureIntent(ctx, q, user, id.String(), now)
			if err != nil {
				return err
			}
			_, err = createCommerceOrderQ(ctx, q, commerceOrderInput{OrderID: id.String(), UserID: user, CoachID: uuid.New(), Product: "standard", State: commerce.OrderInProgress, IsTest: commerce.No})
			return err
		})
	}
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{a, b} {
		if err := claim(owner, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := claim(owner, c); !errors.Is(err, errUSExposureUserLimit) {
		t.Fatalf("third %v", err)
	}
	w := httptest.NewRecorder()
	writeUSDCheckoutError(w, errUSExposureUserLimit)
	if w.Code != 409 || !strings.Contains(w.Body.String(), "us_exposure_user_limit") {
		t.Fatal(w.Body.String())
	}
	if n, err := s.q.CountUSExposureIntents(ctx); err != nil || n != 2 {
		t.Fatalf("count=%d %v", n, err)
	}
	if _, err := s.claimUSExposureIntent(ctx, s.q, owner, a.String(), now); err != nil {
		t.Fatal(err)
	}
	if err := claim(other, uuid.New()); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE commerce_orders SET paid_at=now() WHERE order_id=$1", a.String()); err != nil {
		t.Fatal(err)
	}
	if err := claim(owner, c); err != nil {
		t.Fatal(err)
	}
	users, err := s.q.ListUSExposureUsers(ctx)
	if err != nil || len(users) != 2 || users[0].UserID != owner || users[0].Unpaid != 2 || users[0].Paid != 1 {
		t.Fatalf("users %+v %v", users, err)
	}
	if err := s.q.ClearUSExposureIntents(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.q.StartUSExposure(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	if err := claim(owner, uuid.New()); err != nil {
		t.Fatal(err)
	}
}
