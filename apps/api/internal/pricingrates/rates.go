// Package pricingrates manages BOJ monthly rates for future display prices only.
// It must not be used for accounting: accounting uses MUFG TTM on the booking
// date (or its latest publication day). It does not reprice orders or coupons.
package pricingrates

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Rate is micro-yen per unit of foreign currency. No binary floating point or
// intermediate rounding is used, including at the 2% and 5% boundaries.
type Rate int64

const Scale Rate = 1_000_000

var decimal = regexp.MustCompile(`^[0-9]{1,6}(\.[0-9]{1,6})?$`)

func ParseRate(s string) (Rate, error) {
	if !decimal.MatchString(s) {
		return 0, errors.New("invalid rate decimal")
	}
	parts := strings.SplitN(s, ".", 2)
	whole, _ := strconv.ParseInt(parts[0], 10, 64)
	fraction := ""
	if len(parts) == 2 {
		fraction = parts[1]
	}
	f, _ := strconv.ParseInt(fraction+strings.Repeat("0", 6-len(fraction)), 10, 64)
	return Rate(whole)*Scale + Rate(f), nil
}

type Pair string

const (
	USDJPY    Pair = "USD/JPY"
	GBPJPY    Pair = "GBP/JPY"
	USDSource      = "boj-fxerd04-1700-midpoint"
	GBPSource      = "boj-monthly-arbitrated-gbpjpy"
)

type PricingSnapshot struct {
	USDJPY Rate `json:"usd_jpy_micros"`
	GBPJPY Rate `json:"gbp_jpy_micros"`
}

func Initial() PricingSnapshot { return PricingSnapshot{160 * Scale, 210 * Scale} }

// Observation keeps the fetched decimal even when it is rejected. For GBP the
// reference date is the publication day; ApplicableMonth is the stated month,
// not a fabricated spot observation date.
type Observation struct {
	Pair            Pair      `json:"pair"`
	Source          string    `json:"source"`
	URL             string    `json:"url"`
	FetchedAt       time.Time `json:"fetched_at"`
	ReferenceDate   string    `json:"reference_date"`
	ApplicableMonth string    `json:"applicable_month,omitempty"`
	Value           string    `json:"value"`
	Failure         string    `json:"failure,omitempty"`
}

type Decision struct {
	Observation Observation `json:"observation"`
	Previous    Rate        `json:"previous_micros"`
	Adopted     Rate        `json:"adopted_micros"`
	Accepted    bool        `json:"accepted"`
	Reason      string      `json:"reason"`
	Warning     string      `json:"warning,omitempty"`
}

type Record struct {
	Month      string          `json:"month"`
	RecordedAt time.Time       `json:"recorded_at"`
	Purpose    string          `json:"purpose"`
	Rates      PricingSnapshot `json:"rates"`
	USD        Decision        `json:"usd"`
	GBP        Decision        `json:"gbp"`
}

var tokyo = time.FixedZone("JST", 9*60*60)

func Month(t time.Time) string { return t.In(tokyo).Format("2006-01") }

func Decide(previous Rate, o Observation, now time.Time) Decision {
	d := Decision{Observation: o, Previous: previous, Adopted: previous}
	reject := func(reason string) Decision {
		d.Reason = reason
		d.Warning = "stale_price_rate:" + string(o.Pair) + ":" + reason
		return d
	}
	if o.Failure != "" {
		return reject(o.Failure)
	}
	expected := USDSource
	if o.Pair == GBPJPY {
		expected = GBPSource
	}
	if (o.Pair != USDJPY && o.Pair != GBPJPY) || o.Source != expected {
		return reject("wrong_source")
	}
	if o.FetchedAt.IsZero() || o.FetchedAt.After(now) || Month(o.FetchedAt) != Month(now) {
		return reject("invalid_fetch_time")
	}
	ref, err := time.ParseInLocation("2006-01-02", o.ReferenceDate, tokyo)
	today, _ := time.ParseInLocation("2006-01-02", now.In(tokyo).Format("2006-01-02"), tokyo)
	if err != nil || ref.After(today) {
		return reject("unknown_reference_date")
	}
	if o.Pair == USDJPY && today.Sub(ref) > 10*24*time.Hour {
		return reject("stale_reference_date")
	}
	if o.Pair == GBPJPY && (o.ApplicableMonth != Month(now) || today.Sub(ref) > 62*24*time.Hour) {
		return reject("wrong_applicable_month")
	}
	next, err := ParseRate(o.Value)
	// Technical anomaly guardrails, not pricing thresholds: reject malformed,
	// nonpositive, out-of-range rates and >50% jumps pending operator review.
	maximum := 1000 * Scale
	if o.Pair == GBPJPY {
		maximum = 2000 * Scale
	}
	if err != nil || next < Scale || next > maximum || previous <= 0 {
		return reject("abnormal_value")
	}
	difference := next - previous
	if difference < 0 {
		difference = -difference
	}
	if difference*100 > previous*50 {
		return reject("abnormal_jump")
	}
	// Cumulative drift is measured from the LAST ADOPTED rate, never from the
	// previous month's observation. The >=5% rule is explicit even though it is
	// a subset of >=2%, and must never sum absolute month-to-month movements.
	if difference*100 >= previous*5 {
		d.Accepted, d.Adopted, d.Reason = true, next, "forced_drift_5_percent"
	} else if difference*100 >= previous*2 {
		d.Accepted, d.Adopted, d.Reason = true, next, "change_2_percent"
	} else {
		d.Reason = "held_below_2_percent"
	}
	return d
}
