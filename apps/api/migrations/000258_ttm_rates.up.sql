-- Issue #1754 §5-2: TTM（三菱UFJ銀行公表の仲値）の保存と適用公表日の記録。
-- 取得は運営者の手動 CSV 取込のみ（自動取得・課金 API は使わない）。
-- 表示用月次レート（000237、日銀）とは出典・用途を分離する。
CREATE TABLE ttm_rates (
    currency text NOT NULL CHECK (currency IN ('USD', 'GBP')),
    published_on date NOT NULL,
    rate_micros bigint NOT NULL CHECK (rate_micros > 1000000 AND rate_micros < 1000000000),
    source text NOT NULL CHECK (source = 'mufg'),
    imported_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (currency, published_on)
);

-- Internal data only: no anon/authenticated read or write policies.
ALTER TABLE ttm_rates ENABLE ROW LEVEL SECURITY;

-- イベントへ適用 TTM の公表日を残す。休日・公表なし日に直近公表日値を
-- 使った場合も、どの公表日の値か追跡できる。JPY イベントと既存行は NULL。
ALTER TABLE order_record_events
    ADD COLUMN ttm_published_on date
    CHECK (ttm_published_on IS NULL OR currency <> 'JPY');

-- 単位イベント（delivery / expiry）の再記録を冪等にする。
CREATE UNIQUE INDEX order_record_events_unit_idx
    ON order_record_events (order_id, kind, unit_index)
    WHERE unit_index IS NOT NULL;
