package httpx_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// #2088: 初回購入の紹介コード20%割引、重ねがけ禁止、友達1人ごとのpending付与と
// 履行完了+48時間後の有効化、相殺残高の表示を確認する。
func TestReferralBoth20OffDiscountAndGrant(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	ownerID, owner := demoRequester(t, h, admin)
	buyerID, buyer := demoRequester(t, h, admin)
	capturedCardReviewWithReferral(t, h, owner, "")
	var code string
	queryRowArgs(t, "SELECT code FROM coaching_referral_codes WHERE owner_id=$1", []any{ownerID}, &code)

	coachID, coach := onDutyCoach(t, h, admin)
	execSQLArgs(t, `UPDATE coach_prices SET price_yen=999 WHERE coach_id=$1 AND plan='standard'`, coachID)

	// 重ねがけは明示エラー。
	body := reviewBodyFor(t, h, buyer)
	body["method"] = "card"
	body["requested_coach_id"] = coachID
	body["referral_code"] = code
	body["referral_discount"] = true
	body["use_coupon"] = true
	if rec := createReviewWith(t, h, buyer, "card", body); rec.Code == http.StatusCreated ||
		!strings.Contains(rec.Body.String(), "discount_stacking_not_allowed") {
		t.Fatalf("stacking %d %s", rec.Code, rec.Body.String())
	}

	// 初回20%割引: 999円 -> 199円割引。
	body["use_coupon"] = false
	rec := createReviewWith(t, h, buyer, "card", body)
	var created reviewRequestView
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &created) != nil {
		t.Fatalf("discount review %d %s", rec.Code, rec.Body.String())
	}
	var kind string
	var gross, net int
	queryRowArgs(t, `SELECT discount_kind, discount_gross_yen, coupon_discount_yen
		FROM review_requests WHERE id=$1`, []any{created.ID}, &kind, &gross, &net)
	if kind != "referral_code" || gross != 199 || net != 199 {
		t.Fatalf("snapshot kind=%s gross=%d net=%d", kind, gross, net)
	}
	authorizeReview(t, h, created.ID, "pi_card_"+uuid.NewString())
	if rec := doJSON(t, h, http.MethodPost, "/v1/coach/requests/"+created.ID+"/start", coach, nil); rec.Code != 200 {
		t.Fatalf("start %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+created.ID+"/response", coach, responseBody()); rec.Code != 200 {
		t.Fatalf("return %d %s", rec.Code, rec.Body.String())
	}
	// 紹介者へpending 1枚。期限前は使えない。
	var pending int
	queryRowArgs(t, `SELECT count(*) FROM referral_grants WHERE referrer_id=$1 AND buyer_id=$2 AND status='pending'`,
		[]any{ownerID, buyerID}, &pending)
	if pending != 1 {
		t.Fatalf("pending grants = %d", pending)
	}
	if rec := doJSON(t, h, http.MethodGet, "/v1/me/coaching/coupons", owner, nil); rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"pending"`) {
		t.Fatalf("coupons pending %d %s", rec.Code, rec.Body.String())
	}
	// due_at を過去にすると読み取りで有効化し、期限は有効化から6か月。
	execSQLArgs(t, `UPDATE review_requests SET due_at=now()-interval '1 hour' WHERE id=$1`, created.ID)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me/coaching/coupons", owner, nil); rec.Code != 200 {
		t.Fatalf("coupons activate %d %s", rec.Code, rec.Body.String())
	}
	var status string
	var expiryOK bool
	queryRowArgs(t, `SELECT c.status, c.expires_at > now()+interval '5 months'
		FROM referral_grants g JOIN coaching_coupons c ON c.id=g.coaching_coupon_id
		WHERE g.referrer_id=$1 AND g.buyer_id=$2`, []any{ownerID, buyerID}, &status, &expiryOK)
	if status != "unused" || !expiryOK {
		t.Fatalf("activated status=%s expiryOK=%v", status, expiryOK)
	}
	// 2回目は初回割引不可（理由付き）。
	body2 := reviewBodyFor(t, h, buyer)
	body2["method"] = "card"
	body2["requested_coach_id"] = coachID
	body2["referral_code"] = code
	body2["referral_discount"] = true
	if rec := createReviewWith(t, h, buyer, "card", body2); rec.Code == http.StatusCreated ||
		!strings.Contains(rec.Body.String(), "already_counted") && !strings.Contains(rec.Body.String(), "not_first_purchase") {
		t.Fatalf("second discount %d %s", rec.Code, rec.Body.String())
	}
	// 相殺残高はクーポン画面APIに出る。
	execSQLArgs(t, `SELECT referral_offset_apply($1::uuid,'JPY',150,'test','test-offset-2088-'||$1::text)`, ownerID)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me/coaching/coupons", owner, nil); rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"offset_yen":150`) {
		t.Fatalf("offset %d %s", rec.Code, rec.Body.String())
	}
}
