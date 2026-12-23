package httpx

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hinata/track-talk/apps/api/internal/config"
)

// 継続プランの提供終了に伴い、保護者の同意・支払いと保護者リンクの発行は本番（既定）で止まる（#2316 1H-05）。
func TestGuardianConsentEndedByDefault(t *testing.T) {
	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true })

	closed := &Server{cfg: config.Config{}}
	rec := httptest.NewRecorder()
	closed.requireGuardianConsentOpen(next).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/guardian/x/consent", nil))
	if rec.Code != http.StatusGone || called {
		t.Fatalf("closed: code=%d called=%v", rec.Code, called)
	}
	if !strings.Contains(rec.Body.String(), "guardian_consent_ended") {
		t.Fatalf("closed body: %s", rec.Body.String())
	}

	open := &Server{cfg: config.Config{GuardianConsentOpen: true}}
	rec = httptest.NewRecorder()
	open.requireGuardianConsentOpen(next).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/guardian/x/consent", nil))
	if !called {
		t.Fatalf("open: next not called, code=%d", rec.Code)
	}
}

// 本番の設定読み込みは環境変数に関係なく閉じたまま。
func TestGuardianConsentClosedInLoadedConfig(t *testing.T) {
	t.Setenv("GUARDIAN_CONSENT_OPEN", "1")
	cfg, err := config.Load()
	if err != nil {
		t.Skipf("config.Load: %v", err)
	}
	if cfg.GuardianConsentOpen {
		t.Fatal("GuardianConsentOpen must stay false in production config")
	}
}
