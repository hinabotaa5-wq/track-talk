-- A05 (CM-00/CM-03): commerce 状態機械の永続化アダプタ。
-- 追加型 (expand) のみ。既存 JP 注文 (review_requests 等) は移行・読み替えせず、
-- 従来テーブルと従来遷移のまま並走させる。米国向け注文は A08 以降がここへ作る。
-- is_test は必須の明示分類。未分類 (NULL) を許さず、集計は is_test=false のみを数える。

CREATE TABLE commerce_orders (
    order_id text PRIMARY KEY,
    user_id uuid NOT NULL,
    coach_id uuid NOT NULL,
    product text NOT NULL CHECK (product IN ('standard', 'premium')),
    state text NOT NULL CHECK (state IN (
        'undeclared', 'in_progress', 'terminal',
        'canceled_awaiting_refund', 'canceled_refunded')),
    is_test boolean NOT NULL,
    paid_at timestamptz,
    declared_at timestamptz,
    provision_completed_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX commerce_orders_coach_idx ON commerce_orders (coach_id, state) WHERE NOT is_test;
CREATE INDEX commerce_orders_user_idx ON commerce_orders (user_id, created_at);
ALTER TABLE commerce_orders ENABLE ROW LEVEL SECURITY;

CREATE TABLE commerce_units (
    unit_id text PRIMARY KEY,
    order_id text NOT NULL REFERENCES commerce_orders (order_id) ON DELETE CASCADE,
    kind text NOT NULL CHECK (kind IN ('single', 'group', 'summary')),
    state text NOT NULL CHECK (state IN (
        'unconfirmed', 'awaiting_answer', 'answer_started', 'provided',
        'quality_review', 'refund_approved_awaiting_execution', 'expired',
        'canceled_before_start', 'unfulfilled_awaiting_refund', 'refunded')),
    terminal boolean NOT NULL DEFAULT false,
    fulfillment_state text NOT NULL DEFAULT 'pending' CHECK (fulfillment_state IN (
        'pending', 'provided', 'failed', 'expired', 'canceled')),
    quality_state text NOT NULL DEFAULT 'none' CHECK (quality_state IN (
        'none', 'claimed', 'upheld', 'rejected')),
    refund_state text NOT NULL DEFAULT 'none' CHECK (refund_state IN (
        'none', 'approved_awaiting_execution', 'refunded')),
    reward_state text NOT NULL DEFAULT 'none' CHECK (reward_state IN (
        'none', 'accrued', 'reversed')),
    quarantine_state text NOT NULL DEFAULT 'none' CHECK (quarantine_state IN (
        'none', 'quarantined', 'released')),
    submitted_at timestamptz,
    answer_started_at timestamptz,
    provided_at timestamptz,
    quality_deadline timestamptz,
    finalized_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX commerce_units_order_idx ON commerce_units (order_id);
CREATE INDEX commerce_units_state_idx ON commerce_units (state, submitted_at);
ALTER TABLE commerce_units ENABLE ROW LEVEL SECURITY;

-- 追記のみの遷移記録。冪等キーは全体で一意。再送は同じ記録として扱い、
-- 同じキーで違う遷移は競合として拒否する。訂正は削除せず逆記録を追記する。
CREATE TABLE commerce_unit_transitions (
    record_id text PRIMARY KEY,
    idempotency_key text NOT NULL UNIQUE,
    order_id text NOT NULL REFERENCES commerce_orders (order_id) ON DELETE CASCADE,
    unit_id text NOT NULL REFERENCES commerce_units (unit_id) ON DELETE CASCADE,
    from_state text NOT NULL,
    to_state text NOT NULL,
    terminal_before boolean NOT NULL,
    reason_code text NOT NULL,
    actor_kind text NOT NULL CHECK (actor_kind IN ('user', 'coach', 'operator', 'system')),
    actor_id text NOT NULL,
    refund_id text,
    coupon_id text,
    tax_adjustment_id text,
    reverses_event_id text,
    occurred_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX commerce_unit_transitions_unit_idx ON commerce_unit_transitions (unit_id, occurred_at);
ALTER TABLE commerce_unit_transitions ENABLE ROW LEVEL SECURITY;

CREATE TABLE commerce_order_transitions (
    record_id text PRIMARY KEY,
    idempotency_key text NOT NULL UNIQUE,
    order_id text NOT NULL REFERENCES commerce_orders (order_id) ON DELETE CASCADE,
    from_state text NOT NULL,
    to_state text NOT NULL,
    reason_code text NOT NULL,
    actor_kind text NOT NULL CHECK (actor_kind IN ('user', 'coach', 'operator', 'system')),
    actor_id text NOT NULL,
    occurred_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX commerce_order_transitions_order_idx ON commerce_order_transitions (order_id, occurred_at);
ALTER TABLE commerce_order_transitions ENABLE ROW LEVEL SECURITY;

-- 運営側停止区間 (pause)。利用者の遅れは入れない。期限計算は区間の和集合を除く。
CREATE TABLE commerce_pause_events (
    record_id text PRIMARY KEY,
    idempotency_key text NOT NULL UNIQUE,
    interval_id text NOT NULL,
    order_id text NOT NULL REFERENCES commerce_orders (order_id) ON DELETE CASCADE,
    unit_id text REFERENCES commerce_units (unit_id) ON DELETE CASCADE,
    reason text NOT NULL CHECK (reason IN (
        'capacity_full', 'platform_incident', 'translation_incident',
        'health_masking', 'tier1_stop')),
    action text NOT NULL CHECK (action IN ('start', 'end')),
    effective_at timestamptz NOT NULL,
    evidence_id text,
    user_notified_at timestamptz,
    prevents_submission boolean NOT NULL DEFAULT false,
    actor_kind text NOT NULL CHECK (actor_kind IN ('user', 'coach', 'operator', 'system')),
    actor_id text NOT NULL,
    reason_code text NOT NULL,
    occurred_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (interval_id, action)
);
CREATE INDEX commerce_pause_events_order_idx ON commerce_pause_events (order_id, occurred_at);
ALTER TABLE commerce_pause_events ENABLE ROW LEVEL SECURITY;

-- 容量の仮確保 (30分)。競合はコーチ単位の advisory lock 下で判定してから入れる。
-- 失効した仮確保は容量に戻る。テスト注文の仮確保は容量集計に入れない。
CREATE TABLE commerce_capacity_reservations (
    reservation_id text PRIMARY KEY,
    idempotency_key text NOT NULL UNIQUE,
    coach_id uuid NOT NULL,
    user_id uuid NOT NULL,
    order_id text REFERENCES commerce_orders (order_id) ON DELETE CASCADE,
    is_test boolean NOT NULL,
    premium_sale boolean NOT NULL DEFAULT false,
    summary boolean NOT NULL DEFAULT false,
    status text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'consumed', 'released', 'expired')),
    reserved_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (expires_at > reserved_at)
);
CREATE INDEX commerce_capacity_reservations_coach_idx
    ON commerce_capacity_reservations (coach_id, status, expires_at) WHERE NOT is_test;
ALTER TABLE commerce_capacity_reservations ENABLE ROW LEVEL SECURITY;
