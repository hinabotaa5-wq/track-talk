-- 返却後に1回だけ無料で質問できる「確認質問」の復活（本体 #1181、運営者決定 2026-12-04。2026-11-13 の廃止決定を置き換える）。
-- 新しい確認質問は自由記述だけで、理由（term／drill／fix／other）は送らない。コーチの補足は1000字まで。
-- 000052 の制約は「理由が必ずある」「補足は300字まで」の旧形を前提にしていたため、次の2つだけを緩める。
--   1. 理由と依頼時刻の対応（理由 NULL ⇔ 依頼時刻 NULL）を「理由があるなら依頼時刻もある」に。
--      理由の選択肢の制約（review_responses_clarify_reason_check）はそのまま残し、過去の理由付きのデータも従来どおり読める。
--   2. 補足の長さを 1〜300 字から 1〜1000 字に。
-- 質問本文の上限（2000字、000095）は DB では据え置き、500字は API で検証する（感想の上限と同値）。
ALTER TABLE review_responses DROP CONSTRAINT review_responses_check;
ALTER TABLE review_responses
    ADD CONSTRAINT review_responses_clarify_reason_requested CHECK (clarify_reason IS NULL OR clarify_requested_at IS NOT NULL);

ALTER TABLE review_responses DROP CONSTRAINT review_responses_clarification_check;
ALTER TABLE review_responses
    ADD CONSTRAINT review_responses_clarification_length CHECK (clarification IS NULL OR char_length(clarification) BETWEEN 1 AND 1000);

-- 海外コーチの依頼の確認質問（選手→英訳）と補足（コーチ→和訳）の訳を置く列。継続プランの consultation_translations と同じ形。
ALTER TABLE review_translations
    ADD COLUMN clarify_body_en text NOT NULL DEFAULT '',
    ADD COLUMN clarify_source_hash text,
    ADD COLUMN clarification_ja text NOT NULL DEFAULT '',
    ADD COLUMN clarification_source_hash text;
