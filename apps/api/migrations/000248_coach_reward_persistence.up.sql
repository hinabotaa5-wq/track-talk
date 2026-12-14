-- A13 (CM-07): コーチ報酬の合意通貨計算の永続化・送金アダプタ・就労地/税務身分記録の土台。
-- 追加型 (expand) のみ。既存の国内報酬経路 (coach_earnings / coach_payouts) は
-- 変更せず並走させる。実送金はこの migration では行わない。
-- coach_id に外部キーを張らない: コーチ退会後も未払い報酬の記録を残すため
-- (admin_actions と同じ扱い)。本人確認・税務身分が未確定のコーチは
-- アプリケーション側で送金対象にしない (B4/B5 境界)。

CREATE TABLE coach_reward_records (
    id uuid PRIMARY KEY,
    coach_id uuid NOT NULL,
    order_id text NOT NULL,
    unit_id text NOT NULL,
    unit_kind text NOT NULL CHECK (unit_kind IN ('single', 'group', 'summary')),
    base_currency text NOT NULL CHECK (base_currency IN ('JPY', 'USD', 'GBP')),
    base_amount_minor bigint NOT NULL CHECK (base_amount_minor > 0),
    rate_bps bigint NOT NULL CHECK (rate_bps > 0 AND rate_bps <= 10000),
    reward_amount_minor bigint NOT NULL CHECK (reward_amount_minor >= 0),
    cancellation_minor bigint NOT NULL DEFAULT 0 CHECK (cancellation_minor >= 0),
    offset_minor bigint NOT NULL DEFAULT 0 CHECK (offset_minor >= 0),
    status text NOT NULL DEFAULT 'accrued'
        CHECK (status IN ('accrued', 'partially_cancelled', 'cancelled', 'paid')),
    route text NOT NULL CHECK (route IN ('wise', 'domestic_stripe')),
    closing_date date NOT NULL,
    pay_earliest date NOT NULL,
    pay_latest date NOT NULL CHECK (pay_latest >= pay_earliest),
    carried_over boolean NOT NULL DEFAULT false,
    completed_at timestamptz NOT NULL,
    remittance_id uuid,
    idempotency_key text NOT NULL UNIQUE,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (order_id, unit_id),
    CHECK (cancellation_minor <= reward_amount_minor)
);
CREATE INDEX coach_reward_records_coach_idx
    ON coach_reward_records (coach_id, base_currency, status, closing_date);
CREATE INDEX coach_reward_records_order_idx ON coach_reward_records (order_id);
ALTER TABLE coach_reward_records ENABLE ROW LEVEL SECURITY;

CREATE TABLE coach_remittances (
    id uuid PRIMARY KEY,
    coach_id uuid NOT NULL,
    currency text NOT NULL CHECK (currency IN ('JPY', 'USD', 'GBP')),
    amount_minor bigint NOT NULL CHECK (amount_minor > 0),
    route text NOT NULL CHECK (route IN ('wise', 'domestic_stripe')),
    status text NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'sent', 'failed')),
    idempotency_key text NOT NULL UNIQUE,
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    failure_reason text,
    external_reference text,
    sent_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (status <> 'sent' OR sent_at IS NOT NULL)
);
CREATE INDEX coach_remittances_coach_idx ON coach_remittances (coach_id, created_at DESC);
ALTER TABLE coach_remittances ENABLE ROW LEVEL SECURITY;

ALTER TABLE coach_reward_records
    ADD CONSTRAINT coach_reward_records_remittance_fk
    FOREIGN KEY (remittance_id) REFERENCES coach_remittances (id);

-- 就労地・税務身分・本人確認の記録の土台。初期値は未確定であり、
-- 確認結果を初期値で充足扱いにしない (B4)。入力は運営のみ。
CREATE TABLE coach_tax_records (
    coach_id uuid PRIMARY KEY,
    work_country text NOT NULL DEFAULT '' CHECK (work_country = '' OR work_country ~ '^[A-Z]{2}$'),
    work_state text NOT NULL DEFAULT '',
    work_city text NOT NULL DEFAULT '',
    tax_status text NOT NULL DEFAULT 'unconfirmed'
        CHECK (tax_status IN ('unconfirmed', 'us_person', 'foreign')),
    identity_verified_at timestamptz,
    confirmed_at timestamptz,
    updated_by uuid,
    updated_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE coach_tax_records ENABLE ROW LEVEL SECURITY;

-- プレミアム報酬率等の確定条件。未確定のコーチのプレミアム報酬は計算しない。
CREATE TABLE coach_premium_reward_terms (
    coach_id uuid PRIMARY KEY,
    rate_bps bigint NOT NULL DEFAULT 0 CHECK (rate_bps >= 0 AND rate_bps <= 10000),
    unit_allocation_fixed boolean NOT NULL DEFAULT false,
    expiry_fixed boolean NOT NULL DEFAULT false,
    refund_fixed boolean NOT NULL DEFAULT false,
    quality_cancel_fixed boolean NOT NULL DEFAULT false,
    confirmed_at timestamptz,
    updated_by uuid,
    updated_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE coach_premium_reward_terms ENABLE ROW LEVEL SECURITY;
