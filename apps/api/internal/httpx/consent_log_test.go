package httpx_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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
	underageDOB := time.Now().AddDate(-20, 0, 0).Format(time.DateOnly)
	underage := map[string]any{"country": "US", "state": "MS", "date_of_birth": underageDOB}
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
	residenceBody := map[string]any{
		"country": "US", "state": "CA", "date_of_birth": "2000-01-01", "language": "en",
		"versions": map[string]string{"terms": versions["terms"], "privacy": versions["privacy"]},
	}
	rec = doJSON(t, h, http.MethodPost, "/v1/me/consents/residence", tok, residenceBody)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "consent_version_changed") {
		t.Fatalf("residence without US consent: %d %s", rec.Code, rec.Body.String())
	}
	var logs int
	queryRowArgs(t, `SELECT count(*) FROM consent_logs WHERE user_id=$1`, []any{id}, &logs)
	if logs != 0 {
		t.Fatalf("consent logs without US consent: %d, want 0", logs)
	}
	usVersions := usConsentVersionsBody()
	residenceBody["us_versions"] = usVersions
	rec = doJSON(t, h, http.MethodPost, "/v1/me/consents/residence", tok, residenceBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("residence consent: %d %s", rec.Code, rec.Body.String())
	}
	// 英語化 R-01: 米国へ変更する場合は日本語文書への同意を求めず記録もしない
	// （旧クライアントが versions を併せて送っても同じ）。申告居住地は
	// US 同意ログの declared_value に残る。
	var jpLogs int
	queryRowArgs(t, `SELECT count(*) FROM consent_logs
		WHERE user_id=$1 AND kind IN ('terms','privacy','guidelines')`, []any{id}, &jpLogs)
	if jpLogs != 0 {
		t.Fatalf("japanese consent logs for US residence: %d, want 0", jpLogs)
	}
	var kind, version, language, judgment, declared string
	queryRowArgs(t, `SELECT kind, version, language, judgment_result, declared_value::text
		FROM consent_logs WHERE user_id=$1 AND kind='us_terms'`, []any{id},
		&kind, &version, &language, &judgment, &declared)
	if kind != "us_terms" || version != usVersions["terms"] || language != "en" || judgment != "consented" ||
		!strings.Contains(declared, `"country": "US"`) || !strings.Contains(declared, `"state": "CA"`) {
		t.Fatalf("consent log: %s %s %s %s %s", kind, version, language, judgment, declared)
	}
	var assessed int
	queryRowArgs(t, `SELECT count(*) FROM age_assessments WHERE user_id=$1 AND result='adult'`, []any{id}, &assessed)
	if assessed != 1 {
		t.Fatal("adult assessment not recorded separately")
	}

	for kind, version := range map[string]string{
		"us_terms": usVersions["terms"], "us_privacy": usVersions["privacy"],
		"us_consumer_health_data": usVersions["consumerHealthData"],
	} {
		var count int
		queryRowArgs(t, `SELECT count(*) FROM consent_logs
			WHERE user_id=$1 AND kind=$2 AND version=$3 AND language='en'
			  AND judgment_result='consented' AND order_id IS NULL`, []any{id, kind, version}, &count)
		if count != 1 {
			t.Errorf("%s consent logs: %d, want 1", kind, count)
		}
	}

	// 基準未満の居住国変更は同意を記録しない。
	rec = doJSON(t, h, "POST", "/v1/me/consents/residence", tok, map[string]any{
		"country": "US", "state": "MS", "date_of_birth": underageDOB, "language": "en",
		"versions":    map[string]string{"terms": versions["terms"], "privacy": versions["privacy"]},
		"us_versions": usVersions,
	})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "age_below_threshold") {
		t.Fatalf("underage residence: %d", rec.Code)
	}
	queryRowArgs(t, `SELECT count(*) FROM consent_logs WHERE user_id=$1`, []any{id}, &logs)
	if logs != 3 {
		t.Fatalf("consent logs after underage change: %d, want 3 (us_terms/us_privacy/us_consumer_health_data only)", logs)
	}
}
