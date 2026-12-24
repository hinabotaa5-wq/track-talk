-- 000323 の取り消し。up で足した権限だけを外す（修正前の本番状態に戻る）。
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        REVOKE UPDATE ON TABLE public.inquiries FROM track_talk_api;
    END IF;
END $$;
