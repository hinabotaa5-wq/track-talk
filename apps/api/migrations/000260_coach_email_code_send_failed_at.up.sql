-- コーチ確認コードの送信失敗の印（#1827）。送信に失敗した発行を再送制限（60秒・1時間5回）に数えないため。
-- 既存行は成功と区別できないので backfill はしない（NULL のまま、1時間で数えられなくなる）。
ALTER TABLE public.coach_email_login_codes
    ADD COLUMN send_failed_at timestamptz NULL;

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        GRANT UPDATE (send_failed_at) ON public.coach_email_login_codes TO track_talk_api;
    END IF;
END $$;
