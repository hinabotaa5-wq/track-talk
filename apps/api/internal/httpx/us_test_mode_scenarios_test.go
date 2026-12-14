package httpx_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/launchgate"
)

// A25 テストモード検証: launchgate の4シナリオ
// （purchase / refund / partial_refund / chargeback_drill）を
// fake Stripe（テストモード相当）で通し、各シナリオの成功を
// 証拠参照付きで記録した場合にのみ PaymentVerification が
// 完了になることを確かめる。本番実決済（B12）は行わない。
// 実Stripeテストモード鍵でのE2Eは e2e-stripe.yml の既存
// stripe-payment.spec.ts が担い、ここでは鍵なしで再現できる
// 範囲を検証する。
func TestUSTestModeFourScenarios(t *testing.T) {
	verification := launchgate.NewPaymentVerification()
	record := func(scenario launchgate.PaymentScenario, evidence string) {
		t.Helper()
		if err := verification.Record(launchgate.PaymentCheck{
			Scenario: scenario, Passed: true, EvidenceRef: evidence,
			CheckedBy: "a25-test", At: time.Now(),
		}); err != nil {
			t.Fatalf("record %s: %v", scenario, err)
		}
	}
	if verification.Complete() {
		t.Fatal("empty verification must not be complete")
	}

	// purchase: カード支払いが確定（captured）する。
	purchase := newCapturedFixture(t)
	if status := reviewPaymentStatus(t, purchase.request); status != "captured" {
		t.Fatalf("purchase status %s, want captured", status)
	}
	record(launchgate.ScenarioPurchase, "payment:"+purchase.payment)
	if verification.Complete() {
		t.Fatal("purchase alone must not complete verification")
	}

	// partial_refund: ダッシュボード部分返金の同期で
	// partially_refunded になり、累計がその額になる。
	partial := newCapturedFixtureInto(t, purchase)
	partial.dashboard(t, "refund.created", "re_a25_partial_"+uuid.NewString(), 500, "succeeded")
	if status := reviewPaymentStatus(t, partial.request); status != "partially_refunded" || partial.refundedYen(t) != 500 {
		t.Fatalf("partial refund state %s %d", status, partial.refundedYen(t))
	}
	record(launchgate.ScenarioPartialRefund, "payment:"+partial.payment)

	// refund: 管理画面からの全額返金を受け付ける。
	full := newCapturedFixtureInto(t, purchase)
	full.refund(t)
	if len(full.f.refundList()) == 0 {
		t.Fatal("full refund was not sent to Stripe (fake)")
	}
	record(launchgate.ScenarioRefund, "payment:"+full.payment)

	// chargeback_drill: charge.dispute.created を受けて
	// 運営通知（保全ホールド）が立つ。実チャージバックではない。
	drill := newCapturedFixtureInto(t, purchase)
	rec := stripeWebhook(t, drill.h, testWebhookSecret, "charge.dispute.created", map[string]any{
		"id": "dp_a25_" + uuid.NewString(), "amount": 1500, "reason": "fraudulent",
		"payment_intent":   drill.intent,
		"evidence_details": map[string]any{"due_by": time.Now().Add(7 * 24 * time.Hour).Unix(), "has_evidence": false},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("chargeback drill webhook %d %s", rec.Code, rec.Body.String())
	}
	if bodies := disputeBodies(t, drill.admin); len(bodies) == 0 {
		t.Fatal("chargeback drill did not alert the operator")
	}
	record(launchgate.ScenarioChargebackDrill, "payment:"+drill.payment)

	if !verification.Complete() {
		t.Fatal("all four scenarios passed but verification is not complete")
	}
}
