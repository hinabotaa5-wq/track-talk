package httpx

import (
	"testing"
	"time"
)

func TestImportFreshness(t *testing.T) {
	now := time.Now()
	var alerts importWarnings
	for key, days := range map[string]int{"international": 15, "us": 8, "jp": 8, "hosts": 135} {
		boundary := now.Add(-time.Duration(days) * 24 * time.Hour)
		if !importStale(key, nil, now) || importStale(key, &boundary, now) || !importStale(key, &boundary, now.Add(time.Second)) {
			t.Fatalf("boundary %s", key)
		}
		if !alerts.mark(key, "today") || alerts.mark(key, "today") || !alerts.mark(key, "tomorrow") {
			t.Fatalf("alert deduplication %s", key)
		}
	}
	// #2409: 省略と週次実行の位相ずれで正常でも約13日空くため、
	// 8日超〜15日以内の国際大会は stale にしない。国内・米国は8日超で stale。
	nineDaysAgo := now.Add(-9 * 24 * time.Hour)
	if importStale("international", &nineDaysAgo, now) {
		t.Fatal("international 9 days should not be stale")
	}
	for _, key := range []string{"jp", "us"} {
		if !importStale(key, &nineDaysAgo, now) {
			t.Fatalf("%s 9 days should be stale", key)
		}
	}
	s := commerceTestServer(t)
	for key := range updateQueries {
		if _, err := s.importUpdated(t.Context(), key); err != nil {
			t.Fatal(key, err)
		}
	}
}
