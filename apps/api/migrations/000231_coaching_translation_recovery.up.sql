-- 翻訳失敗の自動復旧・表示状態・競合対策（本体 #1567）。
-- 項目行に生成状態（generating を追加）・試行回数・失敗時刻・次回再試行可能時刻・
-- 生成権トークンとその有効期限・失敗の種類を持たせる。
-- 既存の done／failed 行はそのまま使える（試行回数は 0 から数える）。
ALTER TABLE coaching_translation_items
    DROP CONSTRAINT coaching_translation_items_state_check,
    ADD CONSTRAINT coaching_translation_items_state_check
        CHECK (state IN ('done', 'failed', 'generating')),
    ADD COLUMN attempt_count integer NOT NULL DEFAULT 0,
    ADD COLUMN failed_at timestamptz,
    ADD COLUMN next_retry_at timestamptz,
    ADD COLUMN claim_token uuid,
    ADD COLUMN claim_expires_at timestamptz,
    ADD COLUMN failure_kind text;

-- 予算を用途別（優先＝添削回答・相談文／追加質問／やりとり欄／backfill）に分けて数える。
-- pair_key はやりとり欄のペア単位上限のためだけに使う（選手×コーチの組。文面は持たない）。
ALTER TABLE coaching_translation_attempts
    ADD COLUMN purpose text NOT NULL DEFAULT '',
    ADD COLUMN pair_key text;
CREATE INDEX coaching_translation_attempts_purpose_idx
    ON coaching_translation_attempts (purpose, attempted_at);
