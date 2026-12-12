-- 同意ログの汎用化と年齢判定記録の分離（CM-04 #1685）。
-- consent_logs は区別・版・言語・日時・申告値・判定結果・注文IDを1行で残す汎用ログ。
-- 既存 document_consents は文書同意ゲート用に残し、過去行をここへ写す。
-- age_assessments は年齢判定だけを分離して残す。生年月日の実値は列自体を持たない。
-- 基準未満で止めた場合はアカウントを作らないため user_id は NULL になり得る。
-- メールアドレスも残さない。再入力制限の識別子は HMAC ハッシュだけを残し、
-- 24時間で削除する（DeleteExpiredAgeAssessmentIdentifiers）。

CREATE TABLE consent_logs (
    id bigserial PRIMARY KEY,
    user_id uuid NOT NULL,
    kind text NOT NULL CHECK (kind ~ '^[a-z][a-z0-9_]{0,63}$'),
    version text NOT NULL,
    language text CHECK (language IN ('ja', 'en')),
    declared_value jsonb,
    judgment_result text CHECK (judgment_result IN ('consented', 'adult', 'underage')),
    order_id text,
    consented_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX consent_logs_user_id_idx ON consent_logs (user_id, consented_at);
CREATE INDEX consent_logs_user_kind_idx ON consent_logs (user_id, kind, consented_at);
ALTER TABLE consent_logs ENABLE ROW LEVEL SECURITY;

INSERT INTO consent_logs (user_id, kind, version, judgment_result, consented_at)
SELECT user_id, document, version, 'consented', consented_at FROM document_consents;

CREATE TABLE age_assessments (
    id bigserial PRIMARY KEY,
    user_id uuid,
    declared_country text NOT NULL CHECK (declared_country ~ '^[A-Z]{2}$'),
    declared_state text CHECK (declared_state ~ '^[A-Z]{2}$'),
    threshold_age integer NOT NULL CHECK (threshold_age BETWEEN 13 AND 25),
    result text NOT NULL CHECK (result IN ('adult', 'underage')),
    method text NOT NULL CHECK (method IN ('self_declared_dob')),
    terms_version text NOT NULL,
    identifier_hash text,
    assessed_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX age_assessments_user_id_idx ON age_assessments (user_id, assessed_at);
CREATE INDEX age_assessments_identifier_idx ON age_assessments (identifier_hash, assessed_at);
ALTER TABLE age_assessments ENABLE ROW LEVEL SECURITY;
