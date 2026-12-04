-- 000209 を戻す。旧制約に合わせるため、理由なしの確認質問は理由 other に、300字を超える補足は先頭300字に寄せてから制約を戻す。
ALTER TABLE review_translations
    DROP COLUMN IF EXISTS clarification_source_hash,
    DROP COLUMN IF EXISTS clarification_ja,
    DROP COLUMN IF EXISTS clarify_source_hash,
    DROP COLUMN IF EXISTS clarify_body_en;

UPDATE review_responses SET clarify_reason = 'other' WHERE clarify_requested_at IS NOT NULL AND clarify_reason IS NULL;
UPDATE review_responses SET clarification = left(clarification, 300) WHERE char_length(clarification) > 300;

ALTER TABLE review_responses DROP CONSTRAINT IF EXISTS review_responses_clarification_length;
ALTER TABLE review_responses
    ADD CONSTRAINT review_responses_clarification_check CHECK (clarification IS NULL OR char_length(clarification) BETWEEN 1 AND 300);

ALTER TABLE review_responses DROP CONSTRAINT IF EXISTS review_responses_clarify_reason_requested;
ALTER TABLE review_responses
    ADD CONSTRAINT review_responses_check CHECK ((clarify_reason IS NULL) = (clarify_requested_at IS NULL));
