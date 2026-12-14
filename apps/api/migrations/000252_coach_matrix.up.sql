-- US wiring A18 (US-07): persistence for the per-coach judgment matrix.
-- No seed rows: a coach without a record, or with pending judgments, is
-- not sellable to US buyers (fail-closed). Confirmation results are
-- entered by the operator after the real checks (B4); nothing here
-- fabricates a pass.

CREATE TABLE coach_matrix_records (
    coach_id uuid PRIMARY KEY REFERENCES coach_profiles (profile_id) ON DELETE CASCADE,
    work_country text NOT NULL DEFAULT '',
    work_state text NOT NULL DEFAULT '',
    work_city text NOT NULL DEFAULT '',
    residence_country text NOT NULL DEFAULT '',
    tax_status text NOT NULL DEFAULT 'unconfirmed'
        CHECK (tax_status IN ('unconfirmed', 'us_person', 'foreign')),
    withholding_setup_done boolean NOT NULL DEFAULT false,
    abc text NOT NULL DEFAULT 'pending'
        CHECK (abc IN ('pending', 'pass', 'fail', 'not_applicable')),
    irs text NOT NULL DEFAULT 'pending'
        CHECK (irs IN ('pending', 'pass', 'fail', 'not_applicable')),
    flsa text NOT NULL DEFAULT 'pending'
        CHECK (flsa IN ('pending', 'pass', 'fail', 'not_applicable')),
    insurance text NOT NULL DEFAULT 'pending'
        CHECK (insurance IN ('pending', 'pass', 'fail', 'not_applicable')),
    freelance text NOT NULL DEFAULT 'pending'
        CHECK (freelance IN ('pending', 'pass', 'fail', 'not_applicable')),
    contract text NOT NULL DEFAULT 'pending'
        CHECK (contract IN ('pending', 'pass', 'fail', 'not_applicable')),
    final_consent text NOT NULL DEFAULT 'pending'
        CHECK (final_consent IN ('pending', 'pass', 'fail', 'not_applicable')),
    final_consent_version text NOT NULL DEFAULT '',
    final_consent_at timestamptz,
    ny_payment_aggregate_cents bigint NOT NULL DEFAULT 0
        CHECK (ny_payment_aggregate_cents >= 0),
    ny_written_contract_done boolean NOT NULL DEFAULT false,
    reassessment_pending boolean NOT NULL DEFAULT false,
    events jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(events) = 'array'),
    updated_by uuid,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE coach_matrix_records ENABLE ROW LEVEL SECURITY;
