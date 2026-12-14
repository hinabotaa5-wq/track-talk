-- name: InsertFraudScreening :execrows
INSERT INTO fraud_screening_results (
    payment_intent_id, order_id, risk_level, risk_score, network_status,
    three_d_secure, recorded_at)
VALUES (
    sqlc.arg(payment_intent_id)::text, sqlc.arg(order_id)::text,
    sqlc.arg(risk_level)::text, sqlc.arg(risk_score)::integer,
    sqlc.arg(network_status)::text, sqlc.arg(three_d_secure)::text,
    sqlc.arg(recorded_at)::timestamptz)
ON CONFLICT (payment_intent_id) DO NOTHING;

-- name: GetFraudScreening :one
SELECT * FROM fraud_screening_results
WHERE payment_intent_id = sqlc.arg(payment_intent_id)::text;

-- name: InsertFraudEvidence :execrows
INSERT INTO fraud_evidence_records (
    order_id, kind, reference_id, digest, occurred_at, recorded_at)
VALUES (
    sqlc.arg(order_id)::text, sqlc.arg(kind)::text,
    sqlc.arg(reference_id)::text, sqlc.arg(digest)::text,
    sqlc.arg(occurred_at)::timestamptz, sqlc.arg(recorded_at)::timestamptz)
ON CONFLICT (order_id, kind, reference_id) DO NOTHING;

-- name: ListFraudEvidence :many
SELECT * FROM fraud_evidence_records
WHERE order_id = sqlc.arg(order_id)::text
ORDER BY occurred_at, kind, reference_id;

-- name: InsertFraudClaim :execrows
INSERT INTO fraud_claims (
    idempotency_key, fingerprint, kind, target_id, amount_minor, currency)
VALUES (
    sqlc.arg(idempotency_key)::text, sqlc.arg(fingerprint)::text,
    sqlc.arg(kind)::text, sqlc.arg(target_id)::text,
    sqlc.arg(amount_minor)::bigint, sqlc.arg(currency)::text)
ON CONFLICT (idempotency_key) DO NOTHING;

-- name: GetFraudClaim :one
SELECT * FROM fraud_claims
WHERE idempotency_key = sqlc.arg(idempotency_key)::text;

-- name: UpsertFraudDispute :one
INSERT INTO fraud_disputes (
    dispute_id, order_id, payment_intent_id, amount_minor, currency,
    status, reason, evidence_due_by)
VALUES (
    sqlc.arg(dispute_id)::text, sqlc.narg(order_id)::text,
    sqlc.arg(payment_intent_id)::text, sqlc.arg(amount_minor)::bigint,
    sqlc.arg(currency)::text, sqlc.arg(status)::text,
    sqlc.arg(reason)::text, sqlc.narg(evidence_due_by)::timestamptz)
ON CONFLICT (dispute_id) DO UPDATE SET
    order_id = COALESCE(fraud_disputes.order_id, EXCLUDED.order_id),
    amount_minor = EXCLUDED.amount_minor,
    currency = EXCLUDED.currency,
    status = EXCLUDED.status,
    reason = EXCLUDED.reason,
    evidence_due_by = COALESCE(EXCLUDED.evidence_due_by, fraud_disputes.evidence_due_by),
    updated_at = now()
RETURNING *;

-- name: GetFraudDispute :one
SELECT * FROM fraud_disputes
WHERE dispute_id = sqlc.arg(dispute_id)::text;

-- name: ListFraudDisputes :many
SELECT * FROM fraud_disputes ORDER BY updated_at DESC, dispute_id LIMIT 100;

-- name: MarkFraudDisputeEvidenceSubmitted :exec
UPDATE fraud_disputes
SET evidence_submitted_at = COALESCE(evidence_submitted_at, now()), updated_at = now()
WHERE dispute_id = sqlc.arg(dispute_id)::text;

-- name: InsertFraudRefundExecution :execrows
INSERT INTO fraud_refund_executions (order_id, refund_event_id, cash_minor, currency)
VALUES (
    sqlc.arg(order_id)::text, sqlc.arg(refund_event_id)::text,
    sqlc.arg(cash_minor)::bigint, sqlc.arg(currency)::text)
ON CONFLICT (order_id, refund_event_id) DO NOTHING;

-- name: ListFraudRefundExecutions :many
SELECT * FROM fraud_refund_executions
WHERE order_id = sqlc.arg(order_id)::text
ORDER BY created_at, refund_event_id;

-- name: GetFraudOrderAmounts :one
SELECT price_cents, coupon_cents, tax_cents FROM commerce_us_checkouts
WHERE order_id = sqlc.arg(order_id)::text;

-- name: HasOpenFraudDisputeForOrder :one
SELECT EXISTS (
    SELECT 1 FROM fraud_disputes
    WHERE order_id = sqlc.arg(order_id)::text
      AND status IN ('warning_needs_response', 'warning_under_review',
                     'needs_response', 'under_review')
);
