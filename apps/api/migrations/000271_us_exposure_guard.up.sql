-- 米国露出上限（10件/168時間）・自動遮断・コスト記録（本体 #1903）。
-- 状態行は初期値で1行だけ入れる。露出期間の起点（started_at）が
-- NULL の間はカウンタは数えず止めない（ON前）。遮断は既定OFF。
CREATE TABLE us_exposure_state (
    id integer PRIMARY KEY CHECK (id = 1),
    started_at timestamptz,
    limit_count integer NOT NULL DEFAULT 10 CHECK (limit_count > 0),
    warned_at timestamptz,
    updated_by text NOT NULL DEFAULT '',
    updated_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE us_exposure_state ENABLE ROW LEVEL SECURITY;
INSERT INTO us_exposure_state (id) VALUES (1);

CREATE TABLE us_exposure_intents (
    order_id text PRIMARY KEY,
    counted_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE us_exposure_intents ENABLE ROW LEVEL SECURITY;

CREATE TABLE us_auto_cutoff_state (
    id integer PRIMARY KEY CHECK (id = 1),
    active boolean NOT NULL DEFAULT false,
    trigger_kind text NOT NULL DEFAULT '',
    reason text NOT NULL DEFAULT '',
    activated_at timestamptz,
    updated_by text NOT NULL DEFAULT '',
    updated_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE us_auto_cutoff_state ENABLE ROW LEVEL SECURITY;
INSERT INTO us_auto_cutoff_state (id) VALUES (1);

CREATE TABLE cost_events (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    kind text NOT NULL CHECK (kind IN ('translation', 'mail', 'storage')),
    amount_yen numeric(12,4) NOT NULL CHECK (amount_yen >= 0),
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX cost_events_created_at_idx ON cost_events (created_at);
ALTER TABLE cost_events ENABLE ROW LEVEL SECURITY;
