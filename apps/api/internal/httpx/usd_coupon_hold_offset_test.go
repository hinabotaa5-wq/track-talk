package httpx_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

// #2488：ドルのクーポン確保で紹介の相殺を差し引いたあと、払われずに確保が切れたら相殺を戻す
// （円の releaseReviewCoupon と同じ結果）。同じ確保の解放を何度回しても二重に戻らない。
// 払った注文では、確保は支払いで消費され、相殺は戻らない（戻すのは全額返金のときだけ）。
func TestUSDCouponHoldExpiryRestoresReferralOffset(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripeConfigWithProviders(t, func(cfg *config.Config) { cfg.USPurchaseEnabled = true; cfg.CoachingEnabled = true }, syntheticUSRates{}, syntheticTTM{})
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	seedUSDCheckoutPrices(t, coach)
	uid, tok := demoRequester(t, h, admin)
	registerTaxState(t, "KY")
	setTestResidence(t, uid, "US", "KY")
	setTestAdultAssessment(t, uid, "KY")
	seedUSConsents(t, uid)

	offset := func() int64 {
		t.Helper()
		var bal int64
		queryRowArgs(t, `SELECT COALESCE((SELECT balance_minor FROM referral_offsets WHERE owner_id=$1 AND currency='USD'),0)`, []any{uid}, &bal)
		return bal
	}
	newCoupon := func() string {
		t.Helper()
		id := "hold-offset-" + uuid.NewString()
		execSQLArgs(t, `INSERT INTO commerce_coupons
			(coupon_id, owner_id, currency, face_minor, min_price_minor, expiry_months, balance_minor,
			 status, issued_at, available_at, expires_at)
			VALUES ($1, $2, 'USD', 650, 2000, 6, 650, 'available', now(), now(), now()+interval '6 months')`, id, uid)
		t.Cleanup(func() { execSQLArgs(t, `DELETE FROM commerce_coupons WHERE coupon_id=$1`, id) })
		return id
	}
	checkout := func() (string, usTaxQuoteView) {
		t.Helper()
		body := addUSConsentBody(reviewBodyFor(t, h, tok))
		body["method"] = "card"
		q := attachUSDQuote(t, h, tok, body, coach, "standard", "KY", true)
		rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tok, body)
		var created struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || rec.Code != http.StatusCreated {
			t.Fatalf("checkout %d %s: %v", rec.Code, rec.Body, err)
		}
		id := created.ID
		t.Cleanup(func() {
			execSQLArgs(t, `DELETE FROM review_requests WHERE id=$1`, id)
			execSQLArgs(t, `DELETE FROM commerce_us_checkouts WHERE order_id=$1`, id)
			execSQLArgs(t, `DELETE FROM commerce_orders WHERE order_id=$1`, id)
		})
		return id, q
	}
	// 紹介の取消しで付いた借り（相殺残高）が $3.00 ある。
	execSQLArgs(t, `SELECT referral_offset_apply($1,'USD',300,'grant_used_canceled',$2)`, uid, "test-offset:"+uuid.NewString())

	// 1. 確保 → 未払いのまま期限切れ → 相殺が戻り、クーポンは満額に戻る。
	couponID := newCoupon()
	orderID, q := checkout()
	var applied int64
	queryRowArgs(t, `SELECT offset_applied_cents FROM commerce_us_checkouts WHERE order_id=$1`, []any{orderID}, &applied)
	if applied != 300 || offset() != 0 || q.CouponCents != 350 {
		t.Fatalf("hold applied=%d offset=%d coupon_cents=%d, want 300/0/350", applied, offset(), q.CouponCents)
	}
	execSQLArgs(t, `UPDATE commerce_coupons SET reservation_ends_at=now()-interval '1 second' WHERE coupon_id=$1`, couponID)
	if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK {
		t.Fatalf("tick %d %s", rec.Code, rec.Body)
	}
	var status string
	var balance, held int64
	queryRowArgs(t, `SELECT status, balance_minor, reserved_minor FROM commerce_coupons WHERE coupon_id=$1`, []any{couponID}, &status, &balance, &held)
	if status != "available" || balance != 650 || held != 0 {
		t.Fatalf("coupon after expiry %s balance=%d held=%d", status, balance, held)
	}
	if got := offset(); got != 300 {
		t.Fatalf("offset after unpaid hold expiry %d, want 300", got)
	}

	// 2. もう一度回しても二重に戻らない。
	if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK {
		t.Fatalf("tick %d %s", rec.Code, rec.Body)
	}
	if got := offset(); got != 300 {
		t.Fatalf("offset after second tick %d, want 300", got)
	}
	var events int
	queryRowArgs(t, `SELECT count(*) FROM referral_offset_events WHERE owner_id=$1 AND source_id=$2`, []any{uid, "offset-restore:" + orderID}, &events)
	if events != 1 {
		t.Fatalf("offset restore events %d, want 1", events)
	}

	// 3. 払った注文：確保は消費され、期限を過ぎても相殺は戻らない。
	coupon2 := newCoupon()
	paidID, pq := checkout()
	if offset() != 0 {
		t.Fatalf("second hold did not apply the offset: %d", offset())
	}
	var sessionID string
	queryRowArgs(t, `SELECT checkout_id FROM commerce_us_checkouts WHERE order_id=$1`, []any{paidID}, &sessionID)
	if rec := stripeWebhook(t, h, testWebhookSecret, "checkout.session.completed", map[string]any{
		"id": sessionID, "payment_status": "paid", "payment_intent": "pi_hold_offset_" + uuid.NewString(),
		"amount_total": pq.TotalCents, "currency": "usd", "client_reference_id": paidID, "livemode": false,
		"metadata": map[string]string{"kind": "commerce_us", "order_id": paidID},
	}); rec.Code != http.StatusOK {
		t.Fatalf("webhook %d %s", rec.Code, rec.Body)
	}
	execSQLArgs(t, `UPDATE commerce_coupons SET reservation_ends_at=now()-interval '1 second' WHERE coupon_id=$1`, coupon2)
	if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK {
		t.Fatalf("tick %d %s", rec.Code, rec.Body)
	}
	if got := offset(); got != 0 {
		t.Fatalf("offset restored for a paid order: %d", got)
	}
	queryRowArgs(t, `SELECT status, reserved_minor FROM commerce_coupons WHERE coupon_id=$1`, []any{coupon2}, &status, &held)
	if status == "reserved" || held != 0 {
		t.Fatalf("paid coupon still held: %s held=%d", status, held)
	}
}
