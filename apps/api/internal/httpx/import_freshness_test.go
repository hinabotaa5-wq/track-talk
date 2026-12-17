package httpx

import (
	"testing"
	"time"
)

func TestImportFreshness(t *testing.T) {
	now := time.Now()
	var alerts importWarnings
	for key, days := range map[string]int{"international": 8, "us": 8, "jp": 8, "hosts": 135} {
		boundary := now.Add(-time.Duration(days) * 24 * time.Hour)
		if !importStale(key, nil, now) || importStale(key, &boundary, now) || !importStale(key, &boundary, now.Add(time.Second)) {
			t.Fatalf("boundary %s", key)
		}
		if !alerts.mark(key, "today") || alerts.mark(key, "today") || !alerts.mark(key, "tomorrow") {
			t.Fatalf("alert deduplication %s", key)
		}
	}
	s := commerceTestServer(t)
	for key := range updateQueries {
		if _, err := s.importUpdated(t.Context(), key); err != nil {
			t.Fatal(key, err)
		}
	}
}
