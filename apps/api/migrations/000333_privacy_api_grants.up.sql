DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        GRANT SELECT, INSERT, UPDATE ON public.privacy_rights_requests TO track_talk_api;
        GRANT SELECT, INSERT ON public.privacy_propagation_records TO track_talk_api;
        GRANT USAGE ON SEQUENCE public.privacy_propagation_records_id_seq TO track_talk_api;
    END IF;
END $$;
