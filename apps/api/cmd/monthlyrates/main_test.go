package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/internal/migrate"
	"github.com/hinata/track-talk/apps/api/internal/pricingrates"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestReportPersistsWarningSignalOnRetry(t *testing.T) {
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	for _, created := range []bool{true, false} {
		var output bytes.Buffer
		slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
		r := pricingrates.Record{Month: "2026-12", USD: pricingrates.Decision{Observation: pricingrates.Observation{Pair: pricingrates.USDJPY}, Reason: "fetch_failed", Warning: "stale_price_rate:USD/JPY:fetch_failed"}}
		if code := report(r, created); code != 1 {
			t.Fatal("warning was not signaled", code)
		}
		for _, want := range []string{`"level":"WARN"`, `"pair":"USD/JPY"`, `"month":"2026-12"`, `"reason":"fetch_failed"`} {
			if !strings.Contains(output.String(), want) {
				t.Fatal(output.String())
			}
		}
		output.Reset()
		r.USD.Warning = ""
		if code := report(r, created); code != 0 || strings.Contains(output.String(), `"level":"WARN"`) {
			t.Fatal(code, output.String())
		}
	}
}

type fixtureTransport func(*http.Request) (*http.Response, error)

func (f fixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestMonthlyJobConfirmationAndFallback(t *testing.T) {
	pool := monthlyJobTestPool(t)
	ctx := t.Context()
	december := time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)
	january := december.AddDate(0, 1, 0)

	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	if code := verifyMonth(ctx, pool, december); code != 1 || !strings.Contains(output.String(), "monthly pricing record missing") {
		t.Fatalf("missing job was not detected: %d", code)
	}

	usd, err := os.ReadFile("../../internal/pricingrates/testdata/usd.csv")
	if err != nil {
		t.Fatal(err)
	}
	gbp, err := os.ReadFile("../../internal/pricingrates/testdata/gbp.html")
	if err != nil {
		t.Fatal(err)
	}
	failed := false
	source := pricingrates.BOJ{Client: &http.Client{Transport: fixtureTransport(func(r *http.Request) (*http.Response, error) {
		status := http.StatusOK
		body := ""
		if failed {
			status = http.StatusServiceUnavailable
		} else {
			switch r.URL.Hostname() {
			case "www.stat-search.boj.or.jp":
				body = strings.Replace(string(usd), "161.22", "168.00", 1)
			case "www.boj.or.jp":
				body = string(gbp)
			default:
				t.Fatalf("unexpected fixture host: %s", r.URL.Hostname())
			}
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}

	if code := confirmMonth(ctx, pool, source, december); code != 0 {
		t.Fatalf("fixture acquisition failed: %d %s", code, output.String())
	}
	if code := verifyMonth(ctx, pool, december); code != 0 {
		t.Fatalf("verification did not find the recorded month: %d", code)
	}
	adopted, month, err := pricingrates.Load(ctx, pool, pricingrates.DisplayPricing)
	if err != nil || month != "2026-12" || adopted.USDJPY != 168*pricingrates.Scale || adopted.GBPJPY != 210*pricingrates.Scale {
		t.Fatalf("unexpected confirmed rates: %+v %s %v", adopted, month, err)
	}

	output.Reset()
	failed = true
	if code := confirmMonth(ctx, pool, source, january); code != 1 ||
		!strings.Contains(output.String(), `"level":"WARN"`) ||
		!strings.Contains(output.String(), `"reason":"http_status"`) {
		t.Fatalf("carry-forward warning missing: %d %s", code, output.String())
	}
	current, month, err := pricingrates.Load(ctx, pool, pricingrates.DisplayPricing)
	if err != nil || month != "2027-01" || current != adopted {
		t.Fatalf("failed fetch did not retain the adopted rates: %+v %s %v", current, month, err)
	}
	if code := verifyMonth(ctx, pool, january); code != 0 {
		t.Fatalf("recorded carry-forward was confused with a missed job: %d", code)
	}
}

func monthlyJobTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("local test PostgreSQL not configured")
	}
	t.Setenv("ALLOW_REMOTE_DB", "")
	if err := config.RequireLocalDatabase(dsn); err != nil {
		t.Fatal(err)
	}
	admin, err := pgx.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatal("configured local PostgreSQL unavailable")
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })

	name := "monthlyrates_" + uuid.NewString()[:8]
	ident := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(t.Context(), "CREATE DATABASE "+ident); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), "DROP DATABASE "+ident+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})
	dbURL, err := url.Parse(dsn)
	if err != nil {
		t.Fatal("invalid local database URL")
	}
	dbURL.Path = "/" + name
	if err := migrate.Up(dbURL.String()); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(t.Context(), dbURL.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}
