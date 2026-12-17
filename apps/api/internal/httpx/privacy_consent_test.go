package httpx_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestOverseasConsent(t *testing.T) {
	h := setup(t)
	user := token(t, uuid.New())

	overseasConsent := func() bool {
		t.Helper()
		rec := doJSON(t, h, http.MethodGet, "/v1/me", user, nil)
		if rec.Code != 200 {
			t.Fatalf("me %d %s", rec.Code, rec.Body.String())
		}
		var me struct {
			OverseasConsent *bool `json:"overseas_consent"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &me)
		if me.OverseasConsent == nil {
			t.Fatalf("overseas_consent がない: %s", rec.Body.String())
		}
		return *me.OverseasConsent
	}

	if overseasConsent() {
		t.Fatal("同意する前から true")
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/me/consents/overseas", "", nil); rec.Code != 401 {
		t.Fatalf("anon %d", rec.Code)
	}
	// 宣言チェック廃止後(#1604)は guardian_permission なしでも同意できる。
	// true を送る旧 Web バンドルとの互換も、同じく 204 になることで確かめる。
	for _, body := range []any{nil, map[string]any{"guardian_permission": true}} {
		if rec := doJSON(t, h, http.MethodPost, "/v1/me/consents/overseas", user, body); rec.Code != 204 {
			t.Fatalf("consent %d %s", rec.Code, rec.Body.String())
		}
	}
	if !overseasConsent() {
		t.Fatal("同意したのに false")
	}
}

// 登録画面で同意した版を添えて記録する。いまの版と違えば記録しない。
func TestOverseasConsentWithVersion(t *testing.T) {
	h := setup(t)
	user := token(t, uuid.New())

	if rec := doJSON(t, h, http.MethodPost, "/v1/me/consents/overseas", user, map[string]string{"version": "overseas-2000-01"}); rec.Code != 409 {
		t.Fatalf("old version %d %s", rec.Code, rec.Body.String())
	}
	rec := doJSON(t, h, http.MethodGet, "/v1/me", user, nil)
	var me struct {
		OverseasConsent bool `json:"overseas_consent"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &me)
	if me.OverseasConsent {
		t.Fatal("古い版の同意で true になった")
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/me/consents/overseas", user, map[string]any{"version": "overseas-2026-12-14", "guardian_permission": true}); rec.Code != 204 {
		t.Fatalf("current version %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodGet, "/v1/me", user, nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &me)
	if !me.OverseasConsent {
		t.Fatal("いまの版で同意したのに false")
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/me/consents/overseas", user, map[string]any{"unknown": 1}); rec.Code != 400 {
		t.Fatalf("unknown field %d", rec.Code)
	}
}

// 16歳未満の生年でも、宣言チェックなしで海外同意が記録され、同意済みとして扱われる(#1604)。
// 既存の overseas 記録だけで通過し、overseas-guardian 記録は要求されない。
func TestOverseasConsentMinorWithoutGuardianDeclaration(t *testing.T) {
	h := setup(t)
	user := token(t, uuid.New())
	if rec := doJSON(t, h, http.MethodPatch, "/v1/me", user, map[string]any{"event": "100m", "birth_year": time.Now().Year() - 15}); rec.Code != http.StatusOK {
		t.Fatalf("patch profile %d %s", rec.Code, rec.Body.String())
	}
	for _, body := range []any{map[string]any{"guardian_permission": false}, nil} {
		if rec := doJSON(t, h, http.MethodPost, "/v1/me/consents/overseas", user, body); rec.Code != 204 {
			t.Fatalf("minor consent %d %s", rec.Code, rec.Body.String())
		}
	}
	rec := doJSON(t, h, http.MethodGet, "/v1/me", user, nil)
	var me struct {
		OverseasConsent bool `json:"overseas_consent"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &me)
	if !me.OverseasConsent {
		t.Fatal("16歳未満でも海外同意済みになっていない")
	}
}

func acceptPurchaseConsents(t *testing.T, h http.Handler, tok string) {
	t.Helper()
	if rec := doJSON(t, h, http.MethodPost, "/v1/me/consents/overseas", tok, map[string]string{"version": "overseas-2026-12-14"}); rec.Code != http.StatusNoContent {
		t.Fatalf("accept overseas consent: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/me/consents/documents", tok, map[string]any{"versions": documentVersions()}); rec.Code != http.StatusNoContent {
		t.Fatalf("accept document consent: %d %s", rec.Code, rec.Body.String())
	}
}
