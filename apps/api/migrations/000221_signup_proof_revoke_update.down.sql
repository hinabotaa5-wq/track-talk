-- Reverse of 000221 up: restore the UPDATE privilege on
-- signup_proof_consumptions to track_talk_api (the state production was
-- in before this migration).
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        GRANT UPDATE ON public.signup_proof_consumptions TO track_talk_api;
    END IF;
END $$;
