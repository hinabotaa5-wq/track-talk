package pricingrates

import (
	"testing"
	"time"
)

var testNow = time.Date(2026, 12, 13, 10, 0, 0, 0, tokyo)

func observation(pair Pair, value string) Observation {
	o := Observation{Pair: pair, Source: USDSource, URL: usdURL, FetchedAt: testNow.UTC(), ReferenceDate: "2026-12-11", Value: value}
	if pair == GBPJPY {
		o.Source = GBPSource
		o.URL = gbpBase + "kiju2612.htm"
		o.ReferenceDate = "2026-11-20"
		o.ApplicableMonth = "2026-12"
	}
	return o
}

func TestInitialAndDecimalThresholds(t *testing.T) {
	if Initial() != (PricingSnapshot{160 * Scale, 210 * Scale}) {
		t.Fatal(Initial())
	}
	for _, tt := range []struct {
		value    string
		accepted bool
		reason   string
	}{
		{"160", false, "held_below_2_percent"},
		{"163.199999", false, "held_below_2_percent"},
		{"156.800001", false, "held_below_2_percent"},
		{"163.2", true, "change_2_percent"},
		{"156.8", true, "change_2_percent"},
		{"167.999999", true, "change_2_percent"},
		{"152.000001", true, "change_2_percent"},
		{"168", true, "forced_drift_5_percent"},
		{"152", true, "forced_drift_5_percent"},
		{"176", true, "forced_drift_5_percent"},
	} {
		t.Run(tt.value, func(t *testing.T) {
			d := Decide(Initial().USDJPY, observation(USDJPY, tt.value), testNow)
			if d.Accepted != tt.accepted || d.Reason != tt.reason || d.Warning != "" {
				t.Fatalf("%+v", d)
			}
			want := Initial().USDJPY
			if tt.accepted {
				want, _ = ParseRate(tt.value)
			}
			if d.Adopted != want {
				t.Fatal(d.Adopted, want)
			}
		})
	}
	for _, value := range []string{"214.199999", "214.2", "220.5", "205.8", "199.5"} {
		d := Decide(Initial().GBPJPY, observation(GBPJPY, value), testNow)
		if d.Accepted != (value != "214.199999") {
			t.Fatalf("GBP %s: %+v", value, d)
		}
	}
}

func TestCumulativeDriftUsesAdoptedRate(t *testing.T) {
	previous := Initial().USDJPY
	for i, value := range []string{"161.6", "158.4", "161.6", "163.2"} {
		d := Decide(previous, observation(USDJPY, value), testNow)
		if d.Accepted != (i == 3) {
			t.Fatalf("observation %s: %+v", value, d)
		}
		previous = d.Adopted
	}
	// A latest observation 5% away must be forced even after several holds.
	d := Decide(Initial().USDJPY, observation(USDJPY, "168"), testNow)
	if !d.Accepted || d.Reason != "forced_drift_5_percent" {
		t.Fatal(d)
	}
}

func TestFailureCarriesForwardAndRecordsWarning(t *testing.T) {
	for name, mutate := range map[string]func(*Observation){
		"network":       func(o *Observation) { o.Failure = "fetch_failed" },
		"unknown-date":  func(o *Observation) { o.ReferenceDate = "" },
		"invalid-date":  func(o *Observation) { o.ReferenceDate = "2026-02-30" },
		"future-date":   func(o *Observation) { o.ReferenceDate = "2026-12-14" },
		"stale-date":    func(o *Observation) { o.ReferenceDate = "2026-12-02" },
		"missing-fetch": func(o *Observation) { o.FetchedAt = time.Time{} },
		"future-fetch":  func(o *Observation) { o.FetchedAt = testNow.Add(time.Second) },
		"wrong-source":  func(o *Observation) { o.Source = "mufg-ttm" },
		"wrong-pair":    func(o *Observation) { o.Pair = "EUR/JPY" },
	} {
		t.Run(name, func(t *testing.T) {
			o := observation(USDJPY, "168")
			mutate(&o)
			d := Decide(Initial().USDJPY, o, testNow)
			if d.Accepted || d.Adopted != Initial().USDJPY || d.Warning == "" || d.Observation != o {
				t.Fatalf("%+v", d)
			}
		})
	}
	for _, value := range []string{"0", "-160", "NaN", "Inf", "1e2", "160.1234567", "9999999999999", "1001", "241", ""} {
		d := Decide(Initial().USDJPY, observation(USDJPY, value), testNow)
		if d.Warning == "" || d.Accepted || d.Adopted != 160*Scale || d.Observation.Value != value {
			t.Fatalf("%s: %+v", value, d)
		}
	}
	o := observation(GBPJPY, "220.5")
	o.ApplicableMonth = "2026-11"
	if d := Decide(210*Scale, o, testNow); d.Warning == "" || d.Accepted {
		t.Fatal(d)
	}
}

func TestMonthUsesJapanBoundary(t *testing.T) {
	if Month(time.Date(2026, 12, 31, 15, 0, 0, 0, time.UTC)) != "2027-01" {
		t.Fatal("JST month boundary")
	}
}
