-- コーチ回答の文字数下限（本体 #1924）。既存依頼は版0のまま下限を掛けず、
-- 新規依頼の作成時に版1を記録して、デプロイ後の新規受付から適用する。
ALTER TABLE review_requests
    ADD COLUMN answer_min_length_version smallint NOT NULL DEFAULT 0
        CHECK (answer_min_length_version >= 0);

-- 英語の下限（改善点80 words・合計250 words）は現行の各300字上限では届かないため、
-- スタンダード4項目の上限を各1000字へ上げる。追加項目・見どころ・任意欄は300字のまま。
-- 制約は NOT VALID で追加し、検証は 000276 で行う（追加と検証を分ける決まり）。
ALTER TABLE review_responses
    DROP CONSTRAINT IF EXISTS review_responses_good_point_check,
    DROP CONSTRAINT IF EXISTS review_responses_drill_check,
    DROP CONSTRAINT IF EXISTS review_responses_hitokoto_length,
    ADD CONSTRAINT review_responses_good_point_length
        CHECK (good_point IS NULL OR char_length(good_point) BETWEEN 1 AND 1000) NOT VALID,
    ADD CONSTRAINT review_responses_drill_length
        CHECK (drill IS NULL OR char_length(drill) BETWEEN 1 AND 1000) NOT VALID,
    ADD CONSTRAINT review_responses_hitokoto_length
        CHECK (hitokoto IS NULL OR char_length(hitokoto) BETWEEN 1 AND 1000) NOT VALID;
