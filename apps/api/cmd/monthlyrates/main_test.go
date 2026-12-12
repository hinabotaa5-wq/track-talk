package main

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/hinata/track-talk/apps/api/internal/pricingrates"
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
