-- 000204 の取り消し。up で足した権限だけを外す。
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        REVOKE DELETE ON public.cloudinary_uploads FROM track_talk_api;
    END IF;
END $$;
