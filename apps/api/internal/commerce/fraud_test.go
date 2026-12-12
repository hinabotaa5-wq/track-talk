package commerce

import (
	"testing"
	"time"
)

var fraudNow = time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)

// Test item 1: Radar and 3D Secure are enabled and the outcome is
// recorded. A configuration with either control off is rejected, the
// Checkout form parameters request 3D Secure, and the screening result
// is recorded once per payment intent with replay as a no-op.
func TestRadarAndThreeDSecureEnabledAndRecorded(t *testing.T) {
	for _, cfg := range []FraudScreeningConfig{
		{RadarEnabled: false, ThreeDSecureEnabled: true},
		{RadarEnabled: true, ThreeDSecureEnabled: false},
		{RadarEnabled: false, ThreeDSecureEnabled: false},
	} {
		if err := cfg.Validate(); err == nil {
			t.Fatalf("config %+v must be rejected", cfg)
		}
		if _, err := cfg.CheckoutFormParams(); err == nil {
			t.Fatalf("config %+v must not produce checkout params", cfg)
		}
	}

	cfg := FraudScreeningConfig{RadarEnabled: true, ThreeDSecureEnabled: true}
	params, err := cfg.CheckoutFormParams()
	if err != nil {
		t.Fatal(err)
	}
	key := "payment_intent_data[payment_method_options][card][request_three_d_secure]"
	if params[key] != "any" {
		t.Fatalf("3DS request param = %q, want any", params[key])
	}

	result := ScreeningResult{
		OrderID:         "order-1",
		PaymentIntentID: "pi_1",
		RiskLevel:       RadarRiskNormal,
		RiskScore:       12,
		NetworkStatus:   "approved_by_network",
		ThreeDSecure:    ThreeDSecureAuthenticated,
		RecordedAt:      fraudNow,
	}
	if !result.ThreeDSecure.LiabilityShifted() {
		t.Fatal("authenticated 3DS must shift liability")
	}
	if ThreeDSecureNotAuthenticated.LiabilityShifted() {
		t.Fatal("failed 3DS must not shift liability")
	}

	ledger := NewScreeningLedger()
	ledger, recorded, err := ledger.Record(result)
	if err != nil || !recorded {
		t.Fatalf("first record: recorded=%v err=%v", recorded, err)
	}
	// Webhook redelivery of the identical result is a no-op.
	ledger, recorded, err = ledger.Record(result)
	if err != nil || recorded {
		t.Fatalf("replay: recorded=%v err=%v", recorded, err)
	}
	got, ok := ledger.Result("pi_1")
	if !ok || got != result {
		t.Fatalf("recorded result = %+v ok=%v", got, ok)
	}
	// A different outcome for the same payment intent conflicts instead
	// of overwriting the preserved record.
	changed := result
	changed.RiskLevel = RadarRiskHighest
	if _, _, err := ledger.Record(changed); err == nil {
		t.Fatal("conflicting screening result must be rejected")
	}
	// Invalid outcome codes are contract errors.
	invalid := result
	invalid.PaymentIntentID = "pi_2"
	invalid.RiskLevel = "severe"
	if _, _, err := ledger.Record(invalid); err == nil {
		t.Fatal("unknown risk level must be rejected")
	}
	blocked := result
	blocked.PaymentIntentID = "pi_3"
	blocked.NetworkStatus = "blocked_by_radar"
	if !blocked.BlockedByRadar() {
		t.Fatal("blocked_by_radar must be reported")
	}
}

func evidenceRecord(orderID string, kind EvidenceKind, ref string, occurred time.Time) EvidenceRecord {
	return EvidenceRecord{
		OrderID:     orderID,
		Kind:        kind,
		ReferenceID: ref,
		Digest:      EvidenceDigest([]byte(string(kind) + ":" + ref)),
		OccurredAt:  occurred,
		RecordedAt:  occurred.Add(time.Minute),
	}
}

// Test item 2: chargeback evidence (consent, delivery, communication) is
// preserved per order, append-only, with a completeness check and a
// retention horizon that blocks early purge.
func TestChargebackEvidencePreservedPerOrder(t *testing.T) {
	bundle, err := NewEvidenceBundle("order-1")
	if err != nil {
		t.Fatal(err)
	}
	consent := evidenceRecord("order-1", EvidenceConsent, "consent-log-1", fraudNow)
	delivery := evidenceRecord("order-1", EvidenceDelivery, "unit-1", fraudNow.Add(24*time.Hour))
	comm := evidenceRecord("order-1", EvidenceCommunication, "message-1", fraudNow.Add(25*time.Hour))
	screening := evidenceRecord("order-1", EvidenceScreening, "pi_1", fraudNow)

	for _, rec := range []EvidenceRecord{delivery, comm, consent, screening} {
		var added bool
		bundle, added, err = bundle.Add(rec)
		if err != nil || !added {
			t.Fatalf("add %s: added=%v err=%v", rec.Kind, added, err)
		}
	}
	// Retry of the same record is a no-op; altered evidence conflicts.
	bundle, added, err := bundle.Add(consent)
	if err != nil || added {
		t.Fatalf("replay: added=%v err=%v", added, err)
	}
	altered := consent
	altered.Digest = EvidenceDigest([]byte("tampered"))
	if _, _, err := bundle.Add(altered); err == nil {
		t.Fatal("altered evidence must conflict, not overwrite")
	}
	// Evidence of another order never enters this bundle.
	other := evidenceRecord("order-2", EvidenceConsent, "consent-log-2", fraudNow)
	if _, _, err := bundle.Add(other); err == nil {
		t.Fatal("cross-order evidence must be rejected")
	}

	records := bundle.Records()
	if len(records) != 4 {
		t.Fatalf("records = %d, want 4", len(records))
	}
	if records[0].Kind != EvidenceConsent && records[0].Kind != EvidenceScreening {
		t.Fatalf("records not in occurred order: %+v", records)
	}
	if missing := bundle.MissingForDispute(true); len(missing) != 0 {
		t.Fatalf("complete bundle reports missing %v", missing)
	}

	partial, err := NewEvidenceBundle("order-3")
	if err != nil {
		t.Fatal(err)
	}
	partial, _, err = partial.Add(evidenceRecord("order-3", EvidenceConsent, "consent-log-3", fraudNow))
	if err != nil {
		t.Fatal(err)
	}
	missing := partial.MissingForDispute(true)
	if len(missing) != 3 {
		t.Fatalf("partial bundle missing = %v, want screening/delivery/communication", missing)
	}
	if missing := partial.MissingForDispute(false); len(missing) != 1 || missing[0] != EvidenceScreening {
		t.Fatalf("unprovided bundle missing = %v, want screening only", missing)
	}

	// Retention: 7 years from occurrence, no purge before the horizon.
	if consent.CanPurge(fraudNow.AddDate(6, 11, 0)) {
		t.Fatal("evidence purgable before the retention horizon")
	}
	if !consent.CanPurge(fraudNow.AddDate(7, 0, 0)) {
		t.Fatal("evidence must be purgable at the retention horizon")
	}
}

// Test item 3: double refunds and double charges are prevented by
// idempotency keys. Keys are deterministic, the claim ledger admits an
// operation once, key reuse for a different operation conflicts, and
// cumulative executed refunds never exceed the charged total A.
func TestIdempotencyPreventsDoubleChargeAndRefund(t *testing.T) {
	// Same draft always derives the same checkout key (one order, one
	// charge), a different draft derives a different key.
	k1, err := CheckoutIdempotencyKey("draft-1")
	if err != nil {
		t.Fatal(err)
	}
	k2, err := CheckoutIdempotencyKey("draft-1")
	if err != nil {
		t.Fatal(err)
	}
	k3, err := CheckoutIdempotencyKey("draft-2")
	if err != nil {
		t.Fatal(err)
	}
	if k1 != k2 || k1 == k3 {
		t.Fatalf("checkout keys not deterministic per draft: %q %q %q", k1, k2, k3)
	}
	if _, err := CheckoutIdempotencyKey(""); err == nil {
		t.Fatal("empty draft id must be rejected")
	}

	chargeFP := OperationFingerprint("charge", "draft-1", 4850, "usd")
	ledger := NewClaimLedger()
	ledger, first, err := ledger.Claim(k1, chargeFP)
	if err != nil || !first {
		t.Fatalf("first claim: first=%v err=%v", first, err)
	}
	// Identical replay: already claimed, caller must not charge again.
	ledger, first, err = ledger.Claim(k1, chargeFP)
	if err != nil || first {
		t.Fatalf("replay claim: first=%v err=%v", first, err)
	}
	// Same key, different amount: conflict, never a second charge.
	otherFP := OperationFingerprint("charge", "draft-1", 5000, "usd")
	if _, _, err := ledger.Claim(k1, otherFP); err == nil {
		t.Fatal("key reuse with a different fingerprint must conflict")
	}

	// Refund execution: Appendix A example 1 amounts (P=$50, C=$6.50,
	// T=$5, A=$48.50). Two partial refunds may reach A exactly; one cent
	// more, or replaying an event with a different amount, conflicts.
	guard, err := NewRefundExecutionGuard(OrderAmounts{Currency: "USD", Price: 5000, Coupon: 650, Tax: 500})
	if err != nil {
		t.Fatal(err)
	}
	rk, err := RefundIdempotencyKey("order-1", "e1")
	if err != nil || rk != "refund-order-1-e1" {
		t.Fatalf("refund key = %q err=%v", rk, err)
	}
	guard, admitted, err := guard.Execute("e1", 1940)
	if err != nil || !admitted {
		t.Fatalf("execute e1: admitted=%v err=%v", admitted, err)
	}
	guard, admitted, err = guard.Execute("e1", 1940)
	if err != nil || admitted {
		t.Fatalf("replay e1: admitted=%v err=%v", admitted, err)
	}
	if _, _, err := guard.Execute("e1", 1941); err == nil {
		t.Fatal("same refund event with a different amount must conflict")
	}
	guard, admitted, err = guard.Execute("e2", 2910)
	if err != nil || !admitted {
		t.Fatalf("execute e2 up to A: admitted=%v err=%v", admitted, err)
	}
	if guard.ExecutedTotal() != 4850 {
		t.Fatalf("executed total = %d, want A=4850", guard.ExecutedTotal())
	}
	if _, _, err := guard.Execute("e3", 1); err == nil {
		t.Fatal("refund beyond the charged total must conflict")
	}

	// Dispute observations key by state: a repeat observation replays,
	// an amount change is a new event.
	d1, err := DisputeEventKey("dp_1", "needs_response", 4850)
	if err != nil {
		t.Fatal(err)
	}
	d2, err := DisputeEventKey("dp_1", "needs_response", 4850)
	if err != nil {
		t.Fatal(err)
	}
	d3, err := DisputeEventKey("dp_1", "needs_response", 3000)
	if err != nil {
		t.Fatal(err)
	}
	if d1 != d2 || d1 == d3 {
		t.Fatalf("dispute keys wrong: %q %q %q", d1, d2, d3)
	}
}

// Test item 4: a high-value order gets no fulfillment hold, whatever the
// amount and whatever Radar scored on a payment it let through.
func TestNoFulfillmentHoldForHighValueOrders(t *testing.T) {
	elevated := ScreeningResult{
		OrderID:         "order-9",
		PaymentIntentID: "pi_9",
		RiskLevel:       RadarRiskHighest,
		RiskScore:       99,
		NetworkStatus:   "approved_by_network",
		ThreeDSecure:    ThreeDSecureAuthenticated,
		RecordedAt:      fraudNow,
	}
	for _, amount := range []int64{500, 5000, 100000, 100000000} {
		if FulfillmentHold(amount, "USD", elevated) {
			t.Fatalf("amount %d must not be held", amount)
		}
		if FulfillmentHold(amount, "JPY", ScreeningResult{}) {
			t.Fatalf("amount %d JPY must not be held", amount)
		}
	}
}
