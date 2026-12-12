-- CM-09 (#1690), provisional number after CM-01/000237, CM-02/000238 and
-- CM-04/000239. Reconcile immediately before merge (merge order
-- CM-02 -> CM-04 -> CM-09 assumed).
-- Order-unit accounting records (§6.3): one capture row per order plus an
-- append-only event ledger. Amounts are integer minor units of the billing
-- currency. JPY amounts convert at the recognition-date TTM only; the
-- monthly pricing rate is rejected by the rate_source check.
-- Retention (§9): at least 6 years from the transaction; US tax records
-- 7 years from two months after the tax period end. retain_until carries
-- the later date, computed by the writer (orderrecord.RetentionUntil).

CREATE TABLE order_records (
    order_id text PRIMARY KEY,
    user_id uuid NOT NULL,
    coach_id uuid NOT NULL,
    product text NOT NULL CHECK (product IN ('standard', 'premium')),
    contracted_at timestamptz NOT NULL,
    declared_country text NOT NULL CHECK (declared_country ~ '^[A-Z]{2}$'),
    declared_state text CHECK (declared_state ~ '^[A-Z]{2}$'),
    currency text NOT NULL CHECK (currency IN ('JPY', 'USD', 'GBP')),
    price_minor bigint NOT NULL CHECK (price_minor > 0),
    coupon_minor bigint NOT NULL DEFAULT 0 CHECK (coupon_minor >= 0 AND coupon_minor <= price_minor),
    tax_rate_bps bigint NOT NULL DEFAULT 0 CHECK (tax_rate_bps BETWEEN 0 AND 10000),
    tax_minor bigint NOT NULL DEFAULT 0 CHECK (tax_minor >= 0),
    charged_minor bigint NOT NULL CHECK (charged_minor = price_minor - coupon_minor + tax_minor),
    coupon_id text,
    payment_id text,
    checkout_id text,
    status text NOT NULL DEFAULT 'contracted',
    retain_until date NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK (coupon_minor = 0 OR coupon_id IS NOT NULL)
);
CREATE INDEX order_records_user_idx ON order_records (user_id, contracted_at);
CREATE INDEX order_records_coach_idx ON order_records (coach_id, contracted_at);
CREATE INDEX order_records_payment_idx ON order_records (payment_id) WHERE payment_id IS NOT NULL;
ALTER TABLE order_records ENABLE ROW LEVEL SECURITY;

-- Premium units held as deferred revenue until delivery or expiry.
CREATE TABLE order_record_units (
    order_id text NOT NULL REFERENCES order_records(order_id) ON DELETE CASCADE,
    unit_index integer NOT NULL CHECK (unit_index >= 0),
    weight bigint NOT NULL CHECK (weight > 0),
    allocation_minor bigint NOT NULL CHECK (allocation_minor >= 0),
    status text NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'delivered', 'expired', 'refunded')),
    recognized_at timestamptz,
    PRIMARY KEY (order_id, unit_index)
);
ALTER TABLE order_record_units ENABLE ROW LEVEL SECURITY;

-- Append-only ledger: payment, delivery, expiry, refund, coupon return,
-- tax adjustment, coach reward (separate expense), Stripe fee, FX
-- difference and payout never net against each other.
CREATE TABLE order_record_events (
    id bigserial PRIMARY KEY,
    order_id text NOT NULL REFERENCES order_records(order_id) ON DELETE CASCADE,
    kind text NOT NULL CHECK (kind IN (
        'payment', 'delivery', 'expiry', 'refund', 'coupon_return',
        'tax_adjustment', 'coach_reward', 'stripe_fee', 'fx_difference',
        'payout')),
    unit_index integer,
    occurred_at timestamptz NOT NULL,
    currency text NOT NULL CHECK (currency IN ('JPY', 'USD', 'GBP')),
    amount_minor bigint NOT NULL CHECK (amount_minor >= 0),
    ttm_rate_micros bigint NOT NULL CHECK (ttm_rate_micros > 0),
    rate_source text NOT NULL CHECK (rate_source = 'ttm'),
    jpy_amount bigint NOT NULL CHECK (jpy_amount >= 0),
    stripe_object_id text,
    received_jpy bigint,
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK (currency <> 'JPY' OR ttm_rate_micros = 1000000),
    CHECK (kind NOT IN ('payment', 'refund') OR stripe_object_id IS NOT NULL)
);
CREATE INDEX order_record_events_order_idx ON order_record_events (order_id, occurred_at, id);
CREATE UNIQUE INDEX order_record_events_stripe_idx
    ON order_record_events (kind, stripe_object_id)
    WHERE stripe_object_id IS NOT NULL;
ALTER TABLE order_record_events ENABLE ROW LEVEL SECURITY;
