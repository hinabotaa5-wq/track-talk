package httpx_test

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
)

func TestResidenceConsentUpdatesCouponClocks(t *testing.T) {
	h := setup(t)
	owner := uuid.New()
	tok := token(t, owner)
	setTestResidence(t, owner, "JP", "")

	couponID := func(kind string) string { return owner.String() + "-" + kind }
	for _, tc := range []struct{ kind, currency, status string }{
		{"jpy-available", "JPY", "available"},
		{"jpy-pending", "JPY", "pending"},
		{"jpy-reserved", "JPY", "reserved"},
		{"jpy-used", "JPY", "used"},
		{"jpy-expired", "JPY", "expired"},
		{"jpy-canceled", "JPY", "canceled"},
		{"jpy-past-deadline", "JPY", "available"},
		{"usd-available", "USD", "available"},
	} {
		execSQLArgs(t, `INSERT INTO commerce_coupons
			(owner_id, coupon_id, currency, status, face_minor, min_price_minor, expiry_months,
			 balance_minor, issued_at, expires_at, reservation_id, expiry_suspended)
			VALUES ($1,$2,$3,$4,650,2000,6,650,now() - interval '1 month',
			 CASE WHEN $4='pending' THEN NULL WHEN $5='jpy-past-deadline' THEN now() - interval '1 day' ELSE now() + interval '1 month' END,
			 CASE WHEN $4='reserved' THEN $2 ELSE NULL END, $4='pending')`, owner, couponID(tc.kind), tc.currency, tc.status, tc.kind)
	}
	t.Cleanup(func() { execSQLArgs(t, `DELETE FROM commerce_coupons WHERE owner_id=$1`, owner) })
	execSQLArgs(t, `INSERT INTO commerce_coupon_clock_stops
		(stop_id, coupon_id, started_at) VALUES ($1, $1, now() - interval '1 day')`, couponID("usd-available"))

	assertIntervals := func(kind string, wantTotal, wantOpen int) {
		t.Helper()
		var total, open int
		queryRowArgs(t, `SELECT count(*), count(*) FILTER (WHERE ended_at IS NULL)
			FROM commerce_coupon_clock_stops WHERE coupon_id=$1`, []any{couponID(kind)}, &total, &open)
		if total != wantTotal || open != wantOpen {
			t.Errorf("%s has %d intervals (%d open), want %d (%d open)", kind, total, open, wantTotal, wantOpen)
		}
	}
	versions := documentVersions()
	// stale は変更先で同意する文書の版を古くする。米国へ変更する場合は
	// US 文書（英語版が正式）だけに同意し、日本語文書の版は問わない
	// （英語化 R-01）。それ以外は日本語文書の現行版が必須。
	consent := func(country, state, dob string, stale bool, status int, reason string) {
		t.Helper()
		terms := versions["terms"]
		if stale && country != "US" {
			terms = "stale"
		}
		body := map[string]any{
			"country": country, "state": state, "language": "en",
			"versions": map[string]string{"terms": terms, "privacy": versions["privacy"]},
		}
		if country == "US" {
			usVersions := usConsentVersionsBody()
			if stale {
				usVersions["terms"] = "stale"
			}
			body["us_versions"] = usVersions
			if dob != "" {
				body["date_of_birth"] = dob
			}
		}
		rec := doJSON(t, h, http.MethodPost, "/v1/me/consents/residence", tok, body)
		if rec.Code != status || (reason != "" && errorCode(rec) != reason) {
			t.Fatalf("residence consent %s/%s: %d %s, want %d %s", country, state, rec.Code, rec.Body, status, reason)
		}
	}
	consent("US", "CA", "2000-01-01", true, 409, "consent_version_changed")
	consent("JP", "", "", true, 409, "consent_version_changed")
	consent("US", "CA", "2020-01-01", false, 422, "age_below_threshold")
	consent("US", "PR", "2000-01-01", false, 422, "residence_not_supported")
	consent("US", "CA", "", false, 422, "validation_error")
	assertIntervals("jpy-available", 0, 0)
	assertIntervals("usd-available", 1, 1)
	if got := residenceState(t, h, tok); got["country"] != "JP" {
		t.Fatalf("rejected requests changed residence: %v", got)
	}
	var logs int
	queryRowArgs(t, `SELECT count(*) FROM consent_logs WHERE user_id=$1`, []any{owner}, &logs)
	if logs != 0 {
		t.Fatalf("rejected requests added %d consent logs", logs)
	}

	// 未成年判定から24時間は再判定しない（#2149）。ここでは時計の確かめのため判定を24時間前にずらす。
	consent("US", "CA", "2000-01-01", false, 429, "age_assessment_locked")
	execSQLArgs(t, `UPDATE age_assessments SET assessed_at=now()-interval '25 hours' WHERE user_id=$1`, owner)
	for range 2 {
		consent("US", "CA", "2000-01-01", false, 200, "")
		for _, kind := range []string{"jpy-available", "jpy-pending", "jpy-reserved"} {
			assertIntervals(kind, 1, 1)
		}
		assertIntervals("usd-available", 1, 0)
	}
	for range 2 {
		consent("JP", "", "", false, 200, "")
		for _, kind := range []string{"jpy-available", "jpy-pending", "jpy-reserved"} {
			assertIntervals(kind, 1, 0)
		}
		assertIntervals("usd-available", 2, 1)
	}
	for _, kind := range []string{"jpy-used", "jpy-expired", "jpy-canceled", "jpy-past-deadline"} {
		assertIntervals(kind, 0, 0)
	}
	var suspended bool
	queryRowArgs(t, `SELECT expiry_suspended FROM commerce_coupons WHERE coupon_id=$1`, []any{couponID("jpy-pending")}, &suspended)
	if !suspended {
		t.Error("the existing expiry_suspended flag was cleared")
	}
}
