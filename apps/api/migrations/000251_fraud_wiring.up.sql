-- US wiring A17 (CM-12): persistence for fraud screening results, the
-- append-only chargeback evidence bundle, the idempotency claim ledger,
-- captured Stripe disputes and admitted refund executions. Identifiers and
-- outcome codes only; no card data or personal data is stored here.
-- Evidence retention matches the 7-year order-record horizon
-- (commerce.EvidenceRetentionYears); nothing here purges rows.

CREATE TABLE fraud_screening_results (
    payment_intent_id text PRIMARY KEY,
    order_id text NOT NULL,
    risk_level text NOT NULL CHECK (risk_level IN ('normal', 'elevated', 'highest', 'unknown')),
    risk_score integer NOT NULL CHECK (risk_score BETWEEN -1 AND 100),
    network_status text NOT NULL DEFAULT '',
    three_d_secure text NOT NULL CHECK (three_d_secure IN (
        'authenticated', 'attempt_acknowledged', 'not_authenticated', 'not_requested')),
    recorded_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX fraud_screening_results_order_idx ON fraud_screening_results (order_id);
ALTER TABLE fraud_screening_results ENABLE ROW LEVEL SECURITY;

CREATE TABLE fraud_evidence_records (
    order_id text NOT NULL,
    kind text NOT NULL CHECK (kind IN (
        'consent', 'delivery', 'communication', 'screening', 'refund', 'dispute')),
    reference_id text NOT NULL,
    digest text NOT NULL CHECK (digest ~ '^[0-9a-f]{64}$'),
    occurred_at timestamptz NOT NULL,
    recorded_at timestamptz NOT NULL,
    PRIMARY KEY (order_id, kind, reference_id),
    CHECK (recorded_at >= occurred_at)
);
ALTER TABLE fraud_evidence_records ENABLE ROW LEVEL SECURITY;

CREATE TABLE fraud_claims (
    idempotency_key text PRIMARY KEY,
    fingerprint text NOT NULL CHECK (fingerprint ~ '^[0-9a-f]{64}$'),
    kind text NOT NULL,
    target_id text NOT NULL,
    amount_minor bigint NOT NULL CHECK (amount_minor >= 0),
    currency text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE fraud_claims ENABLE ROW LEVEL SECURITY;

CREATE TABLE fraud_disputes (
    dispute_id text PRIMARY KEY,
    order_id text,
    payment_intent_id text NOT NULL,
    amount_minor bigint NOT NULL CHECK (amount_minor >= 0),
    currency text NOT NULL DEFAULT '',
    status text NOT NULL,
    reason text NOT NULL DEFAULT '',
    evidence_due_by timestamptz,
    evidence_submitted_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX fraud_disputes_order_idx ON fraud_disputes (order_id) WHERE order_id IS NOT NULL;
CREATE INDEX fraud_disputes_payment_intent_idx ON fraud_disputes (payment_intent_id);
ALTER TABLE fraud_disputes ENABLE ROW LEVEL SECURITY;

CREATE TABLE fraud_refund_executions (
    order_id text NOT NULL,
    refund_event_id text NOT NULL,
    cash_minor bigint NOT NULL CHECK (cash_minor >= 0),
    currency text NOT NULL DEFAULT 'USD',
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (order_id, refund_event_id)
);
ALTER TABLE fraud_refund_executions ENABLE ROW LEVEL SECURITY;
