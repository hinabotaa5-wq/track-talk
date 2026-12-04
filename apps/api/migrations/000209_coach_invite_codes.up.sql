CREATE TABLE coach_invite_codes (
    code text PRIMARY KEY CHECK (code ~ '^[A-Z0-9]{8}$'),
    label text NOT NULL DEFAULT '' CHECK (char_length(label) <= 80),
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 80),
    events text[] NOT NULL CHECK (cardinality(events) BETWEEN 1 AND 21),
    best_record text NOT NULL CHECK (char_length(best_record) BETWEEN 1 AND 200),
    achievements text NOT NULL CHECK (char_length(achievements) BETWEEN 1 AND 500),
    years smallint NOT NULL DEFAULT 0 CHECK (years BETWEEN 0 AND 60),
    sns_urls text[] NOT NULL DEFAULT '{}' CHECK (cardinality(sns_urls) <= 3),
    hitokoto text NOT NULL DEFAULT '' CHECK (char_length(hitokoto) <= 100),
    photo_public_id text NOT NULL,
    country_code text NOT NULL DEFAULT 'JP' CHECK (country_code ~ '^[A-Z]{2}$'),
    desired_standard_price_yen integer CHECK (desired_standard_price_yen IS NULL OR desired_standard_price_yen >= 500),
    desired_premium_price_yen integer CHECK (desired_premium_price_yen IS NULL OR desired_premium_price_yen >= 500),
    created_by uuid REFERENCES profiles(id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    used_by uuid REFERENCES profiles(id) ON DELETE SET NULL,
    used_at timestamptz,
    CHECK (used_by IS NULL OR used_at IS NOT NULL)
);

ALTER TABLE coach_invite_codes ENABLE ROW LEVEL SECURITY;
