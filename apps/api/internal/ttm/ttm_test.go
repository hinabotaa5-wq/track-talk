package ttm

import (
	"strings"
	"testing"
	"time"
)

func TestParseCSV(t *testing.T) {
	rates, err := ParseCSV(strings.NewReader(
		"currency,published_on,rate\nUSD,2026-12-11,155.50\nGBP,2026-12-11,207.125\nUSD,2026-12-11,155.5\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(rates) != 2 || rates[0].RateMicros != 155_500_000 || rates[1].RateMicros != 207_125_000 {
		t.Fatalf("rates = %+v", rates)
	}
	if rates[0].Source != SourceMUFG {
		t.Fatalf("source = %q", rates[0].Source)
	}
}

func TestParseCSVRejects(t *testing.T) {
	for name, csvText := range map[string]string{
		"extra column":   "USD,2026-12-11,155.5,extra\n",
		"bad currency":   "EUR,2026-12-11,170\n",
		"bad date":       "USD,12/11/2026,155.5\n",
		"rate too small": "USD,2026-12-11,0.1555\n",
		"rate too large": "USD,2026-12-11,15550\n",
		"conflict":       "USD,2026-12-11,155.5\nUSD,2026-12-11,156\n",
		"empty":          "currency,published_on,rate\n",
		"not a number":   "USD,2026-12-11,abc\n",
	} {
		if _, err := ParseCSV(strings.NewReader(csvText)); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
}

func TestParseAndFormatRate(t *testing.T) {
	for s, micros := range map[string]int64{
		"155.50": 155_500_000, "207.125": 207_125_000, "160": 160_000_000,
	} {
		got, err := ParseRateMicros(s)
		if err != nil || got != micros {
			t.Fatalf("ParseRateMicros(%q) = %d, %v", s, got, err)
		}
	}
	if got := FormatRate(155_500_000); got != "155.5" {
		t.Fatalf("FormatRate = %q", got)
	}
}

func TestBookingDateJST(t *testing.T) {
	// UTC 2026-12-11 16:00 は JST 2026-12-12 01:00。
	at := time.Date(2026, 12, 11, 16, 0, 0, 0, time.UTC)
	if got := BookingDate(at).Format("2006-01-02"); got != "2026-12-12" {
		t.Fatalf("BookingDate = %s", got)
	}
}
