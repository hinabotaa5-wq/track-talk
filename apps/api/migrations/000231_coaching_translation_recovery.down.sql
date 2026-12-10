-- 000231 の down。生成中の項目は失敗として戻す（訳そのものは残る）。
UPDATE coaching_translation_items SET state = 'failed' WHERE state = 'generating';
ALTER TABLE coaching_translation_items
    DROP CONSTRAINT coaching_translation_items_state_check,
    ADD CONSTRAINT coaching_translation_items_state_check
        CHECK (state IN ('done', 'failed')),
    DROP COLUMN attempt_count,
    DROP COLUMN failed_at,
    DROP COLUMN next_retry_at,
    DROP COLUMN claim_token,
    DROP COLUMN claim_expires_at,
    DROP COLUMN failure_kind;

DROP INDEX coaching_translation_attempts_purpose_idx;
ALTER TABLE coaching_translation_attempts
    DROP COLUMN purpose,
    DROP COLUMN pair_key;
