-- Issue #1451: migration 000217 granted track_talk_api only SELECT, INSERT
-- and DELETE on signup_proof_consumptions, but production also holds UPDATE
-- (measured in the 2026-12-08 operator session). The API never updates this
-- table (insert / delete / select only) and no UPDATE policy exists, so take
-- the privilege back to restore least privilege. REVOKE is a no-op where the
-- privilege is absent, so this is safe on databases that never had the
-- extra grant.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        REVOKE UPDATE ON public.signup_proof_consumptions FROM track_talk_api;
    END IF;
END $$;
