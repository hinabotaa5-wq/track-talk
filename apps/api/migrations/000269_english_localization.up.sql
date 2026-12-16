-- 英語化 R-11/R-07: お知らせの英語見出し・本文と、国際大会の英語名・英語開催地。
-- どちらも任意（NULL 可）。英語欄が空のお知らせは従来どおり日本語で届く。
-- デプロイ順序: db-migrate ジョブを先に実行してから API をデプロイする。
ALTER TABLE announcements
    ADD COLUMN title_en text CHECK (title_en IS NULL OR char_length(title_en) BETWEEN 1 AND 80),
    ADD COLUMN body_en text CHECK (body_en IS NULL OR char_length(body_en) BETWEEN 1 AND 400);

ALTER TABLE competitions
    ADD COLUMN name_en text NOT NULL DEFAULT '',
    ADD COLUMN location_en text NOT NULL DEFAULT '';

-- 英語化 R-13: 対面・通話の状態文（supportAudit）もシステムメッセージとして
-- 残すため、system_kind の許可値に 'support_status' を足す（000178 の制約は
-- 不在日の3値のみで、このままでは候補登録の INSERT が制約違反で落ちる）。
ALTER TABLE coaching_messages
    DROP CONSTRAINT coaching_messages_system_kind_check;
ALTER TABLE coaching_messages
    ADD CONSTRAINT coaching_messages_system_kind_check
    CHECK (system_kind IN ('absence_declared', 'absence_agreed', 'absence_closed', 'support_status')) NOT VALID;
