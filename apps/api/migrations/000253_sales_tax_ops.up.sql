-- US wiring A19: sales-tax operations persistence (registrations,
-- state holds, replaceable nexus thresholds, 50%/80% alert ledger,
-- liability ledger) plus the deadline-notification dedupe table shared
-- with A20. No registration rows are seeded: registrations are entered
-- by the operator only after a real registration exists (B1). The hold
-- seed rows record the operator's current stop decisions with reasons
-- distinguished; they do not replace the code-level blocks.

CREATE TABLE sales_tax_registrations (
    state text PRIMARY KEY CHECK (state ~ '^[A-Z]{2}$'),
    registered_on date NOT NULL,
    frequency text NOT NULL CHECK (frequency IN ('monthly', 'quarterly', 'annual')),
    due_days_after_period_end integer NOT NULL DEFAULT 0
        CHECK (due_days_after_period_end >= 0),
    trailing_nexus_months integer NOT NULL DEFAULT 0
        CHECK (trailing_nexus_months >= 0),
    deregistered_on date,
    ein_required boolean NOT NULL DEFAULT false,
    note text NOT NULL DEFAULT '',
    updated_by uuid,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (deregistered_on IS NULL OR deregistered_on >= registered_on)
);
ALTER TABLE sales_tax_registrations ENABLE ROW LEVEL SECURITY;

CREATE TABLE sales_tax_state_holds (
    state text PRIMARY KEY CHECK (state ~ '^[A-Z]{2}$'),
    reasons text[] NOT NULL CHECK (cardinality(reasons) >= 1),
    active boolean NOT NULL DEFAULT true,
    note text NOT NULL DEFAULT '',
    updated_by uuid,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE sales_tax_state_holds ENABLE ROW LEVEL SECURITY;

-- Operator stop decisions (2026-12-13/14). WA/CT: sales-tax undetermined
-- plus health-data hold. NV: health-data hold only (not a sales-tax
-- classification stop). AK/CO: sales-tax undetermined.
INSERT INTO sales_tax_state_holds (state, reasons, note) VALUES
    ('WA', ARRAY['sales_tax_undetermined', 'health_data'], 'operator stop decision'),
    ('CT', ARRAY['sales_tax_undetermined', 'health_data'], 'operator stop decision'),
    ('NV', ARRAY['health_data'], 'operator stop decision'),
    ('AK', ARRAY['sales_tax_undetermined'], 'operator stop decision'),
    ('CO', ARRAY['sales_tax_undetermined'], 'operator stop decision');

CREATE TABLE sales_tax_threshold_overrides (
    state text PRIMARY KEY CHECK (state ~ '^[A-Z]{2}$'),
    threshold_cents bigint NOT NULL CHECK (threshold_cents > 0),
    tx_threshold bigint NOT NULL DEFAULT 0 CHECK (tx_threshold >= 0),
    mode text NOT NULL CHECK (mode IN ('amount_only', 'amount_or_tx', 'amount_and_tx')),
    source_note text NOT NULL DEFAULT '',
    updated_by uuid,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE sales_tax_threshold_overrides ENABLE ROW LEVEL SECURITY;

CREATE TABLE sales_tax_nexus_alerts (
    state text NOT NULL CHECK (state ~ '^[A-Z]{2}$'),
    level text NOT NULL CHECK (level IN ('notify_50', 'notify_80_register', 'exceeded')),
    ratio_bps bigint NOT NULL DEFAULT 0,
    sales_cents bigint NOT NULL DEFAULT 0,
    tx_count bigint NOT NULL DEFAULT 0,
    notified_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (state, level)
);
ALTER TABLE sales_tax_nexus_alerts ENABLE ROW LEVEL SECURITY;

CREATE TABLE sales_tax_liability_entries (
    id bigserial PRIMARY KEY,
    state text NOT NULL CHECK (state ~ '^[A-Z]{2}$'),
    kind text NOT NULL CHECK (kind IN ('collected', 'remitted', 'adjustment')),
    amount_cents bigint NOT NULL,
    reference text NOT NULL DEFAULT '',
    idempotency_key text NOT NULL UNIQUE,
    created_by uuid,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX sales_tax_liability_state_idx
    ON sales_tax_liability_entries (state, created_at);
ALTER TABLE sales_tax_liability_entries ENABLE ROW LEVEL SECURITY;

-- Shared by A19 filing deadlines and A20 tax-calendar obligations so a
-- deadline is notified once across both surfaces.
CREATE TABLE tax_deadline_notifications (
    notification_key text PRIMARY KEY,
    kind text NOT NULL,
    due_date date NOT NULL,
    notified_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE tax_deadline_notifications ENABLE ROW LEVEL SECURITY;
