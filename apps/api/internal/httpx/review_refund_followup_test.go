package httpx_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

// 再監査（差分監査 3回目）の M2-A〜M2-C：添削の返金が失敗したときの運営への知らせ。

func opsMailsWithSubject(to, subject string) int {
	n := 0
	for _, m := range mailsSentTo(to) {
		if strings.Contains(m.Subject, subject) {
			n++
		}
	}
	return n
}

func reviewPaymentAmount(t *testing.T, requestID string) int {
	t.Helper()
	var amount int
	queryRowArgs(t, `SELECT amount_yen FROM review_payments WHERE request_id=$1`, []any{requestID}, &amount)
	return amount
}

func expireReviewForRelease(t *testing.T, id string) {
	t.Helper()
	execSQLArgs(t, `UPDATE review_requests SET due_at = now() - interval '1 minute' WHERE id = $1`, id)
	execSQLArgs(t, `UPDATE review_payments SET authorized_at = now() - interval '2 minutes' WHERE request_id = $1`, id)
}

// M2-A：pending で受け付けられて返金済みにした返金が、後から failed になったら運営へ1回だけ知らせる。
// 見覚えのない返金の警告は出さない（アプリの返金で、支払いは返金済みの記録がある）。
func TestReviewRefundFailedAfterPendingAlertsOps(t *testing.T) {
	fakeCoachingCloudinary(t)
	opsTo := "ops-review-refund-later-" + uuid.NewString() + "@example.com"
	h, f := setupStripeConfig(t, func(c *config.Config) { c.OpsAlertEmail = opsTo })
	f.mu.Lock()
	f.refundKeepStatus = true
	f.refundResultStatus = "pending"
	f.mu.Unlock()
	_, tu := demoRequester(t, h, adminToken(t, h))
	intent := "pi_paypay_refund_later_" + uuid.NewString()[:8]
	id := paidReview(t, h, tu, "paypay", intent)
	expireReviewForRelease(t, id)
	if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK {
		t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
	}
	if got := reviewPaymentStatus(t, id); got != "refunded" || len(f.refundList()) != 1 {
		t.Fatalf("after pending refund status=%s refunds=%d", got, len(f.refundList()))
	}
	refundID := f.refundID(0)
	f.mu.Lock()
	f.refundStatuses[refundID] = "failed"
	f.mu.Unlock()
	for range 2 {
		rec := stripeWebhook(t, h, testWebhookSecret, "refund.failed", map[string]any{
			"id": refundID, "currency": "jpy", "payment_intent": intent, "amount": reviewPaymentAmount(t, id), "status": "failed",
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("webhook %d %s", rec.Code, rec.Body.String())
		}
	}
	if got := opsMailsWithSubject(opsTo, "添削の返金が後から失敗しました"); got != 1 {
		t.Fatalf("later-failure alerts = %d, want 1: %+v", got, mailsSentTo(opsTo))
	}
	if got := opsMailsWithSubject(opsTo, "見覚えのない返金"); got != 0 {
		t.Fatalf("unknown refund alerts = %d, want 0", got)
	}
	if sent := mailsSentTo(opsTo); !strings.Contains(sent[0].Text, refundID) || !strings.Contains(sent[0].Text, intent) {
		t.Fatalf("alert should name the refund and payment: %s", sent[0].Text)
	}
}

// M2-B・M2-A：その場で failed になった返金は「見覚えのない返金」と知らせず、作り直しが通ったあとに
// 前の失敗の知らせが届いても「後から失敗」とは知らせない。
func TestReviewRefundSyncFailureIsNotUnknownAndRetriedSuccessSilencesLateFailure(t *testing.T) {
	fakeCoachingCloudinary(t)
	opsTo := "ops-review-refund-sync-" + uuid.NewString() + "@example.com"
	h, f := setupStripeConfig(t, func(c *config.Config) { c.OpsAlertEmail = opsTo })
	f.mu.Lock()
	f.refundKeepStatus = true
	f.refundResultStatus = "failed"
	f.mu.Unlock()
	_, tu := demoRequester(t, h, adminToken(t, h))
	intent := "pi_paypay_refund_sync_" + uuid.NewString()[:8]
	id := paidReview(t, h, tu, "paypay", intent)
	expireReviewForRelease(t, id)
	if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK {
		t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
	}
	failedID := f.refundID(0)
	amount := reviewPaymentAmount(t, id)
	var paymentID string
	queryRowArgs(t, `SELECT id::text FROM review_payments WHERE request_id=$1`, []any{id}, &paymentID)
	// アプリが作った返金には metadata の review_payment_id が付く（CreateReviewRefund）。
	if got := f.refundList()[0].Get("metadata[review_payment_id]"); got != paymentID {
		t.Fatalf("refund metadata review_payment_id = %q, want %q", got, paymentID)
	}
	failedEvent := map[string]any{"id": failedID, "currency": "jpy", "payment_intent": intent, "amount": amount, "status": "failed",
		"metadata": map[string]string{"review_payment_id": paymentID}}
	if rec := stripeWebhook(t, h, testWebhookSecret, "refund.failed", failedEvent); rec.Code != http.StatusOK {
		t.Fatalf("webhook %d %s", rec.Code, rec.Body.String())
	}
	if got := opsMailsWithSubject(opsTo, "見覚えのない返金"); got != 0 {
		t.Fatalf("unknown refund alerts for the app's failed refund = %d, want 0", got)
	}
	if got := opsMailsWithSubject(opsTo, "添削の返金が失敗しています"); got != 1 {
		t.Fatalf("review refund failure alerts = %d, want 1", got)
	}

	f.mu.Lock()
	f.refundResultStatus = "succeeded"
	f.mu.Unlock()
	if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK {
		t.Fatalf("retry tick %d %s", rec.Code, rec.Body.String())
	}
	if got := reviewPaymentStatus(t, id); got != "refunded" {
		t.Fatalf("status after retry = %s", got)
	}
	// 作り直しが通ったあとに、前の失敗の知らせが再送されても知らせない。
	if rec := stripeWebhook(t, h, testWebhookSecret, "refund.failed", failedEvent); rec.Code != http.StatusOK {
		t.Fatalf("late webhook %d %s", rec.Code, rec.Body.String())
	}
	if got := opsMailsWithSubject(opsTo, "添削の返金が後から失敗しました"); got != 0 {
		t.Fatalf("later-failure alerts after a successful retry = %d, want 0", got)
	}
	if got := opsMailsWithSubject(opsTo, "見覚えのない返金"); got != 0 {
		t.Fatalf("unknown refund alerts = %d, want 0", got)
	}
}

// M2-C：上限まで失敗して作り直しを止めたことは、1回目の失敗の知らせとは別に1回だけ知らせる。
func TestReviewRefundExhaustedAlertIsSentOnce(t *testing.T) {
	fakeCoachingCloudinary(t)
	opsTo := "ops-review-refund-exhausted-" + uuid.NewString() + "@example.com"
	h, f := setupStripeConfig(t, func(c *config.Config) { c.OpsAlertEmail = opsTo })
	f.mu.Lock()
	f.refundKeepStatus = true
	f.refundResultStatus = "failed"
	f.mu.Unlock()
	_, tu := demoRequester(t, h, adminToken(t, h))
	id := paidReview(t, h, tu, "paypay", "pi_paypay_refund_exhausted_"+uuid.NewString()[:8])
	expireReviewForRelease(t, id)
	for i := 0; i < 6; i++ {
		if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK {
			t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
		}
	}
	if got := len(f.refundList()); got != 3 {
		t.Fatalf("refund attempts = %d, want 3", got)
	}
	if got := opsMailsWithSubject(opsTo, "添削の返金が失敗しています"); got != 1 {
		t.Fatalf("first failure alerts = %d, want 1", got)
	}
	if got := opsMailsWithSubject(opsTo, "添削の返金の作り直しを止めました"); got != 1 {
		t.Fatalf("exhausted alerts = %d, want 1: %+v", got, mailsSentTo(opsTo))
	}
}
