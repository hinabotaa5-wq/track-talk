-- A14 (CM-08): 健康情報フィルタの審査キュー永続化。
-- 検知した原文は保存しない。マスキング後テキスト・レベル・件数だけを残す。
-- 語彙・閾値は既存 commerce/health の判定そのままで、ここでは発明しない (B10)。
-- author_id は profiles への外部キーで、退会 (プロフィール削除) で審査行も
-- 一緒に消える (削除伝播)。審査判断は運営のみ。

CREATE TABLE health_review_items (
    id uuid PRIMARY KEY,
    source_kind text NOT NULL CHECK (source_kind IN (
        'review_request', 'coaching_message', 'us_checkout', 'clarification')),
    source_id text NOT NULL,
    order_id text,
    author_id uuid NOT NULL REFERENCES profiles (id) ON DELETE CASCADE,
    level text NOT NULL CHECK (level IN ('red', 'yellow')),
    red_count integer NOT NULL DEFAULT 0 CHECK (red_count >= 0),
    yellow_count integer NOT NULL DEFAULT 0 CHECK (yellow_count >= 0),
    masked_text text NOT NULL,
    status text NOT NULL DEFAULT 'quarantined' CHECK (status IN (
        'quarantined', 'released_masked', 'released_as_is', 'stop_and_refund', 'deleted')),
    refund_state text NOT NULL DEFAULT 'none'
        CHECK (refund_state IN ('none', 'requested')),
    uploaded_at timestamptz NOT NULL DEFAULT now(),
    review_deadline_at timestamptz NOT NULL,
    decided_by uuid,
    decided_at timestamptz,
    decision text CHECK (decision IN ('release_masked', 'release_as_is', 'stop_and_refund')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (source_kind, source_id),
    CHECK (level <> 'red' OR red_count > 0),
    CHECK (status = 'quarantined' OR decided_at IS NOT NULL OR status = 'deleted')
);
CREATE INDEX health_review_items_queue_idx
    ON health_review_items (status, level, uploaded_at);
CREATE INDEX health_review_items_author_idx ON health_review_items (author_id);
ALTER TABLE health_review_items ENABLE ROW LEVEL SECURITY;
