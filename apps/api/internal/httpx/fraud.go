package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/hinata/track-talk/apps/api/internal/commerce"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/stripe"
	"github.com/jackc/pgx/v5"
)

// US wiring A17 (CM-12): persistence and capture for the fraud domain
// (commerce/fraud.go). Screening results arrive on charge.succeeded,
// disputes on charge.dispute.*; both are recorded append-only with the
// claim ledger absorbing webhook replays. Evidence submission goes
// through the Stripe dispute evidence API in test mode only: a live key
// never submits from here (real dispute response stays an operator
// decision, B8). The refund execution guard is the admission point the
// refund engine (A12) calls before executing a cash refund.

var errFraudRefundHeld = errors.New("refund held by open dispute")

// parseChargeScreening reads the Radar / 3D Secure outcome of a charge.
// The order id comes from charge metadata when present (USD checkout sets
// it on the payment intent); without it the payment intent id keys the
// record so the outcome is still preserved and can be re-linked later.
func parseChargeScreening(ev stripe.Event, now time.Time) (commerce.ScreeningResult, bool) {
	var ch struct {
		PaymentIntent string            `json:"payment_intent"`
		Metadata      map[string]string `json:"metadata"`
		Outcome       *struct {
			RiskLevel     string `json:"risk_level"`
			RiskScore     *int   `json:"risk_score"`
			NetworkStatus string `json:"network_status"`
		} `json:"outcome"`
		PaymentMethodDetails *struct {
			Card *struct {
				ThreeDSecure *struct {
					Authenticated bool `json:"authenticated"`
				} `json:"three_d_secure"`
			} `json:"card"`
		} `json:"payment_method_details"`
	}
	if err := json.Unmarshal(ev.Data.Object, &ch); err != nil || ch.PaymentIntent == "" {
		return commerce.ScreeningResult{}, false
	}
	result := commerce.ScreeningResult{
		OrderID:         ch.Metadata["order_id"],
		PaymentIntentID: ch.PaymentIntent,
		RiskLevel:       commerce.RadarRiskUnknown,
		RiskScore:       -1,
		ThreeDSecure:    commerce.ThreeDSecureNotRequested,
		RecordedAt:      now.UTC(),
	}
	if result.OrderID == "" {
		result.OrderID = ch.PaymentIntent
	}
	if ch.Outcome != nil {
		switch commerce.RadarRiskLevel(ch.Outcome.RiskLevel) {
		case commerce.RadarRiskNormal, commerce.RadarRiskElevated, commerce.RadarRiskHighest:
			result.RiskLevel = commerce.RadarRiskLevel(ch.Outcome.RiskLevel)
		}
		if ch.Outcome.RiskScore != nil {
			result.RiskScore = *ch.Outcome.RiskScore
		}
		result.NetworkStatus = ch.Outcome.NetworkStatus
	}
	if ch.PaymentMethodDetails != nil && ch.PaymentMethodDetails.Card != nil &&
		ch.PaymentMethodDetails.Card.ThreeDSecure != nil {
		if ch.PaymentMethodDetails.Card.ThreeDSecure.Authenticated {
			result.ThreeDSecure = commerce.ThreeDSecureAuthenticated
		} else {
			result.ThreeDSecure = commerce.ThreeDSecureNotAuthenticated
		}
	}
	if err := result.Validate(); err != nil {
		return commerce.ScreeningResult{}, false
	}
	return result, true
}

func (s *Server) recordFraudScreening(ctx context.Context, ev stripe.Event) error {
	result, ok := parseChargeScreening(ev, time.Now())
	if !ok {
		return nil
	}
	return s.tx(ctx, func(q *db.Queries) error {
		rows, err := q.InsertFraudScreening(ctx, db.InsertFraudScreeningParams{
			PaymentIntentID: result.PaymentIntentID,
			OrderID:         result.OrderID,
			RiskLevel:       string(result.RiskLevel),
			RiskScore:       int32(result.RiskScore),
			NetworkStatus:   result.NetworkStatus,
			ThreeDSecure:    string(result.ThreeDSecure),
			RecordedAt:      result.RecordedAt,
		})
		if err != nil || rows == 1 {
			return err
		}
		// Replay: identical outcome is a no-op, a different one conflicts
		// (commerce.ScreeningLedger semantics) and must be investigated.
		existing, err := q.GetFraudScreening(ctx, result.PaymentIntentID)
		if err != nil {
			return err
		}
		if existing.OrderID != result.OrderID || existing.RiskLevel != string(result.RiskLevel) ||
			int(existing.RiskScore) != result.RiskScore ||
			existing.NetworkStatus != result.NetworkStatus ||
			existing.ThreeDSecure != string(result.ThreeDSecure) {
			return commerce.ErrConflict
		}
		return nil
	})
}

type fraudDisputeEvent struct {
	ID            string
	Amount        int64
	Currency      string
	Status        string
	Reason        string
	PaymentIntent string
	OrderID       string
	DueBy         time.Time
	Created       time.Time
}

func parseFraudDispute(ev stripe.Event) (fraudDisputeEvent, bool) {
	var d struct {
		ID              string            `json:"id"`
		Amount          int64             `json:"amount"`
		Currency        string            `json:"currency"`
		Status          string            `json:"status"`
		Reason          string            `json:"reason"`
		PaymentIntent   string            `json:"payment_intent"`
		Metadata        map[string]string `json:"metadata"`
		Created         int64             `json:"created"`
		EvidenceDetails *struct {
			DueBy int64 `json:"due_by"`
		} `json:"evidence_details"`
	}
	if err := json.Unmarshal(ev.Data.Object, &d); err != nil || d.ID == "" || d.PaymentIntent == "" {
		return fraudDisputeEvent{}, false
	}
	status := d.Status
	if status == "" {
		// Stripe always sends a status; record a missing one as unknown
		// rather than failing the webhook (existing JP dispute handling
		// must not break on a partial payload).
		status = "unknown"
	}
	out := fraudDisputeEvent{
		ID: d.ID, Amount: d.Amount, Currency: strings.ToUpper(d.Currency),
		Status: status, Reason: d.Reason, PaymentIntent: d.PaymentIntent,
		OrderID: d.Metadata["order_id"],
	}
	if d.Created > 0 {
		out.Created = time.Unix(d.Created, 0).UTC()
	}
	if d.EvidenceDetails != nil && d.EvidenceDetails.DueBy > 0 {
		out.DueBy = time.Unix(d.EvidenceDetails.DueBy, 0).UTC()
	}
	return out, true
}

// recordFraudDispute captures one dispute observation: claim ledger first
// (replays are no-ops, key reuse with another fingerprint conflicts),
// then the dispute row and the evidence-bundle records.
func (s *Server) recordFraudDispute(ctx context.Context, ev stripe.Event) error {
	d, ok := parseFraudDispute(ev)
	if !ok {
		return nil
	}
	now := time.Now().UTC()
	occurred := d.Created
	if occurred.IsZero() || occurred.After(now) {
		occurred = now
	}
	key, err := commerce.DisputeEventKey(d.ID, d.Status, d.Amount)
	if err != nil {
		return err
	}
	fingerprint := commerce.OperationFingerprint("dispute", d.ID, d.Amount, d.Currency)
	return s.txRaw(ctx, func(q *db.Queries, tx pgx.Tx) error {
		if d.Currency == "USD" && (d.Status == "lost" || d.Status == "won") {
			kind := d.Status
			if kind == "lost" && d.Reason != "fraudulent" && d.Reason != "unauthorized" {
				kind = "review"
			}
			recordUSDRewardEvent(ctx, tx, usdRewardEvent{key: "dispute:" + d.ID, order: d.OrderID, payment: d.PaymentIntent, kind: kind, cash: d.Amount})
		}
		rows, err := q.InsertFraudClaim(ctx, db.InsertFraudClaimParams{
			IdempotencyKey: key, Fingerprint: fingerprint, Kind: "dispute",
			TargetID: d.ID, AmountMinor: d.Amount, Currency: d.Currency,
		})
		if err != nil {
			return err
		}
		if rows == 0 {
			existing, err := q.GetFraudClaim(ctx, key)
			if err != nil {
				return err
			}
			if existing.Fingerprint != fingerprint {
				return commerce.ErrConflict
			}
			return nil // identical replay
		}
		orderID := d.OrderID
		if orderID == "" {
			if screening, err := q.GetFraudScreening(ctx, d.PaymentIntent); err == nil {
				orderID = screening.OrderID
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		var orderPtr *string
		var duePtr *time.Time
		if orderID != "" {
			orderPtr = &orderID
		}
		if !d.DueBy.IsZero() {
			duePtr = &d.DueBy
		}
		if _, err := q.UpsertFraudDispute(ctx, db.UpsertFraudDisputeParams{
			DisputeID: d.ID, OrderID: orderPtr, PaymentIntentID: d.PaymentIntent,
			AmountMinor: d.Amount, Currency: d.Currency, Status: d.Status,
			Reason: d.Reason, EvidenceDueBy: duePtr,
		}); err != nil {
			return err
		}
		if orderID == "" {
			return nil
		}
		digest := commerce.EvidenceDigest([]byte(strings.Join(
			[]string{d.ID, d.Status, fmt.Sprint(d.Amount), d.Currency, d.Reason}, "\x00")))
		if _, err := q.InsertFraudEvidence(ctx, db.InsertFraudEvidenceParams{
			OrderID: orderID, Kind: string(commerce.EvidenceDispute),
			ReferenceID: d.ID, Digest: digest,
			OccurredAt: occurred, RecordedAt: now,
		}); err != nil {
			return err
		}
		// Link the screening outcome into the same bundle when present.
		if screening, err := q.GetFraudScreening(ctx, d.PaymentIntent); err == nil {
			screeningDigest := commerce.EvidenceDigest([]byte(strings.Join(
				[]string{screening.PaymentIntentID, screening.RiskLevel,
					fmt.Sprint(screening.RiskScore), screening.NetworkStatus,
					screening.ThreeDSecure}, "\x00")))
			_, err = q.InsertFraudEvidence(ctx, db.InsertFraudEvidenceParams{
				OrderID: orderID, Kind: string(commerce.EvidenceScreening),
				ReferenceID: d.PaymentIntent, Digest: screeningDigest,
				OccurredAt: screening.RecordedAt, RecordedAt: now,
			})
			return err
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		return nil
	})
}

// evaluateRefundGuard is the pure admission decision: an open dispute
// holds the refund, otherwise the commerce guard caps cumulative cash at
// the charged total and admits each refund event once.
func evaluateRefundGuard(amounts commerce.OrderAmounts, existing []db.FraudRefundExecution,
	refundEventID string, cashMinor int64, disputeOpen bool) (bool, error) {
	if disputeOpen {
		return false, errFraudRefundHeld
	}
	guard, err := commerce.NewRefundExecutionGuard(amounts)
	if err != nil {
		return false, err
	}
	for _, e := range existing {
		guard, _, err = guard.Execute(e.RefundEventID, e.CashMinor)
		if err != nil {
			return false, err
		}
	}
	_, admitted, err := guard.Execute(refundEventID, cashMinor)
	return admitted, err
}

// admitFraudRefund records one refund execution admission for a USD order.
// admitted=false with no error is an identical replay. The refund engine
// (A12) must call this before executing at Stripe and stop on error.
func admitFraudRefund(ctx context.Context, q *db.Queries, orderID, refundEventID string, cashMinor int64) (bool, error) {
	amountsRow, err := q.GetFraudOrderAmounts(ctx, orderID)
	if err != nil {
		return false, err
	}
	open, err := q.HasOpenFraudDisputeForOrder(ctx, orderID)
	if err != nil {
		return false, err
	}
	existing, err := q.ListFraudRefundExecutions(ctx, orderID)
	if err != nil {
		return false, err
	}
	admitted, err := evaluateRefundGuard(commerce.OrderAmounts{
		Currency: "USD", Price: amountsRow.PriceCents,
		Coupon: amountsRow.CouponCents, Tax: amountsRow.TaxCents,
	}, existing, refundEventID, cashMinor, open)
	if err != nil || !admitted {
		return admitted, err
	}
	rows, err := q.InsertFraudRefundExecution(ctx, db.InsertFraudRefundExecutionParams{
		OrderID: orderID, RefundEventID: refundEventID,
		CashMinor: cashMinor, Currency: "USD",
	})
	return rows == 1, err
}

func (s *Server) adminListFraudDisputes(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	rows, err := s.q.ListFraudDisputes(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	if rows == nil {
		rows = []db.FraudDispute{}
	}
	determinations, err := adminChargebackDeterminations(r.Context(), s.pool)
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"disputes": rows, "determinations": determinations})
}

type fraudEvidenceRequest struct {
	OrderID     string    `json:"order_id"`
	Kind        string    `json:"kind"`
	ReferenceID string    `json:"reference_id"`
	Digest      string    `json:"digest"`
	OccurredAt  time.Time `json:"occurred_at"`
}

// adminRecordFraudEvidence preserves one evidence reference (digest only;
// the content stays in its own system). Re-adding the identical record is
// a no-op; the same reference with a different digest conflicts.
func (s *Server) adminRecordFraudEvidence(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	var req fraudEvidenceRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "読めませんでした")
		return
	}
	now := time.Now().UTC()
	record := commerce.EvidenceRecord{
		OrderID: req.OrderID, Kind: commerce.EvidenceKind(req.Kind),
		ReferenceID: req.ReferenceID, Digest: strings.ToLower(req.Digest),
		OccurredAt: req.OccurredAt, RecordedAt: now,
	}
	if err := record.Validate(); err != nil {
		Error(w, http.StatusUnprocessableEntity, "validation_error", "証拠記録の形式が正しくありません")
		return
	}
	err := s.tx(r.Context(), func(q *db.Queries) error {
		rows, err := q.InsertFraudEvidence(r.Context(), db.InsertFraudEvidenceParams{
			OrderID: record.OrderID, Kind: string(record.Kind),
			ReferenceID: record.ReferenceID, Digest: record.Digest,
			OccurredAt: record.OccurredAt, RecordedAt: record.RecordedAt,
		})
		if err != nil {
			return err
		}
		if rows == 0 {
			existing, err := q.ListFraudEvidence(r.Context(), record.OrderID)
			if err != nil {
				return err
			}
			for _, e := range existing {
				if e.Kind == string(record.Kind) && e.ReferenceID == record.ReferenceID &&
					e.Digest != record.Digest {
					return commerce.ErrConflict
				}
			}
		}
		return recordAdminActionKey(r.Context(), q, r, admin.ID,
			"fraud_evidence.record", "fraud_evidence", record.OrderID, nil,
			map[string]any{"kind": string(record.Kind), "reference_id": record.ReferenceID})
	})
	if errors.Is(err, commerce.ErrConflict) {
		Error(w, http.StatusConflict, "conflict", "同じ参照の証拠が別の内容で記録されています")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"recorded": true})
}

// fraudEvidenceText renders the bundle as the Stripe evidence text:
// references and digests only, never personal data.
func fraudEvidenceText(orderID string, records []db.FraudEvidenceRecord) string {
	sorted := append([]db.FraudEvidenceRecord(nil), records...)
	sort.Slice(sorted, func(i, j int) bool {
		if !sorted[i].OccurredAt.Equal(sorted[j].OccurredAt) {
			return sorted[i].OccurredAt.Before(sorted[j].OccurredAt)
		}
		if sorted[i].Kind != sorted[j].Kind {
			return sorted[i].Kind < sorted[j].Kind
		}
		return sorted[i].ReferenceID < sorted[j].ReferenceID
	})
	var b strings.Builder
	fmt.Fprintf(&b, "TrackTalk order %s evidence bundle (references and SHA-256 digests; source records retained %d years):\n",
		orderID, commerce.EvidenceRetentionYears)
	for _, rec := range sorted {
		fmt.Fprintf(&b, "- %s %s %s %s\n", rec.Kind, rec.ReferenceID, rec.Digest,
			rec.OccurredAt.UTC().Format(time.RFC3339))
	}
	return b.String()
}

// adminSubmitFraudEvidence submits the preserved bundle to Stripe. Test
// mode only: with a live or unknown key it refuses before any API call,
// so this wiring can never answer a real dispute by itself.
func (s *Server) adminSubmitFraudEvidence(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	isTest, known := s.stripe.KeyMode()
	if !known || !isTest {
		Error(w, http.StatusConflict, "evidence_submission_test_mode_only",
			"証拠提出はテストモードでのみ実行できます")
		return
	}
	disputeID := chi.URLParam(r, "id")
	dispute, err := s.q.GetFraudDispute(r.Context(), disputeID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if dispute.OrderID == nil || *dispute.OrderID == "" {
		Error(w, http.StatusUnprocessableEntity, "evidence_order_unlinked",
			"注文に紐付いていない異議には証拠を提出できません")
		return
	}
	orderID := *dispute.OrderID
	records, err := s.q.ListFraudEvidence(r.Context(), orderID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	bundle, err := commerce.NewEvidenceBundle(orderID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	for _, rec := range records {
		bundle, _, err = bundle.Add(commerce.EvidenceRecord{
			OrderID: rec.OrderID, Kind: commerce.EvidenceKind(rec.Kind),
			ReferenceID: rec.ReferenceID, Digest: rec.Digest,
			OccurredAt: rec.OccurredAt, RecordedAt: rec.RecordedAt,
		})
		if err != nil {
			MapDBError(w, err)
			return
		}
	}
	if missing := bundle.MissingForDispute(false); len(missing) > 0 {
		names := make([]string, len(missing))
		for i, m := range missing {
			names[i] = string(m)
		}
		Error(w, http.StatusUnprocessableEntity, "evidence_incomplete",
			"証拠が不足しています: "+strings.Join(names, ", "))
		return
	}
	submitted, err := s.stripe.SubmitDisputeEvidence(r.Context(), disputeID,
		map[string]string{"uncategorized_text": fraudEvidenceText(orderID, records)},
		"dispute-evidence-"+disputeID)
	if err != nil {
		Error(w, http.StatusBadGateway, "stripe_error", "証拠を提出できませんでした")
		return
	}
	err = s.tx(r.Context(), func(q *db.Queries) error {
		if err := q.MarkFraudDisputeEvidenceSubmitted(r.Context(), disputeID); err != nil {
			return err
		}
		return recordAdminActionKey(r.Context(), q, r, admin.ID,
			"fraud_evidence.submit_test_mode", "fraud_dispute", disputeID, nil,
			map[string]any{"status": submitted.Status})
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"submitted": true, "status": submitted.Status})
}

type fraudRefundGuardRequest struct {
	OrderID       string `json:"order_id"`
	RefundEventID string `json:"refund_event_id"`
	CashMinor     int64  `json:"cash_minor"`
}

// adminFraudRefundGuard is the admission endpoint for one refund execution.
// It records the admission only; executing the refund stays with A12.
func (s *Server) adminFraudRefundGuard(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	var req fraudRefundGuardRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil ||
		req.OrderID == "" || req.RefundEventID == "" || req.CashMinor < 0 {
		Error(w, http.StatusUnprocessableEntity, "validation_error", "返金ガードの入力が正しくありません")
		return
	}
	var admitted bool
	err := s.tx(r.Context(), func(q *db.Queries) error {
		var err error
		admitted, err = admitFraudRefund(r.Context(), q, req.OrderID, req.RefundEventID, req.CashMinor)
		if err != nil {
			return err
		}
		return recordAdminActionKey(r.Context(), q, r, admin.ID,
			"fraud_refund_guard.admit", "fraud_refund_guard", req.OrderID, nil,
			map[string]any{"refund_event_id": req.RefundEventID,
				"cash_minor": req.CashMinor, "admitted": admitted})
	})
	switch {
	case errors.Is(err, errFraudRefundHeld):
		Error(w, http.StatusConflict, "refund_held_open_dispute",
			"異議申し立て中のため返金を止めています")
	case errors.Is(err, commerce.ErrConflict):
		Error(w, http.StatusConflict, "refund_guard_conflict",
			"返金累計が請求額を超えるか、同じ返金イベントが別の金額で記録されています")
	case errors.Is(err, pgx.ErrNoRows):
		Error(w, http.StatusNotFound, "not_found", "注文が見つかりませんでした")
	case err != nil:
		MapDBError(w, err)
	default:
		JSON(w, http.StatusOK, map[string]any{"admitted": admitted})
	}
}
