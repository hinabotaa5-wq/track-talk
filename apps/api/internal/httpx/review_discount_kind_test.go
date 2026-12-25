package httpx_test

import (
	"encoding/json"
	"net/http"
	"testing"
)

// #2492：選手本人の依頼詳細に割引の種類（discount_kind）を返す。紹介コードの20%引きは referral_code、
// 割引なしは null（画面は種類で「紹介コード割引（20%OFF）」／「クーポンで」を出し分ける）。
func TestRequesterReviewDetailDiscountKind(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	ownerID, owner := demoRequester(t, h, admin)
	_, buyer := demoRequester(t, h, admin)
	plain := capturedCardReviewWithReferral(t, h, owner, "")
	var code string
	queryRowArgs(t, "SELECT code FROM coaching_referral_codes WHERE owner_id=$1", []any{ownerID}, &code)
	coachID, _ := onDutyCoach(t, h, admin)
	execSQLArgs(t, `UPDATE coach_prices SET price_yen=999 WHERE coach_id=$1 AND plan='standard'`, coachID)

	body := reviewBodyFor(t, h, buyer)
	body["method"] = "card"
	body["requested_coach_id"] = coachID
	body["referral_code"] = code
	body["referral_discount"] = true
	rec := createReviewWith(t, withSource(h, "ad"), buyer, "card", body)
	var created reviewRequestView
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &created) != nil {
		t.Fatalf("discount review %d %s", rec.Code, rec.Body.String())
	}

	kindOf := func(token, id string) any {
		t.Helper()
		rec := doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+id, token, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("detail %d %s", rec.Code, rec.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		v, ok := out["discount_kind"]
		if !ok {
			t.Fatalf("discount_kind missing: %s", rec.Body.String())
		}
		return v
	}
	if got := kindOf(buyer, created.ID); got != "referral_code" {
		t.Fatalf("referral discount_kind=%v, want referral_code", got)
	}
	if got := kindOf(owner, plain); got != nil {
		t.Fatalf("no-discount discount_kind=%v, want null", got)
	}
}
