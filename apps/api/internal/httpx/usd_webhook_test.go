package httpx_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

// A09: USD Webhook の完了・再送・順序逆転・改変・署名不正。
func TestUSDWebhookCompletesOnce(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, fake := setupStripeConfigWithProviders(t, func(cfg *config.Config) { cfg.USPurchaseEnabled = true; cfg.CoachingEnabled = true }, syntheticUSRates{}, syntheticTTM{})
	admin := adminToken(t, h)
	coach, coachSession := onDutyCoach(t, h, admin)
	seedUSDCheckoutPrices(t, coach)
	uid, tok := demoRequester(t, h, admin)
	registerTaxState(t, "KY")
	setTestResidence(t, uid, "US", "KY")
	setTestAdultAssessment(t, uid, "KY")
	seedUSConsents(t, uid)
	couponID := "webhook-test-" + uuid.NewString()
	execSQLArgs(t, `INSERT INTO commerce_coupons
		(coupon_id, owner_id, currency, face_minor, min_price_minor, expiry_months, balance_minor,
		 status, issued_at, available_at, expires_at)
		VALUES ($1, $2, 'USD', 650, 2000, 6, 650, 'available', now(), now(), now()+interval '6 months')`, couponID, uid)
	t.Cleanup(func() { execSQLArgs(t, `DELETE FROM commerce_coupons WHERE coupon_id=$1`, couponID) })
	body := reviewBodyFor(t, h, tok)
	body["method"] = "card"
	body = addUSConsentBody(body)
	q := attachUSDQuote(t, h, tok, body, coach, "standard", "KY", true)
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tok, body)
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || rec.Code != http.StatusCreated {
		t.Fatalf("checkout %d %s: %v", rec.Code, rec.Body, err)
	}
	orderID := created.ID
	// A new checkout would now be blocked, but the existing order must proceed.
	seedDueUSDReward(t, coach)
	execSQLArgs(t, `UPDATE coach_matrix_records SET tax_status='unconfirmed' WHERE coach_id=$1`, coach)
	t.Cleanup(func() {
		execSQLArgs(t, `DELETE FROM review_requests WHERE id=$1`, orderID)
		execSQLArgs(t, `DELETE FROM commerce_us_checkouts WHERE order_id=$1`, orderID)
		execSQLArgs(t, `DELETE FROM commerce_orders WHERE order_id=$1`, orderID)
	})
	var sessionID string
	queryRowArgs(t, `SELECT checkout_id FROM commerce_us_checkouts WHERE order_id=$1`, []any{orderID}, &sessionID)
	object := func(amount int64) map[string]any {
		return map[string]any{
			"id": sessionID, "payment_status": "paid", "payment_intent": "pi_usd_webhook",
			"amount_total": amount, "currency": "usd", "client_reference_id": orderID,
			"livemode": false,
			"metadata": map[string]string{"kind": "commerce_us", "order_id": orderID},
		}
	}
	// 金額改変は確定しない。
	if rec := stripeWebhook(t, h, testWebhookSecret, "checkout.session.completed", object(q.TotalCents+1)); rec.Code == http.StatusOK {
		t.Fatalf("mismatched amount accepted: %d", rec.Code)
	}
	// 署名不正は拒否され状態が変わらない。
	if rec := stripeWebhook(t, h, "whsec_wrong", "checkout.session.completed", object(q.TotalCents)); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad signature: %d %s", rec.Code, rec.Body)
	}
	var requests int
	queryRowArgs(t, `SELECT count(*) FROM review_requests WHERE id=$1`, []any{orderID}, &requests)
	if requests != 0 {
		t.Fatalf("request created before valid completion: %d", requests)
	}
	// 正常完了→再送→完了後の期限切れ（順序逆転）でも1回だけ確定する。
	for _, typ := range []string{"checkout.session.completed", "checkout.session.completed", "checkout.session.expired"} {
		if rec := stripeWebhook(t, h, testWebhookSecret, typ, object(q.TotalCents)); rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", typ, rec.Code, rec.Body)
		}
	}
	var cleared bool
	queryRowArgs(t, `SELECT application='{}'::jsonb AND cardinality(video_public_ids)>0 AND billing_zip<>'' FROM commerce_us_checkouts WHERE order_id=$1`, []any{orderID}, &cleared)
	if !cleared {
		t.Fatal("checkout application was not cleared selectively")
	}
	var state, unitState, reservation, couponStatus string
	var paid bool
	queryRowArgs(t, `SELECT state, paid_at IS NOT NULL FROM commerce_orders WHERE order_id=$1`, []any{orderID}, &state, &paid)
	queryRowArgs(t, `SELECT state FROM commerce_units WHERE order_id=$1`, []any{orderID}, &unitState)
	queryRowArgs(t, `SELECT status FROM commerce_capacity_reservations WHERE reservation_id=$1`, []any{orderID}, &reservation)
	queryRowArgs(t, `SELECT status FROM commerce_coupons WHERE coupon_id=$1`, []any{couponID}, &couponStatus)
	queryRowArgs(t, `SELECT count(*) FROM review_requests WHERE id=$1 AND coach_id=$2`, []any{orderID, coach}, &requests)
	if state != "in_progress" || !paid || unitState != "awaiting_answer" ||
		reservation != "consumed" || requests != 1 {
		t.Fatalf("state=%s paid=%v unit=%s reservation=%s coupon=%s requests=%d",
			state, paid, unitState, reservation, couponStatus, requests)
	}
	var balance, held int64
	queryRowArgs(t, `SELECT balance_minor, reserved_minor FROM commerce_coupons WHERE coupon_id=$1`, []any{couponID}, &balance, &held)
	if balance != 0 || held != 0 {
		t.Fatalf("coupon balance=%d held=%d after commit", balance, held)
	}
	if start := doJSON(t, h, http.MethodPost, "/v1/coach/requests/"+orderID+"/start", coachSession, nil); start.Code != 200 {
		t.Fatalf("start %d %s", start.Code, start.Body)
	}
	// 返金側が先に進んでいる場合は回答を含めて取り消す。
	for _, state := range []string{"unfulfilled_awaiting_refund", "refund_approved_awaiting_execution"} {
		execSQLArgs(t, "UPDATE commerce_units SET state=$2 WHERE order_id=$1", orderID, state)
		res := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+orderID+"/response", coachSession, responseBody())
		if res.Code != 409 {
			t.Fatalf("return during %s: %d %s", state, res.Code, res.Body)
		}
		var rolledBack bool
		queryRowArgs(t, `SELECT status='in_review' AND NOT EXISTS(SELECT 1 FROM review_responses WHERE request_id=$1) FROM review_requests WHERE id=$1`, []any{orderID}, &rolledBack)
		if !rolledBack {
			t.Fatal("response persisted during refund")
		}
	}
	execSQLArgs(t, "UPDATE commerce_units SET state='awaiting_answer' WHERE order_id=$1", orderID)
	if res := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+orderID+"/response", coachSession, responseBody()); res.Code != http.StatusOK {
		t.Fatalf("return %d %s", res.Code, res.Body)
	}
	var completed bool
	queryRowArgs(t, `SELECT state FROM commerce_units WHERE order_id=$1`, []any{orderID}, &unitState)
	queryRowArgs(t, `SELECT provision_completed_at IS NOT NULL FROM commerce_orders WHERE order_id=$1`, []any{orderID}, &completed)
	if unitState != "provided" || !completed {
		t.Fatalf("state=%s completed=%v", unitState, completed)
	}

	execSQLArgs(t, "UPDATE commerce_units SET submitted_at=now()-interval '49 hours' WHERE order_id=$1", orderID)
	if res := tick(t, h, "tick-secret"); res.Code != 200 {
		t.Fatalf("tick %d", res.Code)
	}
	if len(fake.refundList()) != 0 {
		t.Fatal("returned order refunded")
	}
	var delivery, refund int
	queryRowArgs(t, `SELECT count(*) FILTER (WHERE kind='delivery'),count(*) FILTER (WHERE kind='refund') FROM order_record_events WHERE order_id=$1`, []any{orderID}, &delivery, &refund)
	if delivery != 1 || refund != 0 {
		t.Fatalf("delivery=%d refund=%d", delivery, refund)
	}
	queryRowArgs(t, `SELECT balance_minor, reserved_minor FROM commerce_coupons WHERE coupon_id=$1`, []any{couponID}, &balance, &held)
	if balance != 0 || held != 0 {
		t.Fatal("coupon changed after return")
	}

}

// A09: 支払い前の期限切れで Session を閉じ、注文は未払いのまま残る。
func TestUSDWebhookExpiredBeforePayment(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripeConfigWithSalesTax(t, func(cfg *config.Config) { cfg.USPurchaseEnabled = true }, syntheticUSRates{})
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	seedUSDCheckoutPrices(t, coach)
	uid, tok := demoRequester(t, h, admin)
	setTestResidence(t, uid, "US", "PA")
	setTestAdultAssessment(t, uid, "PA")
	seedUSConsents(t, uid)
	body := reviewBodyFor(t, h, tok)
	body["method"] = "card"
	body = addUSConsentBody(body)
	q := attachUSDQuote(t, h, tok, body, coach, "standard", "PA", false)
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tok, body)
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || rec.Code != http.StatusCreated {
		t.Fatalf("checkout %d %s: %v", rec.Code, rec.Body, err)
	}
	orderID := created.ID
	t.Cleanup(func() {
		execSQLArgs(t, `DELETE FROM commerce_us_checkouts WHERE order_id=$1`, orderID)
		execSQLArgs(t, `DELETE FROM commerce_orders WHERE order_id=$1`, orderID)
	})
	var sessionID string
	queryRowArgs(t, `SELECT checkout_id FROM commerce_us_checkouts WHERE order_id=$1`, []any{orderID}, &sessionID)
	object := map[string]any{
		"id": sessionID, "payment_status": "unpaid", "amount_total": q.TotalCents,
		"currency": "usd", "client_reference_id": orderID, "livemode": false,
		"metadata": map[string]string{"kind": "commerce_us", "order_id": orderID},
	}
	if rec := stripeWebhook(t, h, testWebhookSecret, "checkout.session.expired", object); rec.Code != http.StatusOK {
		t.Fatalf("expired: %d %s", rec.Code, rec.Body)
	}
	var closed, paid bool
	queryRowArgs(t, `SELECT c.closed_at IS NOT NULL, o.paid_at IS NOT NULL
		FROM commerce_us_checkouts c JOIN commerce_orders o USING (order_id)
		WHERE c.order_id=$1`, []any{orderID}, &closed, &paid)
	if !closed || paid {
		t.Fatalf("closed=%v paid=%v", closed, paid)
	}
}

// Simulate a live payment entirely through the local Stripe fake.
func TestUSDWebhookReferral(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripeConfigWithSalesTax(t, func(cfg *config.Config) { cfg.USPurchaseEnabled = true }, syntheticUSRates{})
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	seedUSDCheckoutPrices(t, coach)
	uid, tok := demoRequester(t, h, admin)
	setTestResidence(t, uid, "US", "KY")
	setTestAdultAssessment(t, uid, "KY")
	seedUSConsents(t, uid)
	execSQLArgs(t, "SELECT coaching_issue_referral_code($1,'purchase',NULL,NULL)", coach)
	var code string
	queryRowArgs(t, "SELECT code FROM coaching_referral_codes WHERE owner_id=$1 AND closed_at IS NULL", []any{coach}, &code)
	body := addUSConsentBody(reviewBodyFor(t, h, tok))
	body["method"] = "card"
	body["referral_code"] = code
	quote := attachUSDQuote(t, h, tok, body, coach, "standard", "KY", false)
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tok, body)
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || rec.Code != http.StatusCreated {
		t.Fatalf("checkout: %d %s", rec.Code, rec.Body)
	}
	id := created.ID
	t.Cleanup(func() {
		execSQLArgs(t, "DELETE FROM commerce_referral_counts WHERE order_id=$1", id)
		execSQLArgs(t, "DELETE FROM review_requests WHERE id=$1", id)
		execSQLArgs(t, "DELETE FROM commerce_us_checkouts WHERE order_id=$1", id)
		execSQLArgs(t, "DELETE FROM commerce_orders WHERE order_id=$1", id)
	})
	body["referral_code"] = ""
	if retry := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tok, body); retry.Code != http.StatusConflict {
		t.Fatalf("changed referral: %d %s", retry.Code, retry.Body)
	}
	var session string
	queryRowArgs(t, "SELECT checkout_id FROM commerce_us_checkouts WHERE order_id=$1 AND referral_code=$2", []any{id, code}, &session)
	execSQLArgs(t, "UPDATE commerce_orders SET is_test=false WHERE order_id=$1", id)
	obj := map[string]any{"id": session, "payment_status": "paid", "payment_intent": "pi_" + id, "amount_total": quote.TotalCents, "currency": "usd", "client_reference_id": id, "livemode": true, "metadata": map[string]string{"kind": "commerce_us", "order_id": id}}
	for range 2 {
		if res := stripeWebhook(t, h, testWebhookSecret, "checkout.session.completed", obj); res.Code != http.StatusOK {
			t.Fatalf("webhook: %d %s", res.Code, res.Body)
		}
	}
	var counts, domestic, own int
	queryRowArgs(t, `SELECT (SELECT count(*) FROM commerce_referral_counts WHERE order_id=$1 AND referrer_id=$2 AND referee_id=$3),
 (SELECT count(*) FROM coaching_referral_counts WHERE referrer_id=$2 AND buyer_id=$3),
 (SELECT count(*) FROM coaching_referral_codes WHERE owner_id=$3)`, []any{id, coach, uid}, &counts, &domestic, &own)
	if counts != 1 || domestic != 0 || own != 0 {
		t.Fatalf("counts=%d domestic=%d own=%d", counts, domestic, own)
	}
}
