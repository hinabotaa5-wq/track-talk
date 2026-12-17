package httpx

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSchemaHealthAndVersion(t *testing.T) {
	s := commerceTestServer(t)
	ctx := context.Background()
	t.Setenv("APP_COMMIT", "")
	now := time.Now()
	v, err := s.schemaVersion(ctx, now)
	if err != nil || v.Commit != "unknown" || v.DB != v.Expected || v.status() != "ok" {
		t.Fatalf("startup %+v %v", v, err)
	}
	t.Setenv("APP_COMMIT", "abc")
	cached, err := s.schemaVersion(ctx, now.Add(29*time.Second))
	if err != nil || cached != v {
		t.Fatal("early refresh")
	}
	fresh, err := s.schemaVersion(ctx, now.Add(30*time.Second))
	if err != nil || fresh.Commit != "abc" {
		t.Fatal("stale version")
	}
	for _, tc := range []struct {
		version uint
		dirty   bool
		status  string
		code    int
	}{
		{v.Expected - 1, false, "schema_behind", 503}, {v.Expected, true, "schema_dirty", 503}, {v.Expected, false, "ok", 200}, {v.Expected + 1, false, "ok", 200},
	} {
		s.schema.checked = time.Now()
		s.schema.data.DB = tc.version
		s.schema.data.Dirty = tc.dirty
		w := httptest.NewRecorder()
		s.health(w, httptest.NewRequest("GET", "/health", nil))
		if w.Code != tc.code || s.schema.data.status() != tc.status {
			t.Fatalf("health %d %s", w.Code, w.Body)
		}
	}
}
