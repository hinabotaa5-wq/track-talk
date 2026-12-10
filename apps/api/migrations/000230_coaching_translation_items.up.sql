-- 項目単位の翻訳と状態管理（本体 #1565）。
-- 翻訳を「対象レコード（種類＋ID）＋欄名」の安定キーごとの行に分け、各行に
-- 訳文・対象原文のハッシュ・状態（done／failed）・訳の版（translation_version）を持たせる。
-- 原文が空の項目は行を作らない。原文が変われば source_hash が変わり、その項目だけを作り直す。
-- 既存の空訳（連絡先らしさの誤検出などで空になったもの）は状態を持たないので写さない。
-- translation_version はプロンプト・用語集・モデルの版を表す。本変更では上げない（既存訳を無効化しない）。
CREATE TABLE coaching_translation_items (
    ref_type text NOT NULL,
    ref_id uuid NOT NULL,
    item_key text NOT NULL,
    source_hash text NOT NULL,
    translation text,
    state text NOT NULL CHECK (state IN ('done', 'failed')),
    translation_version integer NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (ref_type, ref_id, item_key)
);
ALTER TABLE coaching_translation_items ENABLE ROW LEVEL SECURITY;
CREATE INDEX coaching_translation_items_ref_idx ON coaching_translation_items (ref_type, ref_id);

-- 既存訳の移行（項目行へ分解）。項目ごとの source_hash がある行だけを写し、空訳は写さない。
INSERT INTO coaching_translation_items (ref_type, ref_id, item_key, source_hash, translation, state, translation_version)
SELECT 'review', request_id, 'question', question_source_hash, question_en, 'done', 1
FROM review_translations
WHERE question_source_hash IS NOT NULL AND btrim(question_en) <> ''
UNION ALL
SELECT 'review', request_id, 'info_request', info_request_source_hash, info_request_ja, 'done', 1
FROM review_translations
WHERE info_request_source_hash IS NOT NULL AND btrim(info_request_ja) <> ''
UNION ALL
SELECT 'review', request_id, 'clarify_body', clarify_source_hash, clarify_body_en, 'done', 1
FROM review_translations
WHERE clarify_source_hash IS NOT NULL AND btrim(clarify_body_en) <> ''
UNION ALL
SELECT 'review', request_id, 'clarification', clarification_source_hash, clarification_ja, 'done', 1
FROM review_translations
WHERE clarification_source_hash IS NOT NULL AND btrim(clarification_ja) <> ''
UNION ALL
SELECT 'consultation', consultation_id, 'question', question_source_hash, question_en, 'done', 1
FROM consultation_translations
WHERE question_source_hash IS NOT NULL AND btrim(question_en) <> ''
UNION ALL
SELECT 'consultation', consultation_id, 'answer', answer_source_hash, answer_ja, 'done', 1
FROM consultation_translations
WHERE answer_source_hash IS NOT NULL AND btrim(answer_ja) <> ''
UNION ALL
SELECT 'consultation', consultation_id, 'clarify_body', clarify_source_hash, clarify_body_en, 'done', 1
FROM consultation_translations
WHERE clarify_source_hash IS NOT NULL AND btrim(clarify_body_en) <> ''
UNION ALL
SELECT 'consultation', consultation_id, 'clarification', clarification_source_hash, clarification_ja, 'done', 1
FROM consultation_translations
WHERE clarification_source_hash IS NOT NULL AND btrim(clarification_ja) <> '';

-- 回答3点（good_point／fix_points／drill）とやりとり欄（本文・メニュー）は、
-- 訳の単位と source_hash の持ち方が変わるため写さず、backfill で項目ごとに作り直す。

DROP TABLE review_translations;
DROP TABLE consultation_translations;
DROP TABLE coaching_message_translations;
