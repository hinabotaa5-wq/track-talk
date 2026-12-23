package httpx_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

var _ = strconv.Itoa

// #2160: 紹介コード割引（20%OFF・クーポンなし）の USD 注文で、支払い完了の Webhook が
// 取引記録を作って注文を確定し、再送で二重にならず、開始前キャンセルの返金も通る。
func TestUSDReferralCodeOrderRecordCaptured(t *testing.T) {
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
	refUID, _ := demoRequester(t, h, admin)
	alpha := "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"
	u := uuid.New()
	code := ""
	for i := 0; i < 6; i++ {
		code += string(alpha[int(u[i])%len(alpha)])
	}
	execSQLArgs(t, `INSERT INTO coaching_referral_codes(owner_id, code, issued_by) VALUES ($1,$2,'backfill')`, refUID, code)
	body := reviewBodyFor(t, h, tok)
	body["method"] = "card"
	body = addUSConsentBody(body)
	body["referral_code"] = code
	body["referral_discount"] = true
	qb := usTaxQuoteBody(coach, "standard", "KY", false)
	qb["referral_code"] = code
	qb["referral_discount"] = true
	code2, q, raw := postUSTaxQuote(t, h, tok, qb)
	if code2 != http.StatusOK || q.CouponCents != 1000 || q.CouponID != "" {
		t.Fatalf("referral quote %d %s", code2, raw)
	}
	body["requested_coach_id"] = coach
	body["use_coupon"] = false
	body["usd_checkout"] = map[string]any{
		"attempt_id": uuid.NewString(), "billing_address": qb["billing_address"],
		"price_cents": q.PriceCents, "coupon_cents": q.CouponCents, "tax_cents": q.TaxCents,
		"total_cents": q.TotalCents, "coupon_id": q.CouponID,
	}
	rec := doJSON(t, withSource(h, "share"), http.MethodPost, "/v1/coaching/requests", tok, body)
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || rec.Code != http.StatusCreated {
		t.Fatalf("checkout %d %s: %v", rec.Code, rec.Body, err)
	}
	orderID := created.ID
	t.Cleanup(func() {
		execSQLArgs(t, `DELETE FROM fraud_refund_executions WHERE order_id=$1`, orderID)
		deleteOrderRecordForTest(t, orderID)
		execSQLArgs(t, `DELETE FROM review_requests WHERE id=$1`, orderID)
		execSQLArgs(t, `DELETE FROM commerce_us_checkouts WHERE order_id=$1`, orderID)
		execSQLArgs(t, `DELETE FROM commerce_orders WHERE order_id=$1`, orderID)
	})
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
	for i := 0; i < 2; i++ {
		if rec := stripeWebhook(t, h, testWebhookSecret, "checkout.session.completed", object); rec.Code != http.StatusOK {
			t.Fatalf("completed %d: %d %s", i, rec.Code, rec.Body)
		}
	}
	assertPurchaseSource(t, "SELECT source FROM purchase_sources WHERE order_id=$1", orderID, "share")
	var couponMinor int64
	var couponNull bool
	var discountKind, orderState string
	queryRowArgs(t, `SELECT coupon_minor, coupon_id IS NULL, COALESCE(discount_kind,'') FROM order_records WHERE order_id=$1`,
		[]any{orderID}, &couponMinor, &couponNull, &discountKind)
	if couponMinor != q.CouponCents || !couponNull || discountKind != "referral_code" {
		t.Fatalf("order record coupon=%d null=%v kind=%q", couponMinor, couponNull, discountKind)
	}
	queryRowArgs(t, `SELECT state FROM commerce_orders WHERE order_id=$1`, []any{orderID}, &orderState)
	if orderState != "in_progress" {
		t.Fatalf("order state=%s want in_progress", orderState)
	}
	var payments, units int64
	queryRowArgs(t, `SELECT count(*) FROM order_record_events WHERE order_id=$1 AND kind='payment'`, []any{orderID}, &payments)
	queryRowArgs(t, `SELECT count(*) FROM order_record_units WHERE order_id=$1`, []any{orderID}, &units)
	if payments != 1 || units != 1 {
		t.Fatalf("payment events=%d units=%d want 1/1", payments, units)
	}
	// 開始前キャンセルで返金待ちにする。
	execSQLArgs(t, `UPDATE commerce_units SET state='canceled_before_start' WHERE order_id=$1`, orderID)
	for i := 0; i < 2; i++ {
		if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK {
			t.Fatalf("tick %d: %d %s", i, rec.Code, rec.Body)
		}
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
	var refundAmt, taxAmt int64
	queryRowArgs(t, `SELECT COALESCE(sum(amount_minor),0) FROM order_record_events WHERE order_id=$1 AND kind='refund'`, []any{orderID}, &refundAmt)
	queryRowArgs(t, `SELECT COALESCE(sum(amount_minor),0) FROM order_record_events WHERE order_id=$1 AND kind='tax_adjustment'`, []any{orderID}, &taxAmt)
	if refundAmt != q.TotalCents || taxAmt != q.TaxCents {
		t.Fatalf("events refund=%d tax=%d quote=%+v", refundAmt, taxAmt, q)
	}
	// #2152: クーポンが無いので戻すものはなく、coupon_return も記録しない。
	var couponReturns int64
	queryRowArgs(t, `SELECT count(*) FROM order_record_events WHERE order_id=$1 AND kind='coupon_return'`, []any{orderID}, &couponReturns)
	if couponReturns != 0 {
		t.Fatalf("coupon_return events=%d want 0", couponReturns)
	}
	// テスト注文は除外し、実売扱いなら全額返金後も元の購入を1件だけ数える。
	n, amount := purchaseTotals(t, "USD", "share")
	execSQLArgs(t, "UPDATE order_records SET is_test=false WHERE order_id=$1", orderID)
	if count, total := purchaseTotals(t, "USD", "share"); count != n+1 || total != amount+q.TotalCents {
		t.Fatalf("USD delta %d/%d", count-n, total-amount)
	}
}
