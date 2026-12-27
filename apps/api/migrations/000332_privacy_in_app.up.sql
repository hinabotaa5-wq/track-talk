CREATE TABLE privacy_in_app_notices (
    request_id uuid NOT NULL REFERENCES privacy_rights_requests(id) ON UPDATE CASCADE ON DELETE CASCADE,
    notice_key text PRIMARY KEY,
    claimed_at timestamptz NOT NULL DEFAULT now(),
    sent boolean NOT NULL DEFAULT false
);
ALTER TABLE privacy_in_app_notices ENABLE ROW LEVEL SECURITY;
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        GRANT SELECT, INSERT, UPDATE ON public.privacy_in_app_notices TO track_talk_api;
    END IF;
END $$;
