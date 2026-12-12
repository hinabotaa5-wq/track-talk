package pricingrates

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const DisplayPricing = "display_pricing"

var ErrAccountingRate = errors.New("monthly BOJ rates are only for display pricing; accounting requires booking-date MUFG TTM")

// Load requires an explicit purpose so a generic FX/accounting caller cannot
// silently fall back to monthly price rates. No accounting converter is exposed.
func Load(ctx context.Context, pool *pgxpool.Pool, purpose string) (PricingSnapshot, string, error) {
	if purpose != DisplayPricing {
		return PricingSnapshot{}, "", ErrAccountingRate
	}
	var rates PricingSnapshot
	var month *string
	err := pool.QueryRow(ctx, `SELECT usd_jpy_micros, gbp_jpy_micros, to_char(last_month, 'YYYY-MM')
		FROM monthly_price_rate_state WHERE singleton`).Scan(&rates.USDJPY, &rates.GBPJPY, &month)
	if month == nil {
		return rates, "", err
	}
	return rates, *month, err
}

// Run atomically records both decisions and the resulting adopted combination.
// The singleton row lock is held through bounded fetching and commit: duplicate
// invocations do not even fetch again, including after a failed acquisition.
// Network/data failures are successful carry-forward records with warnings;
// persistence failures return an error and never expose an unsaved new rate.
func Run(ctx context.Context, pool *pgxpool.Pool, source Source, now time.Time) (Record, bool, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return Record{}, false, err
	}
	defer tx.Rollback(ctx)
	var previous PricingSnapshot
	var lastMonth *string
	err = tx.QueryRow(ctx, `SELECT usd_jpy_micros, gbp_jpy_micros, to_char(last_month, 'YYYY-MM')
		FROM monthly_price_rate_state WHERE singleton FOR UPDATE`).Scan(&previous.USDJPY, &previous.GBPJPY, &lastMonth)
	if err != nil {
		return Record{}, false, err
	}
	month := Month(now)
	if lastMonth != nil && *lastMonth >= month {
		if *lastMonth > month {
			return Record{}, false, errors.New("cannot backdate monthly price rates")
		}
		var data []byte
		if err := tx.QueryRow(ctx, `SELECT record FROM monthly_price_rate_records WHERE month=$1::date`, month+"-01").Scan(&data); err != nil {
			return Record{}, false, err
		}
		var r Record
		err := json.Unmarshal(data, &r)
		return r, false, err
	}
	r := Record{Month: month, RecordedAt: now.UTC(), Purpose: DisplayPricing}
	r.USD = fetchDecision(ctx, source, USDJPY, previous.USDJPY, now)
	r.GBP = fetchDecision(ctx, source, GBPJPY, previous.GBPJPY, now)
	r.Rates = PricingSnapshot{r.USD.Adopted, r.GBP.Adopted}
	data, err := json.Marshal(r)
	if err != nil {
		return Record{}, false, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO monthly_price_rate_records(month, record) VALUES ($1::date, $2)`, month+"-01", data)
	if err != nil {
		return Record{}, false, err
	}
	_, err = tx.Exec(ctx, `UPDATE monthly_price_rate_state SET last_month=$1::date, usd_jpy_micros=$2, gbp_jpy_micros=$3 WHERE singleton`, month+"-01", r.Rates.USDJPY, r.Rates.GBPJPY)
	if err != nil {
		return Record{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Record{}, false, err
	}
	return r, true, nil
}

func fetchDecision(ctx context.Context, source Source, pair Pair, previous Rate, now time.Time) Decision {
	o := source.Fetch(ctx, pair, now)
	if o.Pair != pair {
		o.Pair, o.Failure = pair, "wrong_pair"
	}
	return Decide(previous, o, now)
}
