package httpx_test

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

// #2446: Stripe 返金が pending のまま確定（単位 refunded・報酬減額）した USD 返金が、
// 後から失敗・取り消しになったら、減らした報酬を元の額へ戻す。pending→成功では二重に減らさない。
// 失敗の知らせは Webhook（refund.updated / refund.failed）と日次照合のどちらでも拾う。
func TestUSDUnitRefundPendingThenFailedRestoresReward(t *testing.T) {
	for _, path := range []string{"succeeded", "failed", "canceled", "reconcile"} {
		t.Run(path, func(t *testing.T) {
			fakeCoachingCloudinary(t)
			h, fake := setupStripeConfigWithProviders(t, func(cfg *config.Config) {
				cfg.USPurchaseEnabled = true
				cfg.CoachingEnabled = true
				cfg.SecurityCheckSecret = "check-secret"
			}, syntheticUSRates{}, syntheticTTM{})
			admin := adminToken(t, h)
			coach, _ := onDutyCoach(t, h, admin)
			seedUSDCheckoutPrices(t, coach)
			uid, tok := demoRequester(t, h, admin)
			registerTaxState(t, "KY")
			setTestResidence(t, uid, "US", "KY")
			setTestAdultAssessment(t, uid, "KY")
			seedUSConsents(t, uid)
			body := reviewBodyFor(t, h, tok)
			body["method"] = "card"
			body = addUSConsentBody(body)
			q := attachUSDQuote(t, h, tok, body, coach, "standard", "KY", false)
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
			var sessionID string
			queryRowArgs(t, `SELECT checkout_id FROM commerce_us_checkouts WHERE order_id=$1`, []any{orderID}, &sessionID)
			pi := "pi_usd_pending_" + uuid.NewString()
			object := map[string]any{
				"id": sessionID, "payment_status": "paid", "payment_intent": pi,
				"amount_total": q.TotalCents, "currency": "usd", "client_reference_id": orderID,
				"livemode":         false,
				"customer_details": map[string]any{"email": "usd-pending@example.com", "address": map[string]any{"country": "US", "state": "KY"}},
				"metadata":         map[string]string{"kind": "commerce_us", "order_id": orderID},
			}
			if rec := stripeWebhook(t, h, testWebhookSecret, "checkout.session.completed", object); rec.Code != http.StatusOK {
				t.Fatalf("completed: %d %s", rec.Code, rec.Body)
			}
			id := usdReward(t, coach, "USD", "accrued", 3500, 0, nil)
			execSQLArgs(t, `UPDATE coach_reward_records SET order_id=$2,unit_id=(SELECT unit_id FROM commerce_units WHERE order_id=$2) WHERE id=$1`, id, orderID)
			t.Cleanup(func() {
				execSQLArgs(t, "DELETE FROM usd_reward_adjustments WHERE reward_id=$1", id)
				execSQLArgs(t, "DELETE FROM usd_reward_events WHERE order_id=$1", orderID)
				execSQLArgs(t, "DELETE FROM coach_reward_records WHERE id=$1", id)
			})
			reward := func(cancel int64, status string) {
				t.Helper()
				if scalar(t, "SELECT count(*) FROM coach_reward_records WHERE id=$1 AND status=$2 AND cancellation_minor=$3", id, status, cancel) != 1 {
					var got string
					var gotCancel int64
					queryRowArgs(t, `SELECT status,cancellation_minor FROM coach_reward_records WHERE id=$1`, []any{id}, &got, &gotCancel)
					t.Fatalf("reward %s/%d want %s/%d", got, gotCancel, status, cancel)
				}
			}
			// Stripe は返金を pending で受け付ける。アプリはこの段階で確定し、報酬を減らす。
			fake.mu.Lock()
			fake.refundResultStatus = "pending"
			fake.mu.Unlock()
			execSQLArgs(t, `UPDATE commerce_units SET state='canceled_before_start' WHERE order_id=$1`, orderID)
			for i := 0; i < 2; i++ {
				if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK {
					t.Fatalf("tick %d: %d %s", i, rec.Code, rec.Body)
				}
			}
			reward(3500, "cancelled")
			var refundID string
			queryRowArgs(t, `SELECT stripe_object_id FROM order_record_events WHERE order_id=$1 AND kind='refund'`, []any{orderID}, &refundID)
			logs := captureLogs(t)
			send := func(event, status string) {
				t.Helper()
				obj := map[string]any{"id": refundID, "status": status, "currency": "usd", "payment_intent": pi, "amount": q.TotalCents}
				if rec := stripeWebhook(t, h, testWebhookSecret, event, obj); rec.Code != http.StatusOK {
					t.Fatalf("%s: %d", event, rec.Code)
				}
			}
			switch path {
			case "succeeded":
				send("refund.updated", "succeeded")
				send("refund.updated", "succeeded")
				reward(3500, "cancelled")
				if scalar(t, "SELECT count(*) FROM usd_reward_events WHERE order_id=$1", orderID) != 1 ||
					scalar(t, "SELECT count(*) FROM usd_reward_events WHERE order_id=$1 AND kind='unit' AND event_key=$2", orderID, "refund:"+refundID) != 1 {
					t.Fatal("pending→succeeded recorded a second reduction")
				}
				if scalar(t, "SELECT count(*) FROM usd_reward_adjustments WHERE reward_id=$1 AND applied_minor=3500", id) != 1 {
					t.Fatal("adjustment changed")
				}
				return
			case "failed":
				send("refund.updated", "failed")
				send("refund.failed", "failed")
			case "canceled":
				send("refund.updated", "canceled")
			case "reconcile":
				// Webhook を取りこぼしても、日次照合の返金一覧で失敗を拾う。
				fake.mu.Lock()
				fake.listedRefunds = []map[string]any{{"id": refundID, "amount": q.TotalCents, "currency": "usd", "status": "failed",
					"payment_intent": pi, "created": time.Now().Add(-time.Hour).Unix()}}
				fake.mu.Unlock()
				if code := doRawSecurityCheck(t, h, "check-secret"); code != http.StatusOK {
					t.Fatalf("security check %d", code)
				}
			}
			reward(0, "accrued")
			if scalar(t, "SELECT count(*) FROM usd_reward_adjustments WHERE reward_id=$1 AND applied_minor=0 AND NOT recovery_required", id) != 1 {
				t.Fatal("adjustment not restored")
			}
			if scalar(t, "SELECT count(*) FROM usd_reward_events WHERE order_id=$1 AND kind='review' AND event_key=$2", orderID, "refund:"+refundID) != 1 {
				t.Fatal("failed refund still counted")
			}
			if !strings.Contains(logs.String(), "refund_failed") {
				t.Fatal("missing manual check log")
			}
			// 同じ失敗の知らせが再び届いても（再送・Webhook と照合の重なり）結果は変わらない。
			send("refund.updated", "failed")
			reward(0, "accrued")
		})
	}
}
