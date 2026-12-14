-- US wiring A20: tax-calendar persistence (obligations, separated
-- ECI/PE and Form 1099 basis records, deposit execution records).
-- Deposit records are bookkeeping only: no real deposit or filing is
-- executed here (B5). The deadline-notification dedupe table is shared
-- with A19 so a deadline notifies once across both surfaces.

CREATE TABLE tax_obligations (
    id uuid PRIMARY KEY,
    source_key text NOT NULL UNIQUE,
    kind text NOT NULL CHECK (kind IN (
        'sales_tax_registration', 'sales_tax_filing', 'sales_tax_payment',
        'withholding_deposit', 'form_1042_filing', 'form_1042s_delivery',
        'ein_application', 'state_tax', 'eci_pe_review')),
    jurisdiction text NOT NULL DEFAULT '',
    due_date date NOT NULL,
    route text NOT NULL CHECK (route IN (
        'fax', 'state_portal', 'tax_accountant', 'bank_deposit',
        'internal_review')),
    deposit_required boolean NOT NULL DEFAULT false,
    status text NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'done', 'not_applicable')),
    completed_at timestamptz,
    note text NOT NULL DEFAULT '',
    updated_by uuid,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (kind <> 'ein_application' OR route = 'fax')
);
CREATE INDEX tax_obligations_due_idx ON tax_obligations (status, due_date);
ALTER TABLE tax_obligations ENABLE ROW LEVEL SECURITY;

CREATE TABLE tax_basis_records (
    id bigserial PRIMARY KEY,
    kind text NOT NULL CHECK (kind IN ('eci_pe', 'form_1099')),
    statement text NOT NULL CHECK (statement <> ''),
    trigger text NOT NULL DEFAULT '',
    recorded_by uuid,
    recorded_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE tax_basis_records ENABLE ROW LEVEL SECURITY;

CREATE TABLE tax_deposit_records (
    id bigserial PRIMARY KEY,
    obligation_id uuid NOT NULL REFERENCES tax_obligations (id),
    amount_cents bigint NOT NULL CHECK (amount_cents > 0),
    currency text NOT NULL DEFAULT 'USD',
    reference text NOT NULL DEFAULT '',
    idempotency_key text NOT NULL UNIQUE,
    created_by uuid,
    created_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE tax_deposit_records ENABLE ROW LEVEL SECURITY;

-- Shared with A19 (000253); created here only if A19 has not landed yet.
CREATE TABLE IF NOT EXISTS tax_deadline_notifications (
    notification_key text PRIMARY KEY,
    kind text NOT NULL,
    due_date date NOT NULL,
    notified_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE tax_deadline_notifications ENABLE ROW LEVEL SECURITY;
