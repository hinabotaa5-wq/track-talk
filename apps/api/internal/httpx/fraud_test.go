package httpx

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/commerce"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/stripe"
)

func fraudEvent(t *testing.T, typ, object string) stripe.Event {
	t.Helper()
	var ev stripe.Event
	payload := `{"id":"evt_1","type":"` + typ + `","data":{"object":` + object + `}}`
	if err := json.Unmarshal([]byte(payload), &ev); err != nil {
		t.Fatal(err)
	}
	return ev
}

func TestParseChargeScreening(t *testing.T) {
	now := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	ev := fraudEvent(t, "charge.succeeded", `{
		"payment_intent":"pi_1","metadata":{"order_id":"order-1"},
		"outcome":{"risk_level":"elevated","risk_score":42,"network_status":"approved_by_network"},
		"payment_method_details":{"card":{"three_d_secure":{"authenticated":true}}}}`)
	result, ok := parseChargeScreening(ev, now)
	if !ok {
		t.Fatal("not parsed")
	}
	if result.OrderID != "order-1" || result.RiskLevel != commerce.RadarRiskElevated ||
		result.RiskScore != 42 || result.ThreeDSecure != commerce.ThreeDSecureAuthenticated ||
		!result.ThreeDSecure.LiabilityShifted() {
		t.Fatalf("result = %+v", result)
	}
	// Without metadata the payment intent keys the record; unknown risk
	// values normalize to unknown instead of failing validation.
	ev = fraudEvent(t, "charge.succeeded", `{"payment_intent":"pi_2",
		"outcome":{"risk_level":"surprise","network_status":"blocked_by_radar"}}`)
	result, ok = parseChargeScreening(ev, now)
	if !ok || result.OrderID != "pi_2" || result.RiskLevel != commerce.RadarRiskUnknown ||
		result.RiskScore != -1 || !result.BlockedByRadar() ||
		result.ThreeDSecure != commerce.ThreeDSecureNotRequested {
		t.Fatalf("fallback = %+v ok=%v", result, ok)
	}
	if _, ok := parseChargeScreening(fraudEvent(t, "charge.succeeded", `{}`), now); ok {
		t.Fatal("empty charge parsed")
	}
}

func TestParseFraudDispute(t *testing.T) {
	ev := fraudEvent(t, "charge.dispute.created", `{
		"id":"dp_1","amount":5000,"currency":"usd","status":"needs_response",
		"reason":"fraudulent","payment_intent":"pi_1","created":1765670400,
		"evidence_details":{"due_by":1766275200}}`)
	d, ok := parseFraudDispute(ev)
	if !ok || d.ID != "dp_1" || d.Amount != 5000 || d.Currency != "USD" ||
		d.Status != "needs_response" || d.DueBy.IsZero() || d.Created.IsZero() {
		t.Fatalf("dispute = %+v ok=%v", d, ok)
	}
	key, err := commerce.DisputeEventKey(d.ID, d.Status, d.Amount)
	if err != nil || key != "dispute-dp_1-needs_response-5000" {
		t.Fatalf("key = %s err=%v", key, err)
	}
}

func TestEvaluateRefundGuard(t *testing.T) {
	amounts := commerce.OrderAmounts{Currency: "USD", Price: 5000, Coupon: 1000, Tax: 250}
	// Normal refund within the charged total (4250) is admitted.
	admitted, err := evaluateRefundGuard(amounts, nil, "refund-1", 2000, false)
	if err != nil || !admitted {
		t.Fatalf("normal: admitted=%v err=%v", admitted, err)
	}
	existing := []db.FraudRefundExecution{{RefundEventID: "refund-1", CashMinor: 2000}}
	// Identical replay is a no-op.
	admitted, err = evaluateRefundGuard(amounts, existing, "refund-1", 2000, false)
	if err != nil || admitted {
		t.Fatalf("replay: admitted=%v err=%v", admitted, err)
	}
	// Cumulative cash past the charged total conflicts.
	if _, err := evaluateRefundGuard(amounts, existing, "refund-2", 3000, false); !errors.Is(err, commerce.ErrConflict) {
		t.Fatalf("over total err = %v", err)
	}
	// Same event with a different amount conflicts.
	if _, err := evaluateRefundGuard(amounts, existing, "refund-1", 1000, false); !errors.Is(err, commerce.ErrConflict) {
		t.Fatalf("amount change err = %v", err)
	}
	// An open dispute holds even an otherwise normal refund.
	if _, err := evaluateRefundGuard(amounts, nil, "refund-9", 100, true); !errors.Is(err, errFraudRefundHeld) {
		t.Fatalf("dispute hold err = %v", err)
	}
}

func TestFraudEvidenceText(t *testing.T) {
	at := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	records := []db.FraudEvidenceRecord{
		{OrderID: "order-1", Kind: "screening", ReferenceID: "pi_1",
			Digest: strings.Repeat("a", 64), OccurredAt: at, RecordedAt: at},
		{OrderID: "order-1", Kind: "consent", ReferenceID: "consent-1",
			Digest: strings.Repeat("b", 64), OccurredAt: at, RecordedAt: at},
	}
	text := fraudEvidenceText("order-1", records)
	if !strings.Contains(text, "order-1") || !strings.Contains(text, "consent consent-1") ||
		!strings.Contains(text, "screening pi_1") {
		t.Fatalf("text = %s", text)
	}
	if strings.Index(text, "consent") > strings.Index(text, "screening") {
		t.Fatalf("records not in stable order: %s", text)
	}
}
