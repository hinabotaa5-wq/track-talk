package httpx_test

// 本体 #1988：米国の州ゲートを Stripe 収集住所と決済時の再判定で裏付け、申告変更直後の購入を待たせる。

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

type usdBlockFixture struct {
	h        http.Handler
	fake     *fakeStripe
	uid      uuid.UUID
	tok      string
	orderID  string
	session  string
	coupon   string
	total    int64
	couponMn int64
	coach    uuid.UUID
	coachTok string
	admin    string
}

// newUSDBlockFixture は KY 在住（申告2日前）の利用者の、未払いの USD 注文（クーポン付き）を作る。
func newUSDBlockFixture(t *testing.T) usdBlockFixture {
	t.Helper()
	return usdStandardFixture(t, "", 5000)
}

func usdStandardFixture(t *testing.T, country string, cents int64) usdBlockFixture {
	t.Helper()
	return usdStandardFixtureCoupon(t, country, cents, true)
}

func usdStandardFixtureCoupon(t *testing.T, country string, cents int64, useCoupon bool) usdBlockFixture {
	t.Helper()
	fakeCoachingCloudinary(t)
	h, fake := setupStripeConfigWithProviders(t, func(cfg *config.Config) { cfg.USPurchaseEnabled = true; cfg.CoachingEnabled = true }, syntheticUSRates{}, syntheticTTM{})
	admin := adminToken(t, h)
	coach, coachTok := onDutyCoach(t, h, admin)
	seedUSDCheckoutPrices(t, coach)
	if country != "" {
		setCoachCountry(t, coach, country)
	}
	execSQLArgs(t, `UPDATE coach_base_prices SET amount_minor=$2 WHERE coach_id=$1 AND plan='standard'`, coach, cents)
	uid, tok := demoRequester(t, h, admin)
	registerTaxState(t, "KY")
	setTestResidence(t, uid, "US", "KY")
	setTestAdultAssessment(t, uid, "KY")
	seedUSConsents(t, uid)
	couponID := "block-test-" + uuid.NewString()
	execSQLArgs(t, `INSERT INTO commerce_coupons
		(coupon_id, owner_id, currency, face_minor, min_price_minor, expiry_months, balance_minor,
		 status, issued_at, available_at, expires_at)
		VALUES ($1, $2, 'USD', 650, 2000, 6, 650, 'available', now(), now(), now()+interval '6 months')`, couponID, uid)
	t.Cleanup(func() { execSQLArgs(t, `DELETE FROM commerce_coupons WHERE coupon_id=$1`, couponID) })
	body := reviewBodyFor(t, h, tok)
	body["method"] = "card"
	body = addUSConsentBody(body)
	if country != "" {
		body = withForeignConsent(body)
	}
	q := attachUSDQuote(t, h, tok, body, coach, "standard", "KY", useCoupon)
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tok, body)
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
	var session string
	queryRowArgs(t, `SELECT checkout_id FROM commerce_us_checkouts WHERE order_id=$1`, []any{orderID}, &session)
	return usdBlockFixture{h, fake, uid, tok, orderID, session, couponID, q.TotalCents, q.CouponCents, coach, coachTok, admin}
}

func (x usdBlockFixture) complete(t *testing.T, address map[string]any) {
	t.Helper()
	details := map[string]any{"email": "buyer@example.com"}
	if address != nil {
		details["address"] = address
	}
	x.fake.setCheckoutState(x.session, map[string]any{
		"status": "complete", "payment_status": "paid", "customer_details": map[string]any{"email": "buyer@example.com"},
		"metadata": map[string]string{"kind": "commerce_us", "order_id": x.orderID},
	})
	object := map[string]any{
		"id": x.session, "payment_status": "paid", "payment_intent": "pi_block_" + x.orderID[:8],
		"amount_total": x.total, "currency": "usd", "client_reference_id": x.orderID, "livemode": false,
		"customer_details": details,
		"metadata":         map[string]string{"kind": "commerce_us", "order_id": x.orderID},
	}
	if rec := stripeWebhook(t, x.h, testWebhookSecret, "checkout.session.completed", object); rec.Code != http.StatusOK {
		t.Fatalf("completed: %d %s", rec.Code, rec.Body)
	}
}

// expectRefunded は、依頼が作られず全額返金・クーポン戻し・通知1件になったことを確かめる。
func (x usdBlockFixture) expectRefunded(t *testing.T, reason, body string) {
	t.Helper()
	if n := scalar(t, `SELECT count(*) FROM review_requests WHERE id=$1`, x.orderID); n != 0 {
		t.Fatalf("request created: %d", n)
	}
	var unit string
	queryRowArgs(t, `SELECT state FROM commerce_units WHERE order_id=$1`, []any{x.orderID}, &unit)
	if unit != "refund_approved_awaiting_execution" {
		t.Fatalf("unit state %s", unit)
	}
	if n := scalar(t, `SELECT count(*) FROM commerce_unit_transitions WHERE idempotency_key LIKE 'fulfillment_blocked:%' AND reason_code=$1 AND order_id=$2`, reason, x.orderID); n == 0 {
		t.Fatalf("no blocked record for %s", reason)
	}
	for i := 0; i < 2; i++ {
		if rec := tick(t, x.h, "tick-secret"); rec.Code != http.StatusOK {
			t.Fatalf("tick %d: %d %s", i, rec.Code, rec.Body)
		}
	}
	refunds := x.fake.refundList()
	if len(refunds) != 1 || refunds[0].Get("amount") != strconv.FormatInt(x.total, 10) {
		t.Fatalf("refunds %v want one full %d", refunds, x.total)
	}
	queryRowArgs(t, `SELECT state FROM commerce_units WHERE order_id=$1`, []any{x.orderID}, &unit)
	if unit != "refunded" {
		t.Fatalf("unit after tick %s", unit)
	}
	var balance int64
	queryRowArgs(t, `SELECT balance_minor FROM commerce_coupons WHERE coupon_id=$1`, []any{x.coupon}, &balance)
	if balance != 650 {
		t.Fatalf("coupon not restored: %d", balance)
	}
	if n := scalar(t, `SELECT count(*) FROM notifications WHERE recipient_id=$1 AND body=$2`, x.uid, body); n != 1 {
		t.Fatalf("notice count %d", n)
	}
	// 住所の値は通知に出さない。
	if n := scalar(t, `SELECT count(*) FROM notifications WHERE recipient_id=$1 AND (body LIKE '%WA%' OR body LIKE '%KY%' OR title LIKE '%KY%')`, x.uid); n != 0 {
		t.Fatal("address leaked into notice")
	}
}

const (
	billingBody     = "お支払い情報の住所がお申し込み時の州と一致しなかったため、全額を返金します"
	eligibilityBody = "お申し込みの条件が変わったため、全額を返金します"
)

func TestUSDFulfillmentBlockedByBillingAddress(t *testing.T) {
	cases := []struct {
		name    string
		address map[string]any
		reason  string
	}{
		{"other state", map[string]any{"country": "US", "state": "OH"}, "billing_address_mismatch"},
		{"blocked state", map[string]any{"country": "US", "state": "WA"}, "billing_address_mismatch"},
		{"not US", map[string]any{"country": "CA", "state": "KY"}, "billing_address_mismatch"},
		{"missing", nil, "billing_address_missing"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			x := newUSDBlockFixture(t)
			x.complete(t, tc.address)
			// 再送しても二重にならない。
			x.complete(t, tc.address)
			x.expectRefunded(t, tc.reason, billingBody)
		})
	}
}

func TestUSDFulfillmentBlockedWhenEligibilityChanged(t *testing.T) {
	x := newUSDBlockFixture(t)
	// チェックアウト作成後に申告を停止州へ変更（Stripe の住所は申告どおり KY）。
	setTestResidence(t, x.uid, "US", "WA")
	x.complete(t, map[string]any{"country": "US", "state": "KY"})
	x.expectRefunded(t, "eligibility_changed", eligibilityBody)
}

func TestUSDFulfillmentMatchingAddressProceeds(t *testing.T) {
	x := newUSDBlockFixture(t)
	x.complete(t, map[string]any{"country": "US", "state": "ky"})
	if n := scalar(t, `SELECT count(*) FROM review_requests WHERE id=$1`, x.orderID); n != 1 {
		t.Fatalf("request not created: %d", n)
	}
	if n := scalar(t, `SELECT count(*) FROM commerce_unit_transitions WHERE idempotency_key LIKE 'fulfillment_blocked:%' AND order_id=$1`, x.orderID); n != 0 {
		t.Fatal("blocked a matching order")
	}
}

func TestUSDCheckoutWaitsAfterResidenceChange(t *testing.T) {
	fakeCoachingCloudinary(t)
	now := time.Now()
	clock := func() time.Time { return now }
	h, _ := setupStripeConfigWithProviders(t, func(cfg *config.Config) {
		cfg.USPurchaseEnabled = true
		cfg.CoachingEnabled = true
		cfg.Clock = func() time.Time { return clock() }
	}, syntheticUSRates{}, syntheticTTM{})
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	seedUSDCheckoutPrices(t, coach)
	uid, tok := demoRequester(t, h, admin)
	registerTaxState(t, "KY")
	setTestResidence(t, uid, "US", "KY")
	execSQLArgs(t, `UPDATE profile_residences SET declared_at=now()-interval '1 hour' WHERE user_id=$1`, uid)
	setTestAdultAssessment(t, uid, "KY")
	seedUSConsents(t, uid)
	body := reviewBodyFor(t, h, tok)
	body["method"] = "card"
	body = addUSConsentBody(body)
	attachUSDQuote(t, h, tok, body, coach, "standard", "KY", false)
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tok, body)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "residence_recently_changed") {
		t.Fatalf("within 24h: %d %s", rec.Code, rec.Body)
	}
	// 24時間を過ぎれば通る。
	clock = func() time.Time { return now.Add(24 * time.Hour) }
	rec = doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tok, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("after 24h: %d %s", rec.Code, rec.Body)
	}
	var orderID string
	_ = json.Unmarshal(rec.Body.Bytes(), &struct {
		ID *string `json:"id"`
	}{&orderID})
	t.Cleanup(func() {
		execSQLArgs(t, `DELETE FROM commerce_us_checkouts WHERE order_id=$1`, orderID)
		execSQLArgs(t, `DELETE FROM commerce_orders WHERE order_id=$1`, orderID)
	})
}
