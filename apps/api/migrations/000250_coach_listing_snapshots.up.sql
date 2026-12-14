-- A15 (CM-10): coachonboarding 配線。追加型 (expand) のみ。
-- capacity_limit は単発の同時対応上限。NULL は未設定で、満杯にはならない
-- (coachonboarding.CapacityFull の規則)。既存の daily_cap (1日の割当上限) とは別物。
ALTER TABLE coach_profiles
    ADD COLUMN capacity_limit integer CHECK (capacity_limit IS NULL OR capacity_limit > 0);

-- JST 0:00 の掲載スナップショット。その日のメンバーと並びを固定し、
-- 日中の資格喪失は購入可否側 (A02/A18) で即時反映する。表示順・容量表示専用で、
-- この表の存在が購入可能を意味しない (米国購入スイッチと A18 判定が正本)。
CREATE TABLE coach_listing_snapshots (
    snapshot_date date NOT NULL,
    country text NOT NULL CHECK (country IN ('JP', 'US')),
    coach_id uuid NOT NULL REFERENCES coach_profiles (profile_id) ON DELETE CASCADE,
    position integer NOT NULL CHECK (position > 0),
    sellable boolean NOT NULL,
    capacity_full boolean NOT NULL,
    active_singles integer NOT NULL CHECK (active_singles >= 0),
    capacity_limit integer CHECK (capacity_limit IS NULL OR capacity_limit > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (snapshot_date, country, coach_id),
    UNIQUE (snapshot_date, country, position)
);
CREATE INDEX coach_listing_snapshots_date_idx
    ON coach_listing_snapshots (country, snapshot_date DESC, position);
ALTER TABLE coach_listing_snapshots ENABLE ROW LEVEL SECURITY;
