package commerce

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strconv"
	"strings"
	"time"
)

// CM-12 fraud prevention and chargeback evidence (issue #1693, canonical
// §4.3, §10 and §11.3). Pure domain logic on top of the CM-00 contracts,
// the CM-03 state machine and the CM-06 refund engine: adapters persist
// the records, create the Stripe Checkout Session with the form parameters
// decided here, and feed Radar / 3D Secure outcomes and dispute webhooks
// back in. No storage, HTTP or PSP side effects here.
//
// Settled decisions encoded here:
//   - Fraud prevention is Stripe Radar plus 3D Secure. Both must be on;
//     a checkout configuration with either disabled is a contract error.
//   - A high-value order is never put on a fulfillment hold. Amount alone
//     does not delay declaration, submission, answer start or delivery.
//   - Chargeback evidence (consent, delivery, communication records) is
//     preserved per order, append-only, for the same retention as the
//     CM-09 order records.
//   - Double charges and double refunds are prevented with deterministic
//     idempotency keys plus a claim ledger: replaying the same operation
//     is a no-op, reusing a key for a different operation is a conflict.

// FraudScreeningConfig is the checkout-time fraud configuration. Radar is
// an account-level Stripe setting (dashboard), so the adapter verifies it
// is enabled before selling and records the outcome per payment; 3D Secure
// is requested per Checkout Session through the form parameters below.
type FraudScreeningConfig struct {
	RadarEnabled        bool
	ThreeDSecureEnabled bool
}

// Validate rejects any configuration that does not have both Radar and
// 3D Secure enabled. There is no supported "off" mode for US sales.
func (c FraudScreeningConfig) Validate() error {
	if !c.RadarEnabled || !c.ThreeDSecureEnabled {
		return ErrContract
	}
	return nil
}

// CheckoutFormParams returns the Stripe Checkout Session form parameters
// that request 3D Secure whenever the card supports it ("any"), so the
// liability shift applies without blocking cards that cannot authenticate.
// Radar needs no per-session parameter; it evaluates every payment on an
// enabled account and reports through the charge outcome recorded below.
func (c FraudScreeningConfig) CheckoutFormParams() (map[string]string, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return map[string]string{
		"payment_intent_data[payment_method_options][card][request_three_d_secure]": "any",
	}, nil
}

// RadarRiskLevel mirrors Stripe's charge outcome risk_level values.
type RadarRiskLevel string

const (
	RadarRiskNormal   RadarRiskLevel = "normal"
	RadarRiskElevated RadarRiskLevel = "elevated"
	RadarRiskHighest  RadarRiskLevel = "highest"
	RadarRiskUnknown  RadarRiskLevel = "unknown"
)

func (l RadarRiskLevel) valid() bool {
	switch l {
	case RadarRiskNormal, RadarRiskElevated, RadarRiskHighest, RadarRiskUnknown:
		return true
	}
	return false
}

// ThreeDSecureStatus mirrors the authentication result Stripe reports in
// payment_method_details.card.three_d_secure. NotRequested covers payment
// methods without 3D Secure (for example wallets that authenticate
// themselves); it is a recorded fact, not a policy exception.
type ThreeDSecureStatus string

const (
	ThreeDSecureAuthenticated       ThreeDSecureStatus = "authenticated"
	ThreeDSecureAttemptAcknowledged ThreeDSecureStatus = "attempt_acknowledged"
	ThreeDSecureNotAuthenticated    ThreeDSecureStatus = "not_authenticated"
	ThreeDSecureNotRequested        ThreeDSecureStatus = "not_requested"
)

func (s ThreeDSecureStatus) valid() bool {
	switch s {
	case ThreeDSecureAuthenticated, ThreeDSecureAttemptAcknowledged,
		ThreeDSecureNotAuthenticated, ThreeDSecureNotRequested:
		return true
	}
	return false
}

// LiabilityShifted reports whether the 3D Secure result shifts fraud
// chargeback liability to the issuer. An acknowledged attempt shifts
// liability the same way a completed authentication does.
func (s ThreeDSecureStatus) LiabilityShifted() bool {
	return s == ThreeDSecureAuthenticated || s == ThreeDSecureAttemptAcknowledged
}

// ScreeningResult is the recorded Radar / 3D Secure outcome of one
// payment. It carries identifiers and outcome codes only, never card data
// or other personal data.
type ScreeningResult struct {
	OrderID         string
	PaymentIntentID string
	RiskLevel       RadarRiskLevel
	// RiskScore is Stripe's 0-100 Radar score when reported; -1 means the
	// outcome carried no score.
	RiskScore       int
	NetworkStatus   string // e.g. approved_by_network, blocked_by_radar
	ThreeDSecure    ThreeDSecureStatus
	RecordedAt      time.Time
}

func (r ScreeningResult) Validate() error {
	if r.OrderID == "" || r.PaymentIntentID == "" || r.RecordedAt.IsZero() {
		return ErrContract
	}
	if !r.RiskLevel.valid() || !r.ThreeDSecure.valid() {
		return ErrContract
	}
	if r.RiskScore < -1 || r.RiskScore > 100 {
		return ErrContract
	}
	return nil
}

// BlockedByRadar reports whether Radar stopped the payment before it
// could succeed. A blocked payment never becomes a paid order, so this
// is a recording fact for support and evidence, not a fulfillment gate.
func (r ScreeningResult) BlockedByRadar() bool {
	return r.NetworkStatus == "blocked_by_radar"
}

// ScreeningLedger records one screening result per payment intent,
// append-only. Re-delivering the same webhook result is a no-op; a
// different result for the same payment intent is a conflict and must be
// investigated rather than overwritten.
type ScreeningLedger struct {
	byPaymentIntent map[string]ScreeningResult
}

func NewScreeningLedger() ScreeningLedger {
	return ScreeningLedger{byPaymentIntent: map[string]ScreeningResult{}}
}

// Record stores result and reports whether it was newly recorded.
// Replaying the identical result returns recorded=false and no error.
func (l ScreeningLedger) Record(result ScreeningResult) (ScreeningLedger, bool, error) {
	if err := result.Validate(); err != nil {
		return l, false, err
	}
	if existing, ok := l.byPaymentIntent[result.PaymentIntentID]; ok {
		if existing == result {
			return l, false, nil
		}
		return l, false, ErrConflict
	}
	next := ScreeningLedger{byPaymentIntent: make(map[string]ScreeningResult, len(l.byPaymentIntent)+1)}
	for k, v := range l.byPaymentIntent {
		next.byPaymentIntent[k] = v
	}
	next.byPaymentIntent[result.PaymentIntentID] = result
	return next, true, nil
}

// Result returns the recorded screening result for a payment intent.
func (l ScreeningLedger) Result(paymentIntentID string) (ScreeningResult, bool) {
	r, ok := l.byPaymentIntent[paymentIntentID]
	return r, ok
}

// FulfillmentHold decides whether fulfillment of a paid order is held for
// fraud review. The settled decision is that it never is: not for a high
// amount, and not for an elevated Radar score on a payment Radar let
// through. Radar blocking and 3D Secure are the fraud controls; holding
// delivery would break the 48-hour answer clock the buyer paid for.
// The parameters exist so callers route the decision through here and a
// future policy change has exactly one place to land.
func FulfillmentHold(amountMinor int64, currency string, result ScreeningResult) bool {
	_ = amountMinor
	_ = currency
	_ = result
	return false
}

// EvidenceKind classifies one preserved chargeback-evidence record.
// Consent comes from the CM-04 consent log, delivery from the CM-03 unit
// state transitions, communication from the order's message history, and
// the screening result from this file. Refund and dispute records come
// from the CM-06 ledger and Stripe dispute webhooks.
type EvidenceKind string

const (
	EvidenceConsent       EvidenceKind = "consent"
	EvidenceDelivery      EvidenceKind = "delivery"
	EvidenceCommunication EvidenceKind = "communication"
	EvidenceScreening     EvidenceKind = "screening"
	EvidenceRefund        EvidenceKind = "refund"
	EvidenceDispute       EvidenceKind = "dispute"
)

func (k EvidenceKind) valid() bool {
	switch k {
	case EvidenceConsent, EvidenceDelivery, EvidenceCommunication,
		EvidenceScreening, EvidenceRefund, EvidenceDispute:
		return true
	}
	return false
}

// EvidenceRetentionYears matches the CM-09 order-record retention: the
// longer of the 6-year domestic record period and the 7-year US tax
// record period. Evidence is never purged before this horizon.
const EvidenceRetentionYears = 7

// EvidenceRecord is one preserved piece of chargeback evidence for an
// order. ReferenceID points at the system-of-record row (consent log id,
// unit id, message id, payment intent id, refund id, dispute id) and
// Digest is a SHA-256 hex digest of the referenced content, so later
// alteration of the source record is detectable. The content itself, and
// any personal data in it, stays in its own system.
type EvidenceRecord struct {
	OrderID     string
	Kind        EvidenceKind
	ReferenceID string
	Digest      string
	OccurredAt  time.Time
	RecordedAt  time.Time
}

func (r EvidenceRecord) Validate() error {
	if r.OrderID == "" || r.ReferenceID == "" || !r.Kind.valid() {
		return ErrContract
	}
	if r.OccurredAt.IsZero() || r.RecordedAt.IsZero() || r.RecordedAt.Before(r.OccurredAt) {
		return ErrContract
	}
	if len(r.Digest) != sha256.Size*2 {
		return ErrContract
	}
	if _, err := hex.DecodeString(r.Digest); err != nil {
		return ErrContract
	}
	return nil
}

// RetentionUntil is the earliest moment the record may be purged.
func (r EvidenceRecord) RetentionUntil() time.Time {
	return r.OccurredAt.AddDate(EvidenceRetentionYears, 0, 0)
}

// CanPurge reports whether the retention horizon has passed at now.
func (r EvidenceRecord) CanPurge(now time.Time) bool {
	return !now.Before(r.RetentionUntil())
}

// EvidenceDigest computes the digest an adapter stores for a piece of
// evidence content.
func EvidenceDigest(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// EvidenceBundle is the append-only, per-order evidence set. Records are
// keyed by (kind, reference id): re-adding the identical record is a
// no-op (webhook and job retries), while the same reference with a
// different digest or timestamp is a conflict, because preserved evidence
// must never silently change.
type EvidenceBundle struct {
	OrderID string
	records map[string]EvidenceRecord
}

func NewEvidenceBundle(orderID string) (EvidenceBundle, error) {
	if orderID == "" {
		return EvidenceBundle{}, ErrContract
	}
	return EvidenceBundle{OrderID: orderID, records: map[string]EvidenceRecord{}}, nil
}

func evidenceKey(kind EvidenceKind, referenceID string) string {
	return string(kind) + "\x00" + referenceID
}

// Add preserves one record and reports whether it was newly added.
func (b EvidenceBundle) Add(record EvidenceRecord) (EvidenceBundle, bool, error) {
	if err := record.Validate(); err != nil {
		return b, false, err
	}
	if record.OrderID != b.OrderID {
		return b, false, ErrContract
	}
	key := evidenceKey(record.Kind, record.ReferenceID)
	if existing, ok := b.records[key]; ok {
		if existing == record {
			return b, false, nil
		}
		return b, false, ErrConflict
	}
	next := EvidenceBundle{OrderID: b.OrderID, records: make(map[string]EvidenceRecord, len(b.records)+1)}
	for k, v := range b.records {
		next.records[k] = v
	}
	next.records[key] = record
	return next, true, nil
}

// Records returns the preserved evidence in a stable order (occurred at,
// then kind, then reference id) for dispute submission and audit.
func (b EvidenceBundle) Records() []EvidenceRecord {
	out := make([]EvidenceRecord, 0, len(b.records))
	for _, r := range b.records {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].OccurredAt.Equal(out[j].OccurredAt) {
			return out[i].OccurredAt.Before(out[j].OccurredAt)
		}
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].ReferenceID < out[j].ReferenceID
	})
	return out
}

// Has reports whether the bundle holds at least one record of kind.
func (b EvidenceBundle) Has(kind EvidenceKind) bool {
	for _, r := range b.records {
		if r.Kind == kind {
			return true
		}
	}
	return false
}

// MissingForDispute lists the evidence kinds a chargeback response needs
// that this bundle does not hold yet. Consent and screening are always
// required; delivery and communication are required once any unit was
// provided. An empty result means the bundle is submittable as-is.
func (b EvidenceBundle) MissingForDispute(anyUnitProvided bool) []EvidenceKind {
	required := []EvidenceKind{EvidenceConsent, EvidenceScreening}
	if anyUnitProvided {
		required = append(required, EvidenceDelivery, EvidenceCommunication)
	}
	var missing []EvidenceKind
	for _, kind := range required {
		if !b.Has(kind) {
			missing = append(missing, kind)
		}
	}
	return missing
}

// Deterministic idempotency keys. The same logical operation always
// derives the same key, so a retry after a timeout replays at Stripe
// instead of charging or refunding twice. Keys embed only internal ids,
// never personal data.

// CheckoutIdempotencyKey keys Checkout Session creation by draft id, so
// multiple sessions for one draft collapse into one order (canonical
// §4.3) and a double-submitted checkout cannot double-charge.
func CheckoutIdempotencyKey(draftID string) (string, error) {
	if draftID == "" {
		return "", ErrContract
	}
	return "checkout-" + draftID, nil
}

// RefundIdempotencyKey keys one approved refund event of one order. The
// event id is the CM-06 ledger event id, so executing the same approved
// refund twice sends the same key and Stripe returns the first refund.
func RefundIdempotencyKey(orderID, refundEventID string) (string, error) {
	if orderID == "" || refundEventID == "" {
		return "", ErrContract
	}
	return "refund-" + orderID + "-" + refundEventID, nil
}

// DisputeEventKey keys one dispute state observation. A second dispute or
// an amount change on the same dispute is a new event with a new key, so
// the CM-06 provisional allocation is recalculated exactly once per
// observed state (canonical §4.3).
func DisputeEventKey(disputeID, status string, amountMinor int64) (string, error) {
	if disputeID == "" || status == "" || amountMinor < 0 {
		return "", ErrContract
	}
	return "dispute-" + disputeID + "-" + status + "-" + strconv.FormatInt(amountMinor, 10), nil
}

// OperationFingerprint binds an idempotency key to the operation it was
// first used for: kind, target and amount. Reusing a key with a
// different fingerprint is a programming error or an attack, never a
// retry, and the claim ledger rejects it.
func OperationFingerprint(kind, targetID string, amountMinor int64, currency string) string {
	joined := strings.Join([]string{kind, targetID, strconv.FormatInt(amountMinor, 10), strings.ToUpper(currency)}, "\x00")
	return EvidenceDigest([]byte(joined))
}

// ClaimLedger is the local half of double-execution prevention. Stripe
// idempotency keys expire (about 24 hours), so the ledger keeps the
// claim: the first claim of a key proceeds, a replay with the same
// fingerprint is reported as already claimed so the caller returns the
// recorded outcome instead of executing again, and a replay with a
// different fingerprint is a conflict.
type ClaimLedger struct {
	claims map[string]string // idempotency key -> fingerprint
}

func NewClaimLedger() ClaimLedger {
	return ClaimLedger{claims: map[string]string{}}
}

// Claim registers key for fingerprint and reports whether this call is
// the first claim. first=false with no error means an identical replay.
func (l ClaimLedger) Claim(key, fingerprint string) (ClaimLedger, bool, error) {
	if key == "" || fingerprint == "" {
		return l, false, ErrContract
	}
	if existing, ok := l.claims[key]; ok {
		if existing == fingerprint {
			return l, false, nil
		}
		return l, false, ErrConflict
	}
	next := ClaimLedger{claims: make(map[string]string, len(l.claims)+1)}
	for k, v := range l.claims {
		next.claims[k] = v
	}
	next.claims[key] = fingerprint
	return next, true, nil
}

// RefundExecutionGuard caps cumulative executed cash refunds at the
// charged total A of the order, on top of the CM-06 ledger arithmetic.
// Even if two refund paths race, the guard admits executions only while
// the running total stays within A, and each refund event executes at
// most once. This is the last line against a double refund paying the
// buyer more than they were charged (canonical §11.3).
type RefundExecutionGuard struct {
	amounts  OrderAmounts
	executed map[string]int64 // refund event id -> cash executed
	total    int64
}

func NewRefundExecutionGuard(amounts OrderAmounts) (RefundExecutionGuard, error) {
	if err := amounts.Validate(); err != nil {
		return RefundExecutionGuard{}, err
	}
	return RefundExecutionGuard{amounts: amounts, executed: map[string]int64{}}, nil
}

// Execute admits one refund execution of cashMinor for refundEventID and
// reports whether it was newly admitted. Replaying the same event with
// the same amount is a no-op; the same event with a different amount, or
// any execution that would push cumulative cash refunds past A, is a
// conflict and must not reach Stripe.
func (g RefundExecutionGuard) Execute(refundEventID string, cashMinor int64) (RefundExecutionGuard, bool, error) {
	if refundEventID == "" || cashMinor < 0 {
		return g, false, ErrContract
	}
	if existing, ok := g.executed[refundEventID]; ok {
		if existing == cashMinor {
			return g, false, nil
		}
		return g, false, ErrConflict
	}
	if g.total+cashMinor > g.amounts.Charged() {
		return g, false, ErrConflict
	}
	next := RefundExecutionGuard{
		amounts:  g.amounts,
		executed: make(map[string]int64, len(g.executed)+1),
		total:    g.total + cashMinor,
	}
	for k, v := range g.executed {
		next.executed[k] = v
	}
	next.executed[refundEventID] = cashMinor
	return next, true, nil
}

// ExecutedTotal is the cumulative cash refund admitted so far.
func (g RefundExecutionGuard) ExecutedTotal() int64 { return g.total }
