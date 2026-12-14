-- A21 (US-09/US-05): privacy rights requests, deletion propagation
-- records (including per-vendor confirmation), and promotional-email
-- suppression. Tax evidence / transaction records (order_records and
-- related ledgers) are retained for 7 years and are never a target of
-- rights-request deletion propagation; no table here references them
-- with a cascading delete.
CREATE TABLE privacy_rights_requests (
    id uuid PRIMARY KEY,
    user_id uuid NOT NULL,
    kind text NOT NULL CHECK (kind IN ('access', 'correction', 'deletion')),
    status text NOT NULL DEFAULT 'received'
        CHECK (status IN ('received', 'processing', 'completed', 'denied', 'appealed')),
    detail text NOT NULL DEFAULT '',
    received_at timestamptz NOT NULL DEFAULT now(),
    extended boolean NOT NULL DEFAULT false,
    denial_note text NOT NULL DEFAULT '',
    denied_at timestamptz,
    appeal_received_at timestamptz,
    appeal_decided_at timestamptz,
    completed_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX privacy_rights_requests_user_idx
    ON privacy_rights_requests (user_id, received_at DESC);
CREATE INDEX privacy_rights_requests_status_idx
    ON privacy_rights_requests (status, received_at);
ALTER TABLE privacy_rights_requests ENABLE ROW LEVEL SECURITY;

-- One row per propagation target. Vendors get one row per vendor so the
-- confirmation (executor, method, completion time) is recorded per
-- vendor; this records the mechanism only and does not claim the B6
-- disclosure/DPA reconciliation is complete. A row with no
-- completed_at must carry a legal-hold reason and period instead
-- (separate retention, e.g. tax evidence kept for 7 years).
CREATE TABLE privacy_propagation_records (
    id bigserial PRIMARY KEY,
    request_id uuid NOT NULL REFERENCES privacy_rights_requests(id) ON DELETE CASCADE,
    target text NOT NULL CHECK (target IN ('coach', 'vendors', 'backup')),
    vendor_name text NOT NULL DEFAULT '',
    executor text NOT NULL,
    method text NOT NULL,
    completed_at timestamptz,
    legal_hold_reason text NOT NULL DEFAULT '',
    legal_hold_until date,
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK (completed_at IS NOT NULL
        OR (legal_hold_reason <> '' AND legal_hold_until IS NOT NULL))
);
CREATE INDEX privacy_propagation_records_request_idx
    ON privacy_propagation_records (request_id, target);
ALTER TABLE privacy_propagation_records ENABLE ROW LEVEL SECURITY;

-- Promotional-email suppression. Only the recipient hash is kept
-- (minimum items), retained 6 years from the stop (privacyops).
-- A row here suppresses promotional mail immediately; transactional
-- mail is not affected.
CREATE TABLE promotional_email_suppressions (
    recipient_hash text PRIMARY KEY,
    user_id uuid,
    stopped_at timestamptz NOT NULL DEFAULT now(),
    retain_until date NOT NULL
);
ALTER TABLE promotional_email_suppressions ENABLE ROW LEVEL SECURITY;
