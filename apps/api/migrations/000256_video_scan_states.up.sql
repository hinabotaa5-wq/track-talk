-- A22 (US-09): video virus-scan state. A row is created in 'pending'
-- when a US-declared user is issued a video upload signature; the
-- video is not deliverable until a scanner records 'clean'.
-- Existing videos and JP uploads have no row and stay deliverable
-- (legacy), so existing JP upload/delivery does not break and
-- existing videos are not made undeliverable en masse.
-- The scanner itself is B9 (selection/contract); the adapter stub
-- never returns 'clean' in production.
CREATE TABLE video_scan_states (
    public_id text PRIMARY KEY,
    owner_id uuid NOT NULL,
    status text NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'clean', 'infected')),
    scanner text NOT NULL DEFAULT '',
    detail text NOT NULL DEFAULT '',
    checked_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX video_scan_states_status_idx
    ON video_scan_states (status, created_at);
ALTER TABLE video_scan_states ENABLE ROW LEVEL SECURITY;
