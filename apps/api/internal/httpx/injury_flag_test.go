package httpx_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

func setupNoInjury(t *testing.T) http.Handler {
	return setupConfig(t, func(cfg *config.Config) { cfg.InjuryEnabled = false })
}

func TestInjuryRoutesAreHiddenUntilEnabled(t *testing.T) {
	h := setupNoInjury(t)
	tok := token(t, uuid.New())
	routes := []struct {
		method, path, tok string
	}{
		{http.MethodGet, "/v1/injury/stats", ""},
		{http.MethodGet, "/v1/injury/data", ""},
		{http.MethodGet, "/v1/injury/groups", ""},
		{http.MethodGet, "/v1/injury/groups/hamstring-strain/public", ""},
		{http.MethodGet, "/v1/me/injury-history", tok},
		{http.MethodGet, "/v1/injury/me/progress", tok},
		{http.MethodGet, "/v1/injury/groups/hamstring-strain", tok},
		{http.MethodPost, "/v1/injury/groups/hamstring-strain/join", tok},
		{http.MethodPatch, "/v1/injury/groups/hamstring-strain/me", tok},
		{http.MethodDelete, "/v1/injury/groups/hamstring-strain/me", tok},
		{http.MethodGet, "/v1/injury/groups/hamstring-strain/posts", tok},
		{http.MethodPost, "/v1/injury/groups/hamstring-strain/posts", tok},
		{http.MethodPost, "/v1/posts/00000000-0000-0000-0000-000000000001/injury/updates", tok},
		{http.MethodPatch, "/v1/posts/00000000-0000-0000-0000-000000000001/injury/updates/00000000-0000-0000-0000-000000000002", tok},
		{http.MethodDelete, "/v1/posts/00000000-0000-0000-0000-000000000001/injury/updates/00000000-0000-0000-0000-000000000002", tok},
	}
	for _, route := range routes {
		t.Run(route.method+" "+route.path, func(t *testing.T) {
			req := httptest.NewRequest(route.method, route.path, nil)
			if route.tok != "" {
				req.Header.Set("Authorization", "Bearer "+route.tok)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want 404; body=%s", rec.Code, rec.Body.String())
			}
		})
	}
}
