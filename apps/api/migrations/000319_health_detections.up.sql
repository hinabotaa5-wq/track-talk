-- 健康情報検知に当たった申込み・回答の記録（管理画面の一覧と運営への通知用）。
-- 本文は複製しない。どの依頼のどの欄が当たったかと、件数・レベルだけを残す。
-- 本文は管理画面の詳細で、元の保存先（review_requests・review_responses ほか）から読む。
-- 表示停止は自動で行わない（運営が一覧から依頼IDを選んで既存の表示停止を使う）。
CREATE TABLE health_detections (
    id uuid PRIMARY KEY,
    request_id uuid NOT NULL REFERENCES review_requests(id) ON DELETE CASCADE,
    kind text NOT NULL CHECK (kind IN ('application', 'answer')),
    source text NOT NULL CHECK (source IN ('resubmission', 'info_request', 'standard_response', 'premium_response', 'clarification')),
    fields text[] NOT NULL DEFAULT '{}',
    level text NOT NULL CHECK (level IN ('red', 'yellow')),
    red_count integer NOT NULL DEFAULT 0,
    yellow_count integer NOT NULL DEFAULT 0,
    detected_at timestamptz NOT NULL DEFAULT now(),
    checked_at timestamptz,
    checked_by uuid REFERENCES profiles(id) ON DELETE SET NULL,
    UNIQUE (request_id, source)
);

CREATE INDEX health_detections_unchecked_idx ON health_detections (detected_at DESC) WHERE checked_at IS NULL;
CREATE INDEX health_detections_detected_idx ON health_detections (detected_at DESC);

ALTER TABLE health_detections ENABLE ROW LEVEL SECURITY;
