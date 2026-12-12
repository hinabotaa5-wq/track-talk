-- 居住国・州収集と年齢ゲート（US-01 #1695）。
-- 申告居住地は日本か米国50州＋ワシントンDCだけを持つ。準州・対象外は
-- 行を作らず、登録・購入の時点で止める。生年月日の実値は持たない
-- （年齢判定記録は age_assessments が正本）。
-- 既存ユーザーは日本人のみ対象だった時期の登録なので、日本申告として移行する。
-- 新規ユーザーは申告するまで行を持たない。
-- 居住国・州の変更で再判定が完了するまでは reassessment_pending を立て、
-- 購入資格を停止する。旧州資格で購入を続けられないようにするため。

CREATE TABLE profile_residences (
    user_id uuid PRIMARY KEY,
    country text NOT NULL CHECK (country IN ('JP', 'US')),
    state text CHECK (
        (country = 'JP' AND state IS NULL)
        OR (country = 'US' AND state IN (
            'AL','AK','AZ','AR','CA','CO','CT','DE','DC','FL',
            'GA','HI','ID','IL','IN','IA','KS','KY','LA','ME',
            'MD','MA','MI','MN','MS','MO','MT','NE','NV','NH',
            'NJ','NM','NY','NC','ND','OH','OK','OR','PA','RI',
            'SC','SD','TN','TX','UT','VT','VA','WA','WV','WI',
            'WY'
        ))
    ),
    reassessment_pending boolean NOT NULL DEFAULT false,
    declared_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE profile_residences ENABLE ROW LEVEL SECURITY;

INSERT INTO profile_residences (user_id, country)
SELECT id, 'JP' FROM profiles
ON CONFLICT (user_id) DO NOTHING;
