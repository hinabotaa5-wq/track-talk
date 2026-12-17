package httpx_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"
)

// 翻訳同意（#1955）: 同意・撤回が記録され、最新状態が返る。
func TestTranslationConsentRecordAndWithdraw(t *testing.T) {
	h := setup(t)
	user := uuid.New()
	tok := token(t, user)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tok, nil); rec.Code != http.StatusOK {
		t.Fatalf("me %d", rec.Code)
	}
	type consentOut struct {
		Consented bool   `json:"consented"`
		State     string `json:"state"`
		Version   string `json:"version"`
	}
	get := func() consentOut {
		rec := doJSON(t, h, http.MethodGet, "/v1/me/translation-consent", tok, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("get consent %d %s", rec.Code, rec.Body.String())
		}
		var out consentOut
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if out := get(); out.Consented || out.State != "none" {
		t.Fatalf("initial = %+v", out)
	}
	rec := doJSON(t, h, http.MethodPost, "/v1/me/translation-consent", tok,
		map[string]any{"consented": true, "language": "ja"})
	if rec.Code != http.StatusOK {
		t.Fatalf("consent %d %s", rec.Code, rec.Body.String())
	}
	if out := get(); !out.Consented || out.State != "consented" || out.Version == "" {
		t.Fatalf("after consent = %+v", out)
	}
	rec = doJSON(t, h, http.MethodPost, "/v1/me/translation-consent", tok,
		map[string]any{"consented": false, "language": "ja"})
	if rec.Code != http.StatusOK {
		t.Fatalf("withdraw %d %s", rec.Code, rec.Body.String())
	}
	if out := get(); out.Consented || out.State != "withdrawn" {
		t.Fatalf("after withdraw = %+v", out)
	}
	// 記録に日時・版が残る。
	var n int
	queryRowArgs(t, `SELECT count(*)::int FROM consent_logs
		WHERE user_id=$1 AND kind='translation' AND version<>'' AND consented_at IS NOT NULL`,
		[]any{user}, &n)
	if n != 2 {
		t.Fatalf("consent log rows = %d", n)
	}
}
