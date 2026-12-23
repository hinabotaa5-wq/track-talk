-- Display suspension is independent of evidence retention.
ALTER TABLE review_requests
    ADD COLUMN health_hold_at timestamptz,
    ADD COLUMN health_hold_by uuid,
    ADD COLUMN health_hold_reason text CHECK (health_hold_reason IN ('detection_leak','athlete_request','operator_judgment')),
    ADD COLUMN health_masked_at timestamptz,
    ADD COLUMN health_masked_by uuid,
    ADD COLUMN clarification_deadline timestamptz,
    ADD COLUMN unpaid_cleanup_at timestamptz;

-- Keep the original clarification timestamp. A held clarification cannot expire.
CREATE OR REPLACE VIEW video_retention_anchors WITH (security_invoker = true) AS
SELECT 'review'::text AS root_type, r.id, r.status, r.created_at, r.requester_id, r.coach_id,
    r.id AS lock_id,
    NULL::uuid AS parent_contract_id,
    r.videos_purged_at IS NOT NULL AS purged,
    false AS hidden,
    (r.status IN ('returned', 'expired') AND rs.clarify_requested_at IS NULL
        OR r.status IN ('returned', 'clarifying') AND rs.clarify_requested_at IS NOT NULL
           AND (r.status <> 'clarifying' OR r.health_hold_at IS NULL)
        OR pay.reversed_at IS NOT NULL) AS terminal,
    COALESCE(pay.reversed_at,
        CASE WHEN r.status = 'expired' THEN COALESCE(r.canceled_at, r.updated_at)
             WHEN r.status IN ('returned', 'clarifying') AND rs.clarify_requested_at IS NOT NULL
                 THEN GREATEST(rs.clarified_at, COALESCE(r.clarification_deadline, rs.clarify_requested_at + interval '168 hours'))
             WHEN r.status = 'returned' AND r.retention_policy = 'legacy' THEN r.returned_at + interval '168 hours'
             WHEN r.status = 'returned' THEN r.returned_at END) AS anchor_at,
    CASE WHEN r.status = 'returned' AND rs.clarify_requested_at IS NULL THEN r.returned_at + interval '168 hours'
         WHEN r.status = 'returned' THEN rs.clarified_at
         WHEN r.status = 'expired' THEN r.updated_at END AS old_anchor_at,
    interval '168 hours' AS old_window,
    CASE WHEN r.health_hold_at IS NULL AND rs.clarified_at IS NULL THEN COALESCE(r.clarification_deadline, rs.clarify_requested_at + interval '168 hours') END AS clarification_due,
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
    ct.id, (ct.videos_purged_at IS NOT NULL), false,
    ct.status IN ('active', 'ended', 'refunded', 'declined', 'guardian_declined', 'expired', 'cancelled'),
    CASE WHEN ct.status IN ('active', 'ended', 'refunded') THEN ct.ends_at
         WHEN ct.status IN ('declined', 'guardian_declined', 'expired', 'cancelled') THEN ct.updated_at END,
    ct.ends_at, interval '720 hours', NULL::timestamptz, NULL::uuid, ct.minor
FROM coaching_contracts ct
UNION ALL
SELECT 'consultation'::text, c.id, c.status, c.created_at, c.requester_id, c.coach_id,
    COALESCE(c.review_request_id, c.contract_id), c.contract_id, (c.videos_purged_at IS NOT NULL),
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
