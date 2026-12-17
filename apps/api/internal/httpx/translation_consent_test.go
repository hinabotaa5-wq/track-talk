package httpx_test

import (
	"encoding/json"
	"net/http"
	"strings"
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

// 2026-12-18 運営者決定: 言語が異なるコーチへの申込みは翻訳同意が必須で、
// 同じ言語のコーチでは聞かない。GET の required もこれに一致する。
func TestTranslationConsentRequiredForDifferentLanguageCoach(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	coachID, _ := onDutyCoach(t, h, admin)
	ownerID, owner := demoRequester(t, h, admin)
	setLocale(t, ownerID, "ja")

	required := func() bool {
		rec := doJSON(t, h, http.MethodGet, "/v1/me/translation-consent?coach_id="+coachID.String(), owner, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("get consent %d %s", rec.Code, rec.Body.String())
		}
		var out struct {
			Required *bool `json:"required"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Required == nil {
			t.Fatalf("required missing: %s", rec.Body.String())
		}
		return *out.Required
	}
	create := func() (int, string) {
		body := reviewBodyFor(t, h, owner)
		body["method"] = "card"
		body["requested_coach_id"] = coachID.String()
		rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", owner, body)
		return rec.Code, rec.Body.String()
	}

	// 同じ言語（ja×ja）: 同意を求めず申し込める。
	setLocale(t, coachID, "ja")
	if required() {
		t.Fatal("same language coach should not require consent")
	}
	if code, body := create(); code != http.StatusCreated {
		t.Fatalf("same language create %d %s", code, body)
	}
	execSQLArgs(t, `DELETE FROM review_requests WHERE requester_id = $1`, ownerID)

	// 言語が異なる（en コーチ×ja 選手）: 同意なしは欄エラーで止まる。
	setLocale(t, coachID, "en")
	if !required() {
		t.Fatal("different language coach should require consent")
	}
	code, body := create()
	if code != http.StatusUnprocessableEntity || !strings.Contains(body, "translation_consent") {
		t.Fatalf("different language without consent = %d %s", code, body)
	}
	var n int
	queryRowArgs(t, `SELECT count(*)::int FROM review_requests WHERE requester_id = $1`, []any{ownerID}, &n)
	if n != 0 {
		t.Fatalf("review created without consent: %d", n)
	}

	// 同意すると申し込める。
	if rec := doJSON(t, h, http.MethodPost, "/v1/me/translation-consent", owner,
		map[string]any{"consented": true, "language": "ja"}); rec.Code != http.StatusOK {
		t.Fatalf("consent %d %s", rec.Code, rec.Body.String())
	}
	if code, body := create(); code != http.StatusCreated {
		t.Fatalf("different language with consent %d %s", code, body)
	}
	execSQLArgs(t, `DELETE FROM review_requests WHERE requester_id = $1`, ownerID)

	// 撤回すると、新しい申込みはまた止まる。
	if rec := doJSON(t, h, http.MethodPost, "/v1/me/translation-consent", owner,
		map[string]any{"consented": false, "language": "ja"}); rec.Code != http.StatusOK {
		t.Fatalf("withdraw %d %s", rec.Code, rec.Body.String())
	}
	if code, body := create(); code != http.StatusUnprocessableEntity || !strings.Contains(body, "translation_consent") {
		t.Fatalf("after withdraw = %d %s", code, body)
	}

	// coach_id なしの GET には required を含めない（設定画面）。
	rec := doJSON(t, h, http.MethodGet, "/v1/me/translation-consent", owner, nil)
	if strings.Contains(rec.Body.String(), `"required"`) {
		t.Fatalf("required without coach_id: %s", rec.Body.String())
	}
}
