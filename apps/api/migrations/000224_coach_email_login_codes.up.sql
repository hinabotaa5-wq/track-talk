-- コーチのログイン確認コード（メール）（本体 #1505）。1行＝1回のコード発行。
-- 平文のコードは持たず、SHA-256(コード || user_id || session_id) だけを持つ。
-- 確認済みはこの表の verified_at で判定する（Supabase の MFA factor にはしない。将来パスキーへ移るときに外せる形）。
-- 認証系の既存の表（signup_proof_consumptions など）と同じく、profiles へは外部キーを張らない。
CREATE TABLE public.coach_email_login_codes (
    id uuid PRIMARY KEY,
    user_id uuid NOT NULL,
    session_id text NOT NULL,
    code_digest bytea NOT NULL CHECK (octet_length(code_digest) = 32),
    attempts int NOT NULL DEFAULT 0,
    expires_at timestamptz NOT NULL,
    verified_at timestamptz NULL,
    superseded_at timestamptz NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX coach_email_login_codes_user_session_idx
    ON public.coach_email_login_codes (user_id, session_id, created_at DESC);

ALTER TABLE public.coach_email_login_codes ENABLE ROW LEVEL SECURITY;
REVOKE ALL ON public.coach_email_login_codes FROM PUBLIC;

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        GRANT SELECT, INSERT ON public.coach_email_login_codes TO track_talk_api;
        GRANT UPDATE (attempts, verified_at, superseded_at) ON public.coach_email_login_codes TO track_talk_api;
        CREATE POLICY coach_email_login_codes_api_read ON public.coach_email_login_codes
            FOR SELECT TO track_talk_api USING (true);
        CREATE POLICY coach_email_login_codes_api_insert ON public.coach_email_login_codes
            FOR INSERT TO track_talk_api WITH CHECK (true);
        CREATE POLICY coach_email_login_codes_api_update ON public.coach_email_login_codes
            FOR UPDATE TO track_talk_api USING (true) WITH CHECK (true);
    END IF;
END $$;
