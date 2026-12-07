CREATE TABLE public.signup_proof_consumptions (
    jti_sha256 bytea PRIMARY KEY CHECK (octet_length(jti_sha256) = 32),
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz NOT NULL DEFAULT statement_timestamp()
);

CREATE INDEX signup_proof_consumptions_expiry_idx ON public.signup_proof_consumptions (expires_at);

ALTER TABLE public.signup_proof_consumptions ENABLE ROW LEVEL SECURITY;
REVOKE ALL ON public.signup_proof_consumptions FROM PUBLIC;

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        GRANT SELECT, INSERT, DELETE ON public.signup_proof_consumptions TO track_talk_api;
        CREATE POLICY signup_proof_api_read ON public.signup_proof_consumptions
            FOR SELECT TO track_talk_api USING (true);
        CREATE POLICY signup_proof_api_insert ON public.signup_proof_consumptions
            FOR INSERT TO track_talk_api WITH CHECK (true);
        CREATE POLICY signup_proof_api_cleanup ON public.signup_proof_consumptions
            FOR DELETE TO track_talk_api USING (expires_at <= statement_timestamp());
    END IF;
END $$;
