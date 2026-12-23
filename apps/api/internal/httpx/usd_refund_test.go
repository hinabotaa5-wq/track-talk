package httpx_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

// A12: 返金待ち USD 単位を tick が実行し、現金=A・クーポン戻し=C・
// 税取崩し=T が取引記録とクーポン残高へ反映され、二重実行しない。
func TestUSDUnitRefundExecutesOnce(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, fake := setupStripeConfigWithProviders(t, func(cfg *config.Config) { cfg.USPurchaseEnabled = true; cfg.CoachingEnabled = true }, syntheticUSRates{}, syntheticTTM{})
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	seedUSDCheckoutPrices(t, coach)
	uid, tok := demoRequester(t, h, admin)
	registerTaxState(t, "KY")
	setTestResidence(t, uid, "US", "KY")
	setTestAdultAssessment(t, uid, "KY")
	seedUSConsents(t, uid)
	couponID := "refund-test-" + uuid.NewString()
	execSQLArgs(t, `INSERT INTO commerce_coupons
		(coupon_id, owner_id, currency, face_minor, min_price_minor, discount_percent, expiry_months, balance_minor,
		 status, issued_at, available_at, expires_at)
		VALUES ($1, $2, 'USD', 0, 0, 25, 6, 0, 'available', now(), now(), now()+interval '6 months')`, couponID, uid)
	t.Cleanup(func() { execSQLArgs(t, `DELETE FROM commerce_coupons WHERE coupon_id=$1`, couponID) })
	body := reviewBodyFor(t, h, tok)
	body["method"] = "card"
	body = addUSConsentBody(body)
	q := attachUSDQuote(t, h, tok, body, coach, "standard", "KY", true)
	if q.CouponCents != 1250 || q.TaxCents != 225 || q.TotalCents != 3975 {
		t.Fatalf("percentage quote: %+v", q)
	}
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
		execSQLArgs(t, `DELETE FROM fraud_refund_executions WHERE order_id=$1`, orderID)
		deleteOrderRecordForTest(t, orderID)
		execSQLArgs(t, `DELETE FROM review_requests WHERE id=$1`, orderID)
		execSQLArgs(t, `DELETE FROM commerce_us_checkouts WHERE order_id=$1`, orderID)
		execSQLArgs(t, `DELETE FROM commerce_orders WHERE order_id=$1`, orderID)
	})
	// New sales are blocked while completion and refund must still succeed.
	seedNexusSale(t, "KY", "GA")
	execSQLArgs(t, `UPDATE sales_tax_registrations SET deregistered_on=registered_on WHERE state='KY'`)
	var sessionID string
	queryRowArgs(t, `SELECT checkout_id FROM commerce_us_checkouts WHERE order_id=$1`, []any{orderID}, &sessionID)
	// 返金完了メールの宛先は Checkout Session の支払い者メール（注文受付メールと同じ）。
	buyerEmail := "usd-refund-buyer-" + uuid.NewString()[:8] + "@example.com"
	fake.setCheckoutState(sessionID, map[string]any{
		"status": "complete", "payment_status": "paid",
		"customer_details": map[string]any{"email": buyerEmail},
		"metadata":         map[string]string{"kind": "commerce_us", "order_id": orderID},
	})
	object := map[string]any{
		"id": sessionID, "payment_status": "paid", "payment_intent": "pi_usd_refund",
		"amount_total": q.TotalCents, "currency": "usd", "client_reference_id": orderID,
		"livemode":         false,
		"customer_details": map[string]any{"email": buyerEmail, "address": map[string]any{"country": "US", "state": "KY"}},
		"metadata":         map[string]string{"kind": "commerce_us", "order_id": orderID},
	}
	if rec := stripeWebhook(t, h, testWebhookSecret, "checkout.session.completed", object); rec.Code != http.StatusOK {
		t.Fatalf("completed: %d %s", rec.Code, rec.Body)
	}
	// 退会後も残る報酬を先に計上し、tick で全額取り消されることを確認する。
	id := usdReward(t, coach, "USD", "accrued", 3500, 0, nil)
	execSQLArgs(t, `UPDATE coach_reward_records SET order_id=$2,unit_id=(SELECT unit_id FROM commerce_units WHERE order_id=$2) WHERE id=$1`, id, orderID)
	t.Cleanup(func() {
		execSQLArgs(t, "DELETE FROM usd_reward_adjustments WHERE reward_id=$1", id)
		execSQLArgs(t, "DELETE FROM usd_reward_events WHERE order_id=$1", orderID)
		execSQLArgs(t, "DELETE FROM coach_reward_records WHERE id=$1", id)
	})
	// 開始前キャンセルで返金待ちにする。
	execSQLArgs(t, `UPDATE commerce_units SET state='canceled_before_start' WHERE order_id=$1`, orderID)
	for i := 0; i < 2; i++ {
		if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK {
			t.Fatalf("tick %d: %d %s", i, rec.Code, rec.Body)
		}
	}
	if scalar(t, "SELECT count(*) FROM coach_reward_records WHERE id=$1 AND status='cancelled' AND cancellation_minor=3500", id) != 1 {
		t.Fatal("reward not cancelled")
	}
	refunds := fake.refundList()
	if len(refunds) != 1 {
		t.Fatalf("stripe refunds=%d want 1: %v", len(refunds), refunds)
	}
	if got := refunds[0].Get("amount"); got != strconv.FormatInt(q.TotalCents, 10) {
		t.Fatalf("refund amount=%s want %d (A=P-C+T)", got, q.TotalCents)
	}
	if refunds[0].Get("payment_intent") != "pi_usd_refund" {
		t.Fatalf("refund intent=%s", refunds[0].Get("payment_intent"))
	}
	var unitState, recordStatus string
	queryRowArgs(t, `SELECT state FROM commerce_units WHERE order_id=$1`, []any{orderID}, &unitState)
	queryRowArgs(t, `SELECT status FROM order_records WHERE order_id=$1`, []any{orderID}, &recordStatus)
	if unitState != "refunded" || recordStatus != "refunded" {
		t.Fatalf("unit=%s record=%s", unitState, recordStatus)
	}
	var refundAmt, couponAmt, taxAmt int64
	queryRowArgs(t, `SELECT COALESCE(sum(amount_minor),0) FROM order_record_events WHERE order_id=$1 AND kind='refund'`, []any{orderID}, &refundAmt)
	queryRowArgs(t, `SELECT COALESCE(sum(amount_minor),0) FROM order_record_events WHERE order_id=$1 AND kind='coupon_return'`, []any{orderID}, &couponAmt)
	queryRowArgs(t, `SELECT COALESCE(sum(amount_minor),0) FROM order_record_events WHERE order_id=$1 AND kind='tax_adjustment'`, []any{orderID}, &taxAmt)
	if refundAmt != q.TotalCents || couponAmt != q.CouponCents || taxAmt != q.TaxCents {
		t.Fatalf("events refund=%d coupon=%d tax=%d quote=%+v", refundAmt, couponAmt, taxAmt, q)
	}
	var balance int64
	var couponStatus string
	queryRowArgs(t, `SELECT balance_minor, status FROM commerce_coupons WHERE coupon_id=$1`, []any{couponID}, &balance, &couponStatus)
	if balance != 0 || couponStatus != "available" {
		t.Fatalf("coupon balance=%d status=%s want zero balance and available", balance, couponStatus)
	}
	var executions int64
	queryRowArgs(t, `SELECT count(*) FROM fraud_refund_executions WHERE order_id=$1`, []any{orderID}, &executions)
	if executions != 1 {
		t.Fatalf("executions=%d want 1", executions)
	}
	// 返金完了メールが支払い者へ1通だけ届く（tick 2回でも二重送信しない）。
	refundMails := 0
	testOutboxMu.Lock()
	for _, m := range testOutbox {
		if len(m.To) == 1 && m.To[0] == buyerEmail &&
			(m.Subject == "Your refund has been issued" || m.Subject == "返金手続きを行いました") {
			refundMails++
		}
	}
	testOutboxMu.Unlock()
	if refundMails != 1 {
		t.Fatalf("refund mails=%d want 1", refundMails)
	}
}
