package pricingrates

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/internal/migrate"
	"github.com/hinata/track-talk/apps/api/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func isolatedStore(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://tracktalk:tracktalk@127.0.0.1:55432/tracktalk?sslmode=disable"
	}
	// Test cleanup drops only a uniquely named DB on this machine.
	t.Setenv("ALLOW_REMOTE_DB", "")
	if err := config.RequireLocalDatabase(dsn); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		if os.Getenv("DATABASE_URL") != "" {
			t.Fatal("configured local PostgreSQL unavailable")
		}
		t.Skip("local PostgreSQL unavailable")
	}
	name := "cm01_" + uuid.NewString()[:8]
	ident := pgx.Identifier{name}.Sanitize()
	if _, err = admin.Exec(ctx, "CREATE DATABASE "+ident); err != nil {
		_ = admin.Close(ctx)
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, err := admin.Exec(ctx, "DROP DATABASE "+ident+" WITH (FORCE)")
		if err != nil {
			t.Error(err)
		}
		_ = admin.Close(ctx)
	})
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	cfg, err := pgxpool.ParseConfig(u.String())
	if err != nil {
		t.Fatal(err)
	}
	if err := migrate.Up(cfg.ConnString()); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

type fakeSource struct {
	calls       atomic.Int32
	values      map[Pair]string
	failures    map[Pair]string
	unknownDate bool
}

func (s *fakeSource) Fetch(_ context.Context, pair Pair, now time.Time) Observation {
	s.calls.Add(1)
	o := observation(pair, s.values[pair])
	o.FetchedAt = now.UTC()
	o.ReferenceDate = now.In(tokyo).Format("2006-01-02")
	if pair == GBPJPY {
		o.ApplicableMonth = Month(now)
	}
	o.Failure = s.failures[pair]
	if s.unknownDate {
		o.ReferenceDate = ""
	}
	return o
}

func TestStoreAtomicMonthlyLifecycle(t *testing.T) {
	pool := isolatedStore(t)
	ctx := context.Background()
	rates, month, err := Load(ctx, pool, DisplayPricing)
	if err != nil || rates != Initial() || month != "" {
		t.Fatal(rates, month, err)
	}
	// Accounting and unknown purposes are rejected before any database access.
	for _, purpose := range []string{"accounting", "mufg_ttm", ""} {
		if _, _, err := Load(ctx, nil, purpose); !errors.Is(err, ErrAccountingRate) {
			t.Fatal(err)
		}
	}
	source := &fakeSource{values: map[Pair]string{USDJPY: "168", GBPJPY: "210"}}
	var wg sync.WaitGroup
	var created atomic.Int32
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, newRecord, err := Run(ctx, pool, source, testNow)
			if err != nil {
				t.Error(err)
				return
			}
			if newRecord {
				created.Add(1)
			}
			if r.Month != "2026-12" || r.Rates != (PricingSnapshot{168 * Scale, 210 * Scale}) || r.Purpose != DisplayPricing {
				t.Error(r)
			}
		}()
	}
	wg.Wait()
	if created.Load() != 1 || source.calls.Load() != 2 {
		t.Fatal("duplicate acquisition", created.Load(), source.calls.Load())
	}
	var saved []byte
	if err := pool.QueryRow(ctx, `SELECT record FROM monthly_price_rate_records WHERE month='2026-12-01'`).Scan(&saved); err != nil {
		t.Fatal(err)
	}
	var original Record
	if err := json.Unmarshal(saved, &original); err != nil {
		t.Fatal(err)
	}
	if !original.USD.Accepted || original.GBP.Accepted || original.USD.Observation.Value != "168" || original.USD.Observation.ReferenceDate != "2026-12-13" || !original.USD.Observation.FetchedAt.Equal(testNow) || original.USD.Previous != 160*Scale {
		t.Fatal(original)
	}
	source.values[USDJPY] = "176"
	duplicate, isNew, err := Run(ctx, pool, source, testNow.Add(time.Hour))
	if err != nil || isNew || !reflect.DeepEqual(duplicate, original) || source.calls.Load() != 2 {
		t.Fatal("retry changed audit history", duplicate, err)
	}

	// Only GBP updates in January. USD's rejected raw value and warning persist.
	jan := time.Date(2027, 1, 2, 10, 0, 0, 0, tokyo)
	source.values = map[Pair]string{USDJPY: "0", GBPJPY: "220.5"}
	r, isNew, err := Run(ctx, pool, source, jan)
	if err != nil || !isNew || r.Rates != (PricingSnapshot{168 * Scale, 220500000}) || r.USD.Warning == "" || !r.GBP.Accepted || r.USD.Observation.Value != "0" {
		t.Fatal(r, isNew, err)
	}
	rates, month, err = Load(ctx, pool, DisplayPricing)
	if err != nil || rates != r.Rates || month != "2027-01" {
		t.Fatal(rates, month, err)
	}

	// Fetch failure and unknown reference date both retain January's combination.
	source.failures = map[Pair]string{USDJPY: "fetch_failed", GBPJPY: "fetch_failed"}
	r, _, err = Run(ctx, pool, source, jan.AddDate(0, 1, 0))
	if err != nil || r.Rates != rates || r.USD.Warning == "" || r.GBP.Warning == "" {
		t.Fatal(r, err)
	}
	source.failures = nil
	source.unknownDate = true
	r, _, err = Run(ctx, pool, source, jan.AddDate(0, 2, 0))
	if err != nil || r.Rates != rates || r.USD.Warning == "" || r.GBP.Warning == "" {
		t.Fatal(r, err)
	}
	if _, _, err = Run(ctx, pool, source, testNow); err == nil {
		t.Fatal("accepted backdating")
	}

	for _, sql := range []string{`UPDATE monthly_price_rate_records SET record='{}'`, `DELETE FROM monthly_price_rate_records`} {
		if _, err := pool.Exec(ctx, sql); err == nil {
			t.Fatal("audit history was mutable")
		}
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_class WHERE relname IN ('monthly_price_rate_state','monthly_price_rate_records') AND relrowsecurity`).Scan(&count); err != nil || count != 2 {
		t.Fatal("RLS", count, err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_policies WHERE tablename IN ('monthly_price_rate_state','monthly_price_rate_records')`).Scan(&count); err != nil || count != 0 {
		t.Fatal("unexpected public policy", count, err)
	}

	// A storage failure AFTER ledger insertion must roll back both operations.
	_, err = pool.Exec(ctx, `CREATE FUNCTION reject_rate_state() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN RAISE EXCEPTION 'test persistence failure'; END$$;
		CREATE TRIGGER reject_rate_state BEFORE UPDATE ON monthly_price_rate_state FOR EACH ROW EXECUTE FUNCTION reject_rate_state()`)
	if err != nil {
		t.Fatal(err)
	}
	source.unknownDate = false
	source.values = map[Pair]string{USDJPY: "176", GBPJPY: "231"}
	if _, _, err := Run(ctx, pool, source, jan.AddDate(0, 3, 0)); err == nil {
		t.Fatal("accepted failed persistence")
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM monthly_price_rate_records`).Scan(&count); err != nil || count != 4 {
		t.Fatal("partial audit commit", count, err)
	}
	after, afterMonth, err := Load(ctx, pool, DisplayPricing)
	if err != nil || after != rates || afterMonth != "2027-03" {
		t.Fatal("partial state commit", after, afterMonth, err)
	}
	_, err = pool.Exec(ctx, `DROP TRIGGER reject_rate_state ON monthly_price_rate_state; DROP FUNCTION reject_rate_state()`)
	if err != nil {
		t.Fatal(err)
	}

	// Verify reversible migration and initialization without modifying other data.
	for _, direction := range []string{"down", "up"} {
		sql, err := migrations.FS.ReadFile("000237_monthly_price_rates." + direction + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, string(sql)); err != nil {
			t.Fatal(direction, err)
		}
	}
	if seed, seedMonth, err := Load(ctx, pool, DisplayPricing); err != nil || seed != Initial() || seedMonth != "" {
		t.Fatal(seed, seedMonth, err)
	}
}
