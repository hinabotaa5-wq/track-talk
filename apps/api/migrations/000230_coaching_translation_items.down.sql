-- 000230 の down。000182 の項目別テーブルを作り直す（項目行に入っている訳の値は戻せない）。
DROP TABLE coaching_translation_items;

CREATE TABLE review_translations (
    request_id uuid PRIMARY KEY REFERENCES review_requests(id) ON DELETE CASCADE,
    question_en text NOT NULL DEFAULT '',
    question_source_hash text,
    good_point_ja text NOT NULL DEFAULT '',
    fix_points_ja text[],
    drill_ja text NOT NULL DEFAULT '',
    response_source_hash text,
    info_request_ja text NOT NULL DEFAULT '',
    info_request_source_hash text,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    clarify_body_en text NOT NULL DEFAULT '',
    clarify_source_hash text,
    clarification_ja text NOT NULL DEFAULT '',
    clarification_source_hash text
);
ALTER TABLE review_translations ENABLE ROW LEVEL SECURITY;

CREATE TABLE consultation_translations (
    consultation_id uuid PRIMARY KEY REFERENCES coaching_consultations(id) ON DELETE CASCADE,
    question_en text NOT NULL DEFAULT '',
    question_source_hash text,
    answer_ja text NOT NULL DEFAULT '',
    answer_source_hash text,
    clarify_body_en text NOT NULL DEFAULT '',
    clarify_source_hash text,
    clarification_ja text NOT NULL DEFAULT '',
    clarification_source_hash text,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE consultation_translations ENABLE ROW LEVEL SECURITY;

CREATE TABLE coaching_message_translations (
    message_id uuid PRIMARY KEY REFERENCES coaching_messages(id) ON DELETE CASCADE,
    body_en text NOT NULL DEFAULT '',
    body_ja text NOT NULL DEFAULT '',
    menu_ja jsonb,
    source_hash text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE coaching_message_translations ENABLE ROW LEVEL SECURITY;
