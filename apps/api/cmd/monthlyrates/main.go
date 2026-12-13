// monthlyrates is the once-per-JST-month pricing-rate job. Deployment/scheduler
// activation is separate; this command never migrates a database or reprices an order.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"log/slog"
	"os"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/pricingrates"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	os.Exit(run())
}

func run() int {
	check := flag.Bool("check-source", false, "read BOJ publications without opening or changing a database")
	verify := flag.Bool("verify-month", false, "check whether the current JST month's pricing record was committed")
	flag.Parse()
	if *check && *verify {
		slog.Error("choose either check-source or verify-month")
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	now := time.Now()
	source := pricingrates.BOJ{}
	if *check {
		observations := []pricingrates.Observation{source.Fetch(ctx, pricingrates.USDJPY, now), source.Fetch(ctx, pricingrates.GBPJPY, now)}
		if err := json.NewEncoder(os.Stdout).Encode(observations); err != nil {
			return 1
		}
		for _, o := range observations {
			if o.Failure != "" {
				return 1
			}
		}
		return 0
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		slog.Error("DATABASE_URL is required")
		return 1
	}
	if err := config.RequireLocalDatabase(dsn); err != nil {
		slog.Error("monthly pricing database host is not allowed")
		return 1
	}
	pool, err := db.NewPool(ctx, dsn, "track-talk-monthly-price-rates")
	if err != nil {
		slog.Error("monthly pricing database configuration failed")
		return 1
	}
	defer pool.Close()
	if *verify {
		return verifyMonth(ctx, pool, now)
	}
	return confirmMonth(ctx, pool, source, now)
}

func verifyMonth(ctx context.Context, pool *pgxpool.Pool, now time.Time) int {
	month := pricingrates.Month(now)
	_, confirmedMonth, err := pricingrates.Load(ctx, pool, pricingrates.DisplayPricing)
	if err != nil {
		slog.Error("monthly pricing record could not be checked", "month", month)
		return 1
	}
	if confirmedMonth != month {
		slog.Error("monthly pricing record missing", "month", month, "confirmed_month", confirmedMonth)
		return 1
	}
	slog.Info("monthly pricing record verified", "month", month)
	return 0
}

func confirmMonth(ctx context.Context, pool *pgxpool.Pool, source pricingrates.Source, now time.Time) int {
	r, created, err := pricingrates.Run(ctx, pool, source, now)
	if err != nil {
		// Do not print driver/network errors which may contain credentials.
		slog.Error("monthly pricing record could not be committed")
		return 1
	}
	return report(r, created)
}

func report(r pricingrates.Record, created bool) int {
	warned := false
	for _, d := range []pricingrates.Decision{r.USD, r.GBP} {
		if d.Warning != "" {
			slog.Warn("stale monthly price rate; previous adopted rate retained", "month", r.Month, "pair", d.Observation.Pair, "reason", d.Reason)
			warned = true
		}
	}
	slog.Info("monthly pricing record confirmed", "month", r.Month, "created", created)
	// A warning is persisted before returning a failing job status for internal
	// alerting. A scheduler retry reads the same record and repeats the warning.
	if warned {
		return 1
	}
	return 0
}
