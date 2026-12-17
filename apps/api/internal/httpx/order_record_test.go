package httpx_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/jackc/pgx/v5/pgxpool"
)

// deleteOrderRecordForTest は保持ガード（#1754、retain_until 到来前の
// 削除禁止）下でテスト注文を後始末する。迂回はトランザクション内の
// set_config のみで、本番コードは使わない。
func deleteOrderRecordForTest(t *testing.T, orderID string) {
	t.Helper()
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx,
		`SELECT set_config('tracktalk.retention_delete', 'on', true)`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx,
		`DELETE FROM order_records WHERE order_id=$1`, orderID); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

// syntheticTTM はテスト用の固定 TTM（1ドル=150円）。
type syntheticTTM struct{}

func (syntheticTTM) RateMicros(_ context.Context, _ string, _ time.Time) (int64, time.Time, error) {
	return 150_000_000, time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC), nil
}

// A10: USD 支払い成立で取引記録・単位配分・決済イベントが1回だけ残り、
// 金額が Checkout 内訳と一致する。再送で二重記録にならない。
func TestUSDOrderRecordCapturedOnce(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripeConfigWithProviders(t, func(cfg *config.Config) { cfg.USPurchaseEnabled = true }, syntheticUSRates{}, syntheticTTM{})
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	seedUSDCheckoutPrices(t, coach)
	uid, tok := demoRequester(t, h, admin)
	registerTaxState(t, "KY")
	setTestResidence(t, uid, "US", "KY")
	setTestAdultAssessment(t, uid, "KY")
	seedUSConsents(t, uid)
	couponID := "record-test-" + uuid.NewString()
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
	t.Cleanup(func() {
		deleteOrderRecordForTest(t, orderID)
		execSQLArgs(t, `DELETE FROM review_requests WHERE id=$1`, orderID)
		execSQLArgs(t, `DELETE FROM commerce_us_checkouts WHERE order_id=$1`, orderID)
		execSQLArgs(t, `DELETE FROM commerce_orders WHERE order_id=$1`, orderID)
	})
	var sessionID string
	queryRowArgs(t, `SELECT checkout_id FROM commerce_us_checkouts WHERE order_id=$1`, []any{orderID}, &sessionID)
	object := map[string]any{
		"id": sessionID, "payment_status": "paid", "payment_intent": "pi_usd_record",
		"amount_total": q.TotalCents, "currency": "usd", "client_reference_id": orderID,
		"livemode": false,
		"metadata": map[string]string{"kind": "commerce_us", "order_id": orderID},
	}
	for i := 0; i < 2; i++ {
		if rec := stripeWebhook(t, h, testWebhookSecret, "checkout.session.completed", object); rec.Code != http.StatusOK {
			t.Fatalf("completed %d: %d %s", i, rec.Code, rec.Body)
		}
	}
	var price, coupon, tax, charged, units, events int64
	var status, paymentID, declaredState string
	queryRowArgs(t, `SELECT price_minor, coupon_minor, tax_minor, charged_minor, status, payment_id, declared_state
		FROM order_records WHERE order_id=$1`, []any{orderID},
		&price, &coupon, &tax, &charged, &status, &paymentID, &declaredState)
	if price != q.PriceCents || coupon != q.CouponCents || tax != q.TaxCents || charged != q.TotalCents ||
		status != "paid" || paymentID != "pi_usd_record" || declaredState != "KY" {
		t.Fatalf("record P=%d C=%d T=%d A=%d status=%s payment=%s state=%s quote=%+v",
			price, coupon, tax, charged, status, paymentID, declaredState, q)
	}
	queryRowArgs(t, `SELECT count(*) FROM order_record_units WHERE order_id=$1`, []any{orderID}, &units)
	queryRowArgs(t, `SELECT count(*) FROM order_record_events WHERE order_id=$1 AND kind='payment'`, []any{orderID}, &events)
	if units != 1 || events != 1 {
		t.Fatalf("units=%d payment events=%d", units, events)
	}
	var allocation, jpy int64
	queryRowArgs(t, `SELECT allocation_minor FROM order_record_units WHERE order_id=$1`, []any{orderID}, &allocation)
	queryRowArgs(t, `SELECT jpy_amount FROM order_record_events WHERE order_id=$1 AND kind='payment'`, []any{orderID}, &jpy)
	if allocation != price-coupon {
		t.Fatalf("allocation=%d want %d", allocation, price-coupon)
	}
	// A セント × 150円/ドル（四捨五入は orderrecord.ConvertJPY の規則）。
	if want := (charged*150 + 50) / 100; jpy != want {
		t.Fatalf("jpy=%d want %d", jpy, want)
	}
}

// A10: TTM 未接続でも捕捉は残り、決済イベントだけが漏れとして残る
// （推測レートで埋めない。counts の孤児検出対象になる）。
func TestUSDOrderRecordWithoutTTM(t *testing.T) {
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
		deleteOrderRecordForTest(t, orderID)
		execSQLArgs(t, `DELETE FROM review_requests WHERE id=$1`, orderID)
		execSQLArgs(t, `DELETE FROM commerce_us_checkouts WHERE order_id=$1`, orderID)
		execSQLArgs(t, `DELETE FROM commerce_orders WHERE order_id=$1`, orderID)
	})
	var sessionID string
	queryRowArgs(t, `SELECT checkout_id FROM commerce_us_checkouts WHERE order_id=$1`, []any{orderID}, &sessionID)
	object := map[string]any{
		"id": sessionID, "payment_status": "paid", "payment_intent": "pi_usd_record_nottm",
		"amount_total": q.TotalCents, "currency": "usd", "client_reference_id": orderID,
		"livemode": false,
		"metadata": map[string]string{"kind": "commerce_us", "order_id": orderID},
	}
	if rec := stripeWebhook(t, h, testWebhookSecret, "checkout.session.completed", object); rec.Code != http.StatusOK {
		t.Fatalf("completed: %d %s", rec.Code, rec.Body)
	}
	var records, events int64
	queryRowArgs(t, `SELECT count(*) FROM order_records WHERE order_id=$1`, []any{orderID}, &records)
	queryRowArgs(t, `SELECT count(*) FROM order_record_events WHERE order_id=$1`, []any{orderID}, &events)
	if records != 1 || events != 0 {
		t.Fatalf("records=%d events=%d", records, events)
	}
}
