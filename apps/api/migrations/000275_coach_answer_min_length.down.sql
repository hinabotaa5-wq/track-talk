-- 1000字を超える回答が既にある場合は、300字上限へ戻す制約追加が失敗する。
ALTER TABLE review_responses
    DROP CONSTRAINT IF EXISTS review_responses_good_point_length,
    DROP CONSTRAINT IF EXISTS review_responses_drill_length,
    DROP CONSTRAINT IF EXISTS review_responses_hitokoto_length,
    ADD CONSTRAINT review_responses_good_point_check
        CHECK (good_point IS NULL OR char_length(good_point) BETWEEN 1 AND 300),
    ADD CONSTRAINT review_responses_drill_check
        CHECK (drill IS NULL OR char_length(drill) BETWEEN 1 AND 300),
    ADD CONSTRAINT review_responses_hitokoto_length
        CHECK (hitokoto IS NULL OR char_length(hitokoto) BETWEEN 1 AND 300);

ALTER TABLE review_requests
    DROP COLUMN answer_min_length_version;
