-- 本体 #1883: 動画保持の延長・保持管理・無料の確認質問を廃止し、感想を即時・非匿名化する。
-- 既存行の保存期限は縮めない。legacy 行と確認質問済み行の起算点は従来計算のまま、
-- default30 で確認質問のない返却済み review だけ起算点を返却時点にする（返却+30日で削除）。

-- 感想の新旧区別。既存行は匿名・7日後の約束のまま、新規行は非匿名・即時。
ALTER TABLE review_feedbacks ADD COLUMN anonymous boolean NOT NULL DEFAULT true;
ALTER TABLE review_feedbacks ALTER COLUMN anonymous SET DEFAULT false;

-- 新規の契約・相談の文章は退会まで保持する。既存 legacy1y 行は購入時の条件のまま。
ALTER TABLE coaching_contracts ALTER COLUMN text_retention_policy SET DEFAULT 'until_withdrawal';
ALTER TABLE coaching_consultations ALTER COLUMN text_retention_policy SET DEFAULT 'until_withdrawal';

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
             WHEN r.status = 'returned' AND r.retention_policy = 'legacy' THEN r.returned_at + interval '168 hours'
             WHEN r.status = 'returned' THEN r.returned_at END) AS anchor_at,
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

REVOKE ALL ON video_retention_anchors FROM PUBLIC;
