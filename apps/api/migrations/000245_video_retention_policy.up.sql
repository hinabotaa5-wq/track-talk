-- 既存行は legacy。適用後に作られる依頼だけ default30 から始まる。
-- down で消さないため、再適用は構造も確定済み期限も維持する。
ALTER TABLE review_requests
    ADD COLUMN IF NOT EXISTS retention_anchor_at timestamptz,
    ADD COLUMN IF NOT EXISTS video_retention_until timestamptz,
    ADD COLUMN IF NOT EXISTS coach_material_retention_until timestamptz,
    ADD COLUMN IF NOT EXISTS retention_policy text NOT NULL DEFAULT 'legacy' CHECK (retention_policy IN ('legacy', 'default30', 'extended')),
    ADD COLUMN IF NOT EXISTS retention_selection_deadline timestamptz,
    ADD COLUMN IF NOT EXISTS video_deletion_requested_at timestamptz,
    ADD COLUMN IF NOT EXISTS video_deletion_requested_by uuid,
    ADD COLUMN IF NOT EXISTS retention_access_closed boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS retention_was_held boolean NOT NULL DEFAULT false;
ALTER TABLE coaching_contracts
    ADD COLUMN IF NOT EXISTS retention_anchor_at timestamptz,
    ADD COLUMN IF NOT EXISTS video_retention_until timestamptz,
    ADD COLUMN IF NOT EXISTS coach_material_retention_until timestamptz,
    ADD COLUMN IF NOT EXISTS retention_policy text NOT NULL DEFAULT 'legacy' CHECK (retention_policy IN ('legacy', 'default30', 'extended')),
    ADD COLUMN IF NOT EXISTS retention_selection_deadline timestamptz,
    ADD COLUMN IF NOT EXISTS video_deletion_requested_at timestamptz,
    ADD COLUMN IF NOT EXISTS video_deletion_requested_by uuid,
    ADD COLUMN IF NOT EXISTS retention_access_closed boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS retention_was_held boolean NOT NULL DEFAULT false;
ALTER TABLE coaching_consultations
    ADD COLUMN IF NOT EXISTS retention_anchor_at timestamptz,
    ADD COLUMN IF NOT EXISTS video_retention_until timestamptz,
    ADD COLUMN IF NOT EXISTS coach_material_retention_until timestamptz,
    ADD COLUMN IF NOT EXISTS retention_policy text NOT NULL DEFAULT 'legacy' CHECK (retention_policy IN ('legacy', 'default30', 'extended')),
    ADD COLUMN IF NOT EXISTS retention_selection_deadline timestamptz,
    ADD COLUMN IF NOT EXISTS video_deletion_requested_at timestamptz,
    ADD COLUMN IF NOT EXISTS video_deletion_requested_by uuid,
    ADD COLUMN IF NOT EXISTS retention_access_closed boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS retention_was_held boolean NOT NULL DEFAULT false;

CREATE TABLE IF NOT EXISTS video_retention_migration (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    applied_at timestamptz NOT NULL DEFAULT statement_timestamp()
);
ALTER TABLE video_retention_migration ENABLE ROW LEVEL SECURITY;

CREATE TABLE IF NOT EXISTS video_retention_consents (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    root_type text NOT NULL CHECK (root_type IN ('review', 'contract', 'consultation')),
    root_id uuid NOT NULL,
    user_id uuid NOT NULL,
    version text NOT NULL,
    selected_days smallint NOT NULL CHECK (selected_days BETWEEN 30 AND 180),
    consented_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    selection_deadline timestamptz NOT NULL,
    revoked_at timestamptz
);
CREATE INDEX IF NOT EXISTS video_retention_consents_root_idx
    ON video_retention_consents (root_type, root_id, consented_at DESC);
ALTER TABLE video_retention_consents ENABLE ROW LEVEL SECURITY;

CREATE TABLE IF NOT EXISTS coach_retention_consents (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    coach_id uuid NOT NULL,
    version text NOT NULL,
    consented_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    revoked_at timestamptz
);
CREATE UNIQUE INDEX IF NOT EXISTS coach_retention_consents_active_idx
    ON coach_retention_consents (coach_id) WHERE revoked_at IS NULL;
ALTER TABLE coach_retention_consents ENABLE ROW LEVEL SECURITY;

CREATE TABLE IF NOT EXISTS video_asset_deletions (
    root_type text NOT NULL,
    root_id uuid NOT NULL,
    review_id uuid REFERENCES review_requests (id) ON DELETE CASCADE,
    contract_id uuid REFERENCES coaching_contracts (id) ON DELETE CASCADE,
    consultation_id uuid REFERENCES coaching_consultations (id) ON DELETE CASCADE,
    CHECK (num_nonnulls(review_id, contract_id, consultation_id) = 1),
    CHECK (root_id = COALESCE(review_id, contract_id, consultation_id)),
    CHECK (root_type = CASE WHEN review_id IS NOT NULL THEN 'review'
                            WHEN contract_id IS NOT NULL THEN 'contract' ELSE 'consultation' END),
    asset_id text NOT NULL,
    owner_role text NOT NULL CHECK (owner_role IN ('player', 'coach')),
    state text NOT NULL CHECK (state IN ('active', 'deletion_pending', 'deleted', 'shared_retained')),
    requested_at timestamptz,
    completed_at timestamptz,
    failure_count integer NOT NULL DEFAULT 0,
    force_shared_delete boolean NOT NULL DEFAULT false,
    PRIMARY KEY (root_type, root_id, asset_id)
);
ALTER TABLE video_asset_deletions ENABLE ROW LEVEL SECURITY;

CREATE TABLE IF NOT EXISTS retention_notices (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    root_type text NOT NULL,
    root_id uuid NOT NULL,
    review_id uuid REFERENCES review_requests (id) ON DELETE CASCADE,
    contract_id uuid REFERENCES coaching_contracts (id) ON DELETE CASCADE,
    consultation_id uuid REFERENCES coaching_consultations (id) ON DELETE CASCADE,
    CHECK (num_nonnulls(review_id, contract_id, consultation_id) = 1),
    CHECK (root_id = COALESCE(review_id, contract_id, consultation_id)),
    CHECK (root_type = CASE WHEN review_id IS NOT NULL THEN 'review'
                            WHEN contract_id IS NOT NULL THEN 'contract' ELSE 'consultation' END),
    stage text NOT NULL CHECK (stage IN ('legacy', 'seven_days', 'one_day', 'clarification_expired', 'player_deleted', 'coach_deleted')),
    due_at timestamptz NOT NULL,
    channel text NOT NULL CHECK (channel IN ('in_app', 'push', 'email')),
    recipient_role text NOT NULL CHECK (recipient_role IN ('player', 'coach')),
    recipient_id uuid NOT NULL,
    material text NOT NULL CHECK (material IN ('player', 'coach', 'both')),
    state text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'sending', 'sent', 'failed', 'cancelled')),
    attempts integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    claimed_at timestamptz,
    sent_at timestamptz,
    UNIQUE (root_type, root_id, stage, due_at, channel, recipient_role)
);
ALTER TABLE retention_notices ADD COLUMN IF NOT EXISTS queued_at timestamptz NOT NULL DEFAULT statement_timestamp();
CREATE INDEX IF NOT EXISTS retention_notices_retry_idx ON retention_notices (next_attempt_at)
    WHERE state IN ('pending', 'failed', 'sending');
ALTER TABLE retention_notices ENABLE ROW LEVEL SECURITY;

CREATE TABLE IF NOT EXISTS video_deletion_evidence (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    root_type text NOT NULL CHECK (root_type IN ('review', 'contract', 'consultation')),
    root_id uuid NOT NULL,
    asset_id text NOT NULL,
    owner_role text NOT NULL CHECK (owner_role IN ('player', 'coach')),
    requested_by uuid,
    requested_at timestamptz NOT NULL,
    completed_at timestamptz,
    outcome text NOT NULL CHECK (outcome IN ('requested', 'deleted', 'shared_retained')),
    created_at timestamptz NOT NULL DEFAULT statement_timestamp()
);
CREATE INDEX IF NOT EXISTS video_deletion_evidence_created_idx ON video_deletion_evidence (created_at);
ALTER TABLE video_deletion_evidence ENABLE ROW LEVEL SECURITY;

CREATE TABLE IF NOT EXISTS video_download_audit (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL,
    root_type text NOT NULL CHECK (root_type IN ('review', 'contract', 'consultation')),
    root_id uuid NOT NULL,
    asset_id text,
    started_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    completed_at timestamptz,
    succeeded boolean
);
CREATE INDEX IF NOT EXISTS video_download_audit_user_started_idx ON video_download_audit (user_id, started_at DESC);
CREATE INDEX IF NOT EXISTS video_download_audit_started_idx ON video_download_audit (started_at);
ALTER TABLE video_download_audit ENABLE ROW LEVEL SECURITY;

-- 購入者IDの根拠は添削の決済行のみ。旧契約・旧相談の保護者リンクやメールを
-- ログインアカウントの本人確認に流用しない。
CREATE OR REPLACE VIEW video_retention_anchors WITH (security_invoker = true) AS
SELECT 'review'::text AS root_type, r.id, r.status, r.created_at, r.requester_id, r.coach_id,
    r.id AS lock_id,
    NULL::uuid AS parent_contract_id,
    r.videos_purged_at IS NOT NULL AS purged,
    false AS hidden,
    (r.status IN ('returned', 'expired') AND rs.clarify_requested_at IS NULL
        OR r.status IN ('returned', 'clarifying') AND rs.clarify_requested_at IS NOT NULL
        OR pay.reversed_at IS NOT NULL) AS terminal,
    COALESCE(pay.reversed_at,
        CASE WHEN r.status = 'expired' THEN COALESCE(r.canceled_at, r.updated_at)
             WHEN r.status IN ('returned', 'clarifying') AND rs.clarify_requested_at IS NOT NULL
                 THEN GREATEST(rs.clarified_at, rs.clarify_requested_at + interval '168 hours')
             WHEN r.status = 'returned' THEN r.returned_at + interval '168 hours' END) AS anchor_at,
    CASE WHEN r.status = 'returned' AND rs.clarify_requested_at IS NULL THEN r.returned_at + interval '168 hours'
         WHEN r.status = 'returned' THEN rs.clarified_at
         WHEN r.status = 'expired' THEN r.updated_at END AS old_anchor_at,
    interval '168 hours' AS old_window,
    CASE WHEN rs.clarified_at IS NULL THEN rs.clarify_requested_at + interval '168 hours' END AS clarification_due,
    pay.buyer_id,
    EXISTS (SELECT 1 FROM minor_purchase_declarations d WHERE d.ref_type = 'review' AND d.ref_id = r.id) AS minor
FROM review_requests r
LEFT JOIN review_responses rs ON rs.request_id = r.id
LEFT JOIN LATERAL (
    SELECT GREATEST(p.refunded_at, p.canceled_at) AS reversed_at, p.payer_id AS buyer_id
    FROM review_payments p
    WHERE p.request_id = r.id AND p.status IN ('authorized', 'captured', 'partially_refunded', 'refunded', 'canceled')
    ORDER BY COALESCE(p.captured_at, p.authorized_at, p.created_at) DESC, p.id
    LIMIT 1
) pay ON true
UNION ALL
SELECT 'contract'::text, ct.id, ct.status, ct.created_at, ct.requester_id, ct.coach_id, ct.id,
    ct.id, (ct.videos_purged_at IS NOT NULL OR ct.messages_purged_at IS NOT NULL), false,
    ct.status IN ('active', 'ended', 'refunded', 'declined', 'guardian_declined', 'expired', 'cancelled'),
    CASE WHEN ct.status IN ('active', 'ended', 'refunded') THEN ct.ends_at
         WHEN ct.status IN ('declined', 'guardian_declined', 'expired', 'cancelled') THEN ct.updated_at END,
    ct.ends_at, interval '720 hours', NULL::timestamptz, NULL::uuid, ct.minor
FROM coaching_contracts ct
UNION ALL
SELECT 'consultation'::text, c.id, c.status, c.created_at, c.requester_id, c.coach_id,
    COALESCE(c.review_request_id, c.contract_id), c.contract_id, (c.videos_purged_at IS NOT NULL OR c.purged_at IS NOT NULL),
    c.hidden_at IS NOT NULL,
    c.status IN ('answered', 'declined', 'expired', 'cancelled')
        AND (ct.id IS NULL OR c.contract_id IS NULL OR ct.status IN ('active', 'ended', 'refunded', 'declined', 'expired', 'cancelled')),
    CASE WHEN c.status IN ('answered', 'declined', 'expired', 'cancelled')
         THEN GREATEST(ct.ends_at,
             CASE WHEN c.payment_state = 'refunded' THEN c.updated_at
                  WHEN c.clarify_requested_at IS NOT NULL THEN GREATEST(c.clarified_at, c.clarify_requested_at + interval '168 hours')
                  WHEN c.status = 'answered' THEN c.answered_at + interval '168 hours'
                  ELSE c.closed_at END) END,
    GREATEST(ct.ends_at, c.closed_at, c.answered_at, c.clarified_at),
    CASE WHEN c.contract_id IS NULL THEN interval '168 hours' ELSE interval '720 hours' END,
    CASE WHEN c.clarified_at IS NULL THEN c.clarify_requested_at + interval '168 hours' END,
    NULL::uuid, c.minor
FROM coaching_consultations c
LEFT JOIN coaching_contracts ct ON ct.id = c.contract_id;

REVOKE ALL ON video_retention_anchors FROM PUBLIC;

-- 設定時刻は初回だけ記録し、down/up でも再同意猶予を配り直さない。
WITH first_application AS (
    INSERT INTO video_retention_migration (singleton) VALUES (true) ON CONFLICT DO NOTHING
    RETURNING applied_at
), ready AS (
    SELECT a.*, m.applied_at,
        COALESCE(a.anchor_at, m.applied_at) AS new_anchor,
        CASE WHEN a.anchor_at IS NULL THEN m.applied_at + interval '720 hours'
             ELSE COALESCE(a.old_anchor_at, a.anchor_at) + a.old_window END AS old_due,
        a.root_type <> 'review' AND a.anchor_at <= m.applied_at - interval '720 hours' AS too_old
    FROM video_retention_anchors a CROSS JOIN first_application m
    WHERE a.terminal AND (a.anchor_at <= m.applied_at OR a.anchor_at IS NULL)
), reviews AS (
    UPDATE review_requests r
    SET retention_anchor_at = a.new_anchor,
        video_retention_until = a.old_due,
        coach_material_retention_until = CASE WHEN a.anchor_at IS NULL THEN a.old_due ELSE a.new_anchor + interval '168 hours' END,
        retention_selection_deadline = GREATEST(a.old_due, a.applied_at + interval '720 hours')
    FROM ready a WHERE a.root_type = 'review' AND r.id = a.id
), contracts AS (
    UPDATE coaching_contracts r
    SET retention_anchor_at = a.new_anchor,
        video_retention_until = a.old_due,
        coach_material_retention_until = CASE WHEN a.anchor_at IS NULL THEN a.old_due ELSE a.new_anchor + interval '168 hours' END,
        retention_selection_deadline = GREATEST(a.old_due, a.applied_at + interval '720 hours'),
        retention_access_closed = COALESCE(a.too_old, false)
    FROM ready a WHERE a.root_type = 'contract' AND r.id = a.id
)
UPDATE coaching_consultations r
SET retention_anchor_at = a.new_anchor,
    video_retention_until = a.old_due,
    coach_material_retention_until = CASE WHEN a.anchor_at IS NULL THEN a.old_due ELSE a.new_anchor + interval '168 hours' END,
    retention_selection_deadline = GREATEST(a.old_due, a.applied_at + interval '720 hours'),
    retention_access_closed = COALESCE(a.too_old, false)
FROM ready a WHERE a.root_type = 'consultation' AND r.id = a.id;

ALTER TABLE review_requests ALTER COLUMN retention_policy SET DEFAULT 'default30';

ALTER TABLE coaching_contracts ALTER COLUMN retention_policy SET DEFAULT 'default30';

ALTER TABLE coaching_consultations ALTER COLUMN retention_policy SET DEFAULT 'default30';

-- 保全判定を日次削除・即時削除・閲覧例外で共用する。
CREATE OR REPLACE VIEW video_retention_holds WITH (security_invoker = true) AS
SELECT 'review'::text AS root_type, r.id,
    (r.retention_hold_at IS NOT NULL
     OR EXISTS (SELECT 1 FROM reports p WHERE p.target_type = 'review_response' AND p.status = 'open' AND p.target_id = r.id)
     OR EXISTS (SELECT 1 FROM reports p JOIN coaching_consultations c ON c.id = p.target_id
                WHERE p.target_type = 'coaching_consultation' AND p.status = 'open' AND c.review_request_id = r.id)) AS held
FROM review_requests r
UNION ALL
SELECT 'contract', ct.id,
    (ct.retention_hold_at IS NOT NULL
     OR EXISTS (SELECT 1 FROM reports p JOIN coaching_messages m ON m.id = p.target_id
                WHERE p.target_type = 'coaching_message' AND p.status = 'open' AND m.contract_id = ct.id)
     OR EXISTS (SELECT 1 FROM reports p JOIN coaching_consultations c ON c.id = p.target_id
                WHERE p.target_type = 'coaching_consultation' AND p.status = 'open' AND c.contract_id = ct.id)
     OR EXISTS (SELECT 1 FROM support_fault_determinations f
                WHERE f.contract_id = ct.id AND f.objected_at IS NOT NULL AND f.reviewed_at IS NULL))
FROM coaching_contracts ct;

CREATE OR REPLACE VIEW video_retention_assets WITH (security_invoker = true) AS
SELECT 'review'::text AS root_type, r.id AS root_id, r.video_public_id AS asset_id,
       'player'::text AS owner_role, 'video'::text AS asset_key, false AS shared
FROM review_requests r WHERE r.video_public_id IS NOT NULL
UNION ALL
SELECT 'review', v.request_id, v.video_public_id, 'player', 'video-' || v.position, false
FROM review_request_videos v
UNION ALL
SELECT 'review', rs.request_id, rs.demo_video_public_id, 'coach', 'demo',
       EXISTS (SELECT 1 FROM coach_offer_application_videos v JOIN coach_offer_applications a ON a.id = v.application_id
               WHERE v.video_public_id = rs.demo_video_public_id
                 AND (a.status IN ('pending', 'approved') OR EXISTS (SELECT 1 FROM coach_offers o WHERE o.application_id = a.id)))
FROM review_responses rs WHERE rs.demo_video_public_id IS NOT NULL
UNION ALL
SELECT 'contract', m.contract_id, m.video_public_id,
       CASE WHEN m.sender_role = 'coach' THEN 'coach' ELSE 'player' END, m.id::text, false
FROM coaching_messages m WHERE m.video_public_id IS NOT NULL AND m.sender_role IN ('requester', 'coach')
UNION ALL
SELECT 'consultation', c.id, c.video_public_id, 'player', 'video', false
FROM coaching_consultations c WHERE c.video_public_id IS NOT NULL
UNION ALL
SELECT 'consultation', c.id, c.answer_video_public_id, 'coach', 'answer-video', false
FROM coaching_consultations c WHERE c.answer_video_public_id IS NOT NULL;

CREATE OR REPLACE VIEW video_retention_roots WITH (security_invoker = true) AS
WITH stored AS (
    SELECT 'review'::text AS root_type, id, retention_anchor_at, video_retention_until,
           coach_material_retention_until, retention_policy, retention_selection_deadline,
           video_deletion_requested_at, retention_access_closed, retention_was_held
    FROM review_requests
    UNION ALL
    SELECT 'contract', id, retention_anchor_at, video_retention_until,
           coach_material_retention_until, retention_policy, retention_selection_deadline,
           video_deletion_requested_at, retention_access_closed, retention_was_held
    FROM coaching_contracts
    UNION ALL
    SELECT 'consultation', id, retention_anchor_at, video_retention_until,
           coach_material_retention_until, retention_policy, retention_selection_deadline,
           video_deletion_requested_at, retention_access_closed, retention_was_held
    FROM coaching_consultations
)
SELECT a.root_type, a.id, a.status, a.created_at, a.requester_id, a.coach_id, a.lock_id,
       a.parent_contract_id, a.purged, a.hidden, a.buyer_id, a.minor, a.clarification_due,
       a.terminal, a.anchor_at AS candidate_anchor, a.old_anchor_at, a.old_window,
       s.retention_anchor_at, s.video_retention_until, s.coach_material_retention_until,
       s.retention_policy, s.retention_selection_deadline, s.video_deletion_requested_at,
       s.retention_access_closed, s.retention_was_held,
       GREATEST(s.video_retention_until, s.retention_selection_deadline) AS player_due,
       GREATEST(s.coach_material_retention_until, s.retention_selection_deadline) AS coach_due,
       (COALESCE(h.held, false) OR a.root_type = 'consultation' AND EXISTS (
           SELECT 1 FROM reports p WHERE p.target_type = 'coaching_consultation'
             AND p.status = 'open' AND p.target_id = a.id)) AS held,
       (a.root_type IN ('review', 'contract') AND EXISTS (
           SELECT 1 FROM coaching_consultations c
           WHERE c.purged_at IS NULL AND COALESCE(c.review_request_id, c.contract_id) = a.id
             AND (c.status IN ('awaiting_payment', 'offered', 'in_review')
                  OR c.status = 'draft' AND c.expires_at > now()
                  OR c.status = 'answered' AND
                     COALESCE(c.clarify_requested_at + interval '168 hours', c.answered_at + interval '168 hours') > now())
       )) AS consultation_open
FROM stored s
JOIN video_retention_anchors a ON a.root_type = s.root_type AND a.id = s.id
LEFT JOIN video_retention_holds h ON h.id = a.lock_id AND h.root_type = CASE
    WHEN a.root_type <> 'consultation' THEN a.root_type WHEN a.parent_contract_id IS NULL THEN 'review' ELSE 'contract' END;

REVOKE ALL ON video_retention_holds, video_retention_assets, video_retention_roots FROM PUBLIC;

-- API に auth スキーマを開けず、送信中の取引通知1件の宛先だけを引く。
CREATE OR REPLACE FUNCTION retention_notice_email(notice_id uuid) RETURNS text
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = pg_catalog AS $$
DECLARE
    recipient text;
BEGIN
    IF to_regclass('auth.users') IS NULL THEN
        RETURN NULL;
    END IF;
    SELECT u.email INTO recipient
    FROM public.retention_notices n JOIN auth.users u ON u.id = n.recipient_id
    WHERE n.id = notice_id AND n.channel = 'email' AND n.state = 'sending'
      AND n.claimed_at > statement_timestamp() - interval '15 minutes'
      AND u.deleted_at IS NULL AND u.email_confirmed_at IS NOT NULL;
    RETURN recipient;
END;
$$;
REVOKE ALL ON FUNCTION retention_notice_email(uuid) FROM PUBLIC;
DO $$
DECLARE
    role_name text;
BEGIN
    FOREACH role_name IN ARRAY ARRAY['anon', 'authenticated', 'service_role'] LOOP
        IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = role_name) THEN
            EXECUTE format('REVOKE ALL ON FUNCTION retention_notice_email(uuid) FROM %I', role_name);
        END IF;
    END LOOP;
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        GRANT EXECUTE ON FUNCTION retention_notice_email(uuid) TO track_talk_api;
    END IF;
END;
$$;

CREATE TABLE IF NOT EXISTS video_retention_document_refusals (
    user_id uuid PRIMARY KEY REFERENCES profiles (id) ON DELETE CASCADE,
    version text NOT NULL,
    refused_at timestamptz NOT NULL DEFAULT statement_timestamp()
);
ALTER TABLE video_retention_document_refusals ENABLE ROW LEVEL SECURITY;
