-- A06 (CM-05): クーポン永続化アダプタ。追加型 (expand) のみ。
-- 既存国内クーポン (coaching_coupons / coaching_grant_referral) は移行・読み替えせず
-- 従来経路のまま並走させる。ここは commerce/referral_coupon.go の判定スナップショットを
-- 保存する米国向け (将来の国内移行も共有) の台帳で、JPY と USD は currency で分離する。

-- 紹介帰属。新規アカウント1件につき1行 (referee が主キー)。90日窓の判定は commerce 側。
CREATE TABLE commerce_referral_attributions (
    referee_id uuid PRIMARY KEY,
    referrer_id uuid NOT NULL,
    registered_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK (referrer_id <> referee_id)
);
CREATE INDEX commerce_referral_attributions_referrer_idx
    ON commerce_referral_attributions (referrer_id, registered_at);
ALTER TABLE commerce_referral_attributions ENABLE ROW LEVEL SECURITY;

-- ペア。冪等キーは紹介者ID＋連番 (pair_key)。条件 (terms) は成立時点で固定する。
CREATE TABLE commerce_coupon_pairs (
    pair_key text PRIMARY KEY,
    referrer_id uuid NOT NULL,
    seq bigint NOT NULL CHECK (seq > 0),
    currency text NOT NULL CHECK (currency IN ('JPY', 'USD')),
    face_minor bigint NOT NULL CHECK (face_minor > 0),
    min_price_minor bigint NOT NULL CHECK (min_price_minor > 0),
    expiry_months integer NOT NULL CHECK (expiry_months > 0),
    active boolean NOT NULL DEFAULT false,
    dissolved boolean NOT NULL DEFAULT false,
    formed_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (referrer_id, seq),
    CHECK (NOT (active AND dissolved))
);
CREATE INDEX commerce_coupon_pairs_referrer_idx
    ON commerce_coupon_pairs (referrer_id, seq);
ALTER TABLE commerce_coupon_pairs ENABLE ROW LEVEL SECURITY;

-- カウント対象購入。注文IDで一意 (再送で二重カウントしない)。
-- status: unpaired (繰越し中) / paired / dissolved (ペア解消で外れた) / aged_out (12か月超過)。
CREATE TABLE commerce_referral_counts (
    count_id text PRIMARY KEY,
    order_id text NOT NULL UNIQUE,
    referrer_id uuid NOT NULL,
    referee_id uuid NOT NULL,
    purchased_at timestamptz NOT NULL,
    coupon_used boolean NOT NULL DEFAULT false,
    status text NOT NULL DEFAULT 'unpaired' CHECK (status IN (
        'unpaired', 'paired', 'dissolved', 'aged_out')),
    pair_key text REFERENCES commerce_coupon_pairs (pair_key) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (referrer_id <> referee_id),
    CHECK ((status = 'paired') = (pair_key IS NOT NULL))
);
CREATE INDEX commerce_referral_counts_referrer_idx
    ON commerce_referral_counts (referrer_id, status, purchased_at);
ALTER TABLE commerce_referral_counts ENABLE ROW LEVEL SECURITY;

-- クーポン本体。残高は最小単位の整数。仮確保中は確保額が残高から引かれている
-- (commerce.Coupon のスナップショットそのまま)。
CREATE TABLE commerce_coupons (
    coupon_id text PRIMARY KEY,
    owner_id uuid NOT NULL,
    pair_key text REFERENCES commerce_coupon_pairs (pair_key) ON DELETE CASCADE,
    currency text NOT NULL CHECK (currency IN ('JPY', 'USD')),
    face_minor bigint NOT NULL CHECK (face_minor > 0),
    min_price_minor bigint NOT NULL CHECK (min_price_minor > 0),
    expiry_months integer NOT NULL CHECK (expiry_months > 0),
    balance_minor bigint NOT NULL CHECK (balance_minor >= 0),
    status text NOT NULL CHECK (status IN (
        'pending', 'available', 'reserved', 'used', 'expired', 'canceled')),
    issued_at timestamptz NOT NULL,
    available_at timestamptz,
    expires_at timestamptz,
    reservation_id text,
    reserved_order_id text,
    reserved_minor bigint NOT NULL DEFAULT 0 CHECK (reserved_minor >= 0),
    reservation_ends_at timestamptz,
    expiry_suspended boolean NOT NULL DEFAULT false,
    reminded_30d_at timestamptz,
    reminded_7d_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (balance_minor + reserved_minor <= face_minor),
    -- used は冪等再送判定のため直前の reservation_id を保持する (commerce.Commit)。
    CHECK (status <> 'reserved' OR reservation_id IS NOT NULL),
    CHECK (status <> 'pending' OR expires_at IS NULL)
);
CREATE INDEX commerce_coupons_owner_idx
    ON commerce_coupons (owner_id, currency, status, expires_at);
CREATE INDEX commerce_coupons_expiry_idx
    ON commerce_coupons (status, expires_at) WHERE status IN ('available', 'reserved');
ALTER TABLE commerce_coupons ENABLE ROW LEVEL SECURITY;

-- 居住国変更による時計停止区間。開いた区間はクーポンごとに最大1つ。
CREATE TABLE commerce_coupon_clock_stops (
    stop_id text PRIMARY KEY,
    coupon_id text NOT NULL REFERENCES commerce_coupons (coupon_id) ON DELETE CASCADE,
    started_at timestamptz NOT NULL,
    ended_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK (ended_at IS NULL OR ended_at >= started_at)
);
CREATE UNIQUE INDEX commerce_coupon_clock_stops_open_idx
    ON commerce_coupon_clock_stops (coupon_id) WHERE ended_at IS NULL;
CREATE INDEX commerce_coupon_clock_stops_coupon_idx
    ON commerce_coupon_clock_stops (coupon_id, started_at);
ALTER TABLE commerce_coupon_clock_stops ENABLE ROW LEVEL SECURITY;

-- 追記のみの残高イベント。冪等キーは全体で一意。再送は同じ記録として扱い、
-- 同じキーで違う内容は競合として拒否する。
CREATE TABLE commerce_coupon_events (
    event_id text PRIMARY KEY,
    idempotency_key text NOT NULL UNIQUE,
    coupon_id text NOT NULL REFERENCES commerce_coupons (coupon_id) ON DELETE CASCADE,
    kind text NOT NULL CHECK (kind IN (
        'issued', 'activated', 'reserved', 'committed', 'released',
        'expired', 'canceled', 'restored', 'clock_stop_started', 'clock_stop_ended')),
    amount_minor bigint NOT NULL DEFAULT 0,
    order_id text,
    occurred_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX commerce_coupon_events_coupon_idx
    ON commerce_coupon_events (coupon_id, occurred_at);
ALTER TABLE commerce_coupon_events ENABLE ROW LEVEL SECURITY;
