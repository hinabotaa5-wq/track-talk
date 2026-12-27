package httpx_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

func residenceState(t *testing.T, h http.Handler, tok string) map[string]any {
	t.Helper()
	rec := doJSON(t, h, "GET", "/v1/me/residence", tok, nil)
	if rec.Code != 200 {
		t.Fatalf("get residence: %d %s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestGoogleRegistrationResidence(t *testing.T) {
	h := setup(t)
	id := uuid.New()
	googleToken, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub": id.String(), "aud": "authenticated", "exp": time.Now().Add(time.Hour).Unix(),
		"app_metadata": map[string]string{"provider": "google"},
	}).SignedString([]byte(testJWTSecret()))
	if err != nil {
		t.Fatal(err)
	}
	if got := residenceState(t, h, googleToken); got["purchase_allowed"] != false || got["purchase_reason"] != "residence_not_declared" {
		t.Fatalf("regular Google sign-in must leave residence undeclared: %v", got)
	}
	path := "/v1/me/residence/google-registration"
	nonGoogle := token(t, id)
	execSQLArgs(t, `DELETE FROM profile_residences WHERE user_id=$1`, id)
	if rec := doJSON(t, h, "POST", "/v1/me/consents/documents/refuse", googleToken, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("refuse documents: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, "POST", path, nonGoogle, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("missing Google identity: %d", rec.Code)
	}
	if rec := doJSON(t, h, "POST", path, googleToken, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("JP declaration: %d", rec.Code)
	}
	if got := residenceState(t, h, googleToken); got["country"] != "JP" || got["purchase_allowed"] != true {
		t.Fatalf("JP Google registration: %v", got)
	}
	execSQLArgs(t, `UPDATE profile_residences SET country = 'US', state = 'CA' WHERE user_id=$1`, id)
	if rec := doJSON(t, h, "POST", path, googleToken, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("repeat JP declaration: %d", rec.Code)
	}
	if got := residenceState(t, h, googleToken); got["country"] != "US" || got["state"] != "CA" {
		t.Fatalf("existing residence overwritten: %v", got)
	}
}

// US-01: 居住国・州の保存、州変更の再判定完了までの購入資格停止、
// 準州・対象外の停止、米国購入スイッチ既定OFFを確認する。
func TestResidenceGate(t *testing.T) {
	h := setupConfig(t, func(cfg *config.Config) { cfg.SignupProofSecret = "test-age-secret" })
	execSQLArgs(t, `DELETE FROM profile_residences`)
	execSQLArgs(t, `DELETE FROM consent_logs`)
	execSQLArgs(t, `DELETE FROM age_assessments`)
	id := uuid.New()
	tok := token(t, id)
	execSQLArgs(t, `DELETE FROM profile_residences WHERE user_id=$1`, id)
	versions := documentVersions()
	consent := func(country, state, dob string) int {
		rec := doJSON(t, h, "POST", "/v1/me/consents/residence", tok, map[string]any{
			"country": country, "state": state, "date_of_birth": dob, "language": "en",
			"versions":    map[string]string{"terms": versions["terms"], "privacy": versions["privacy"]},
			"us_versions": usConsentVersionsBody(),
		})
		return rec.Code
	}

	// 未申告は購入資格なし。
	if got := residenceState(t, h, tok); got["purchase_allowed"] != false || got["purchase_reason"] != "residence_not_declared" {
		t.Fatalf("undeclared: %v", got)
	}

	// 準州・対象外は保存されない。
	if code := consent("US", "PR", "2000-01-01"); code != 422 {
		t.Fatalf("territory consent: %d", code)
	}
	if code := consent("GB", "", "2000-01-01"); code != 422 {
		t.Fatalf("outside consent: %d", code)
	}
	var rows int
	queryRowArgs(t, `SELECT count(*) FROM profile_residences WHERE user_id=$1`, []any{id}, &rows)
	if rows != 0 {
		t.Fatal("residence saved for unsupported declaration")
	}

	// 米国成人で保存されるが、スイッチ既定OFFでは新規購入できない。
	if code := consent("US", "CA", "2000-01-01"); code != 200 {
		t.Fatalf("us consent: %d", code)
	}
	got := residenceState(t, h, tok)
	if got["country"] != "US" || got["state"] != "CA" || got["us_purchase_enabled"] != false ||
		got["purchase_allowed"] != false || got["purchase_reason"] != "us_purchase_disabled" {
		t.Fatalf("us residence: %v", got)
	}

	// 州変更を始めると再判定完了まで購入資格が停止する。
	rec := doJSON(t, h, "POST", "/v1/me/consents/residence/start", tok, map[string]any{
		"country": "US", "state": "MS",
	})
	if rec.Code != 200 {
		t.Fatalf("change start: %d %s", rec.Code, rec.Body.String())
	}
	got = residenceState(t, h, tok)
	if got["reassessment_pending"] != true || got["purchase_reason"] != "residence_reassessment_pending" {
		t.Fatalf("pending: %v", got)
	}
	// MSは21歳基準。20歳では変更が認められず、停止も解けない。
	if code := consent("US", "MS", "2006-01-01"); code != 422 {
		t.Fatalf("underage state change: %d", code)
	}
	got = residenceState(t, h, tok)
	if got["state"] != "CA" || got["reassessment_pending"] != true {
		t.Fatalf("after underage change: %v", got)
	}
	// 未成年判定から24時間は別の生年月日でも再判定しない（#2149）。
	if code := consent("US", "MS", "2000-01-01"); code != 429 {
		t.Fatalf("retry within 24h: %d", code)
	}
	execSQLArgs(t, `UPDATE age_assessments SET assessed_at=now()-interval '25 hours' WHERE user_id=$1`, id)
	// 成年判定が済めば保存され、停止が解ける（スイッチOFFの理由に戻る）。
	if code := consent("US", "MS", "2000-01-01"); code != 200 {
		t.Fatalf("adult state change: %d", code)
	}
	got = residenceState(t, h, tok)
	if got["state"] != "MS" || got["reassessment_pending"] != false ||
		got["purchase_reason"] != "us_purchase_disabled" {
		t.Fatalf("after adult change: %v", got)
	}

	// 日本申告では生年月日を聞かず、スイッチによらず購入資格がある。
	rec = doJSON(t, h, "POST", "/v1/me/consents/residence", tok, map[string]any{
		"country": "JP", "state": "", "language": "ja",
		"versions": map[string]string{"terms": versions["terms"], "privacy": versions["privacy"]},
	})
	if rec.Code != 200 {
		t.Fatalf("jp consent without dob: %d %s", rec.Code, rec.Body.String())
	}
	got = residenceState(t, h, tok)
	if got["country"] != "JP" || got["purchase_allowed"] != true {
		t.Fatalf("jp residence: %v", got)
	}

	// 生年月日の実値を持つ列が無いこと。
	var dobColumns int
	queryRowArgs(t, `SELECT count(*) FROM information_schema.columns
		WHERE table_name = 'profile_residences'
		  AND (column_name LIKE '%birth%' OR column_name LIKE '%dob%' OR column_name LIKE '%email%')`, nil, &dobColumns)
	if dobColumns != 0 {
		t.Fatal("dob/email column exists in profile_residences")
	}
}
