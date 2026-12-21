package httpx_test

// #2151: 支払い画面の開き直しでは紹介コードを受け付けない。申込み時に紹介コード割引が付いた依頼は
// 申込み時のコードと金額のまま、それ以外は割引されない支払いに紹介を記録しない。

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"
)

// payAgainCreate は紹介コード（任意・割引付き）で申し込み、支払い画面を作ったまま払わずに置く。
func payAgainCreate(t *testing.T, h http.Handler, admin, tok, code string) string {
	t.Helper()
	coachID, _ := onDutyCoach(t, h, admin)
	setStandardPrice(t, coachID, 5000)
	body := reviewBodyFor(t, h, tok)
	body["method"] = "card"
	body["requested_coach_id"] = coachID
	if code != "" {
		body["referral_code"] = code
		body["referral_discount"] = true
	}
	rec := createReviewWith(t, h, tok, "card", body)
	var created reviewRequestView
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &created) != nil || created.ID == "" {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	return created.ID
}

// payAgain は既存の支払い画面を使えない状態にしてから開き直し、新しい支払いの金額と紹介コードを返す。
func payAgain(t *testing.T, h http.Handler, tok, requestID, code string) (amount int, referral *string) {
	t.Helper()
	execSQLArgs(t, `UPDATE review_payments SET session_expires_at=now() WHERE request_id=$1`, requestID)
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+requestID+"/checkout", tok,
		map[string]any{"method": "card", "referral_code": code})
	if rec.Code != http.StatusOK {
		t.Fatalf("pay again %d %s", rec.Code, rec.Body.String())
	}
	queryRowArgs(t, `SELECT amount_yen, referral_code FROM review_payments WHERE request_id=$1 ORDER BY created_at DESC LIMIT 1`,
		[]any{requestID}, &amount, &referral)
	return
}

func TestPayAgainIgnoresReferralCodeWithoutSnapshot(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	ownerID, _, code := rbOwner(t, h, admin)
	_, buyer := demoRequester(t, h, admin)
	req := payAgainCreate(t, h, admin, buyer, "")
	var created int
	queryRowArgs(t, `SELECT amount_yen FROM review_payments WHERE request_id=$1`, []any{req}, &created)
	amount, referral := payAgain(t, h, buyer, req, code)
	if amount != created || referral != nil {
		t.Fatalf("pay again amount=%d (created %d) referral=%v", amount, created, referral)
	}
	authorizeReview(t, h, req, "pi_card_"+uuid.NewString())
	if rec := tick(t, h, "tick-secret"); rec.Code != 200 {
		t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
	}
	if n := scalar(t, `SELECT count(*) FROM referral_grants WHERE referrer_id=$1`, ownerID); n != 0 {
		t.Fatalf("grant recorded for undiscounted pay-again: %d", n)
	}
}

func TestPayAgainKeepsSnapshotReferralCode(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	_, _, code := rbOwner(t, h, admin)
	_, _, other := rbOwner(t, h, admin)
	_, buyer := demoRequester(t, h, admin)
	req := payAgainCreate(t, h, admin, buyer, code)
	var created int
	var createdCode *string
	queryRowArgs(t, `SELECT amount_yen, referral_code FROM review_payments WHERE request_id=$1`, []any{req}, &created, &createdCode)
	if created != 4000 || createdCode == nil || *createdCode != code {
		t.Fatalf("created amount=%d code=%v", created, createdCode)
	}
	amount, referral := payAgain(t, h, buyer, req, other)
	if amount != created || referral == nil || *referral != code {
		t.Fatalf("pay again amount=%d referral=%v, want %d %s", amount, referral, created, code)
	}
}

// 既存の有効な支払い画面は従来どおり作り直さずに返す。
func TestPayAgainReusesOpenSession(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	_, buyer := demoRequester(t, h, admin)
	req := payAgainCreate(t, h, admin, buyer, "")
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+req+"/checkout", buyer, map[string]any{"method": "card"})
	if rec.Code != http.StatusOK {
		t.Fatalf("pay again %d %s", rec.Code, rec.Body.String())
	}
	if n := scalar(t, `SELECT count(*) FROM review_payments WHERE request_id=$1`, req); n != 1 {
		t.Fatalf("payments %d, want 1 (reused)", n)
	}
}
