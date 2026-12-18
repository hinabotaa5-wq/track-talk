DO $$
BEGIN
    IF EXISTS (SELECT FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        REVOKE SELECT ON TABLE public.schema_migrations FROM track_talk_api;
    END IF;
END
$$;
