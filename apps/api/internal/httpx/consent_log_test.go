package httpx_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

func ageRequest(t *testing.T, h http.Handler, cookie string, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/v1/age-assessments", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// CM-04: 同意ログに区別・版・言語・日時・申告値・判定結果が残り、
// 生年月日の実値が永続化されず、基準未満ではアカウントもメールも残らない。
func TestConsentLogAndAgeAssessment(t *testing.T) {
	h := setupConfig(t, func(cfg *config.Config) { cfg.SignupProofSecret = "test-age-secret" })
	execSQLArgs(t, `DELETE FROM consent_logs`)
	execSQLArgs(t, `DELETE FROM age_assessments`)
	execSQLArgs(t, `DELETE FROM document_consents`)

	// 基準未満（MSは21歳基準、20歳）: 422、アカウントもメールも残らない。
	underage := map[string]any{"country": "US", "state": "MS", "date_of_birth": "2006-01-01"}
	rec := ageRequest(t, h, "", underage)
	if rec.Code != 422 {
		t.Fatalf("underage: %d %s", rec.Code, rec.Body.String())
	}
	cookie := rec.Header().Get("Set-Cookie")
	if cookie == "" {
		t.Fatal("age session cookie not set")
	}
	cookie = strings.Split(cookie, ";")[0]
	var profiles int
	queryRowArgs(t, `SELECT count(*) FROM profiles`, nil, &profiles)
	if profiles != 0 {
		t.Fatal("account created for underage")
	}
	var state, result, method string
	var threshold int
	queryRowArgs(t, `SELECT declared_state, result, method, threshold_age FROM age_assessments`, nil,
		&state, &result, &method, &threshold)
	if state != "MS" || result != "underage" || method != "self_declared_dob" || threshold != 21 {
		t.Fatalf("assessment record: %s %s %s %d", state, result, method, threshold)
	}
	// 生年月日の実値を持つ列が無いこと。
	var dobColumns int
	queryRowArgs(t, `SELECT count(*) FROM information_schema.columns
		WHERE table_name IN ('age_assessments','consent_logs')
		  AND (column_name LIKE '%birth%' OR column_name LIKE '%dob%' OR column_name LIKE '%email%')`, nil, &dobColumns)
	if dobColumns != 0 {
		t.Fatal("dob/email column exists")
	}

	// 再入力は1回まで。2回目の基準未満の後は24時間受け付けない。
	if rec := ageRequest(t, h, cookie, underage); rec.Code != 422 {
		t.Fatalf("retry 1: %d", rec.Code)
	}
	if rec := ageRequest(t, h, cookie, underage); rec.Code != 429 {
		t.Fatalf("retry 2: %d %s", rec.Code, rec.Body.String())
	}

	// 居住国変更: 変更先の同意と年齢判定を再取得して汎用ログに残す。
	id := uuid.New()
	tok := token(t, id)
	versions := documentVersions()
	rec = doJSON(t, h, "POST", "/v1/me/consents/residence", tok, map[string]any{
		"country": "US", "state": "CA", "date_of_birth": "2000-01-01", "language": "en",
		"versions": map[string]string{"terms": versions["terms"], "privacy": versions["privacy"]},
	})
	if rec.Code != 200 {
		t.Fatalf("residence consent: %d %s", rec.Code, rec.Body.String())
	}
	var kind, version, language, judgment, declared string
	queryRowArgs(t, `SELECT kind, version, language, judgment_result, declared_value::text
		FROM consent_logs WHERE user_id=$1 AND kind='terms'`, []any{id},
		&kind, &version, &language, &judgment, &declared)
	if kind != "terms" || version != versions["terms"] || language != "en" || judgment != "consented" ||
		!strings.Contains(declared, `"country": "US"`) || !strings.Contains(declared, `"state": "CA"`) {
		t.Fatalf("consent log: %s %s %s %s %s", kind, version, language, judgment, declared)
	}
	var assessed int
	queryRowArgs(t, `SELECT count(*) FROM age_assessments WHERE user_id=$1 AND result='adult'`, []any{id}, &assessed)
	if assessed != 1 {
		t.Fatal("adult assessment not recorded separately")
	}

	// 基準未満の居住国変更は同意を記録しない。
	rec = doJSON(t, h, "POST", "/v1/me/consents/residence", tok, map[string]any{
		"country": "US", "state": "MS", "date_of_birth": "2006-01-01", "language": "en",
		"versions": map[string]string{"terms": versions["terms"], "privacy": versions["privacy"]},
	})
	if rec.Code != 422 {
		t.Fatalf("underage residence: %d", rec.Code)
	}
	var logs int
	queryRowArgs(t, `SELECT count(*) FROM consent_logs WHERE user_id=$1`, []any{id}, &logs)
	if logs != 2 {
		t.Fatalf("consent logs after underage change: %d", logs)
	}
}
