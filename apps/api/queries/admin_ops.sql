-- 停止状態は最新の admin_actions 停止/再開記録から導出する。


-- name: OpsCounts :one
SELECT
 (SELECT count(*) FROM commerce_orders WHERE NOT is_test AND state IN ('undeclared','in_progress','canceled_awaiting_refund'))::bigint AS us,
 (SELECT count(*) FROM review_requests r WHERE r.status IN ('queued','offered','in_review','needs_info')
 AND NOT EXISTS (SELECT 1 FROM commerce_orders o WHERE o.order_id=r.id::text)
 AND NOT EXISTS (SELECT 1 FROM coach_profiles c WHERE c.profile_id IN (r.coach_id,r.requested_coach_id) AND c.is_test))::bigint AS jpy_review,
 (SELECT count(*) FROM coaching_contracts
 WHERE (fulfillment_version=0 AND status IN ('active','suspended'))
    OR (fulfillment_version IN (1,2) AND fulfillment_state='open' AND status IN ('active','suspended','ended')))::bigint AS contracts,
 count(*)::bigint AS awaiting, coalesce(floor(extract(epoch from now()-min(created_at))/86400),0)::int AS oldest
FROM inquiries WHERE source IN ('contact','feedback') AND responded_at IS NULL;

-- name: OpsRefunds :many
-- 同じ支払いは契約精算を優先。GetPaidCoachingPayment と同じ選択条件。
WITH support AS (
 SELECT ct.id,ct.support_refund_pending_since AS since_at, ct.fulfillment_state='refund_failed' AS failed,
 (SELECT cp.id FROM coaching_payments cp WHERE cp.contract_id=ct.id AND cp.status='paid' AND NOT cp.must_refund ORDER BY cp.paid_at DESC LIMIT 1) AS payment_id
 FROM coaching_contracts ct WHERE ct.fulfillment_version IN (1,2) AND ct.fulfillment_state IN ('refund_pending','refund_failed')
), consult AS (
 SELECT c.id, coalesce(least(min(r.created_at),(SELECT min(f.created_at) FROM captured_payment_refunds f WHERE f.source='consultation' AND f.payment_id=c.id AND f.status='pending')),c.updated_at) AS since_at,
 ((count(r.id)>=5 AND bool_and(r.status='failed')) OR EXISTS (SELECT 1 FROM captured_payment_refunds f WHERE f.source='consultation' AND f.payment_id=c.id AND f.status='failed')) AS failed
 FROM coaching_consultations c LEFT JOIN coaching_consultation_refunds r ON r.consultation_id=c.id
 WHERE c.payment_state='refund_pending' AND c.funding='cash' GROUP BY c.id
), obligations AS (
 -- ListCommerceRefundAwaitingUnits
 SELECT 'us'::text AS source,u.unit_id::text AS target,false AS failed,
 coalesce((SELECT min(t.occurred_at) FROM commerce_unit_transitions t WHERE t.unit_id=u.unit_id AND t.to_state IN ('canceled_before_start','unfulfilled_awaiting_refund','refund_approved_awaiting_execution')),u.updated_at) AS since_at
 FROM commerce_units u JOIN commerce_orders o ON o.order_id=u.order_id
 WHERE NOT o.is_test AND o.paid_at IS NOT NULL AND u.state IN ('canceled_before_start','unfulfilled_awaiting_refund','refund_approved_awaiting_execution')
 -- support: CoachingReconciliation / GetPaidCoachingPayment
 UNION ALL SELECT 'support',s.id::text,s.failed,s.since_at FROM support s
 -- consultation: CoachingReconciliation / ListFailedConsultationRefunds
 UNION ALL SELECT 'consultation',c.id::text,c.failed,c.since_at FROM consult c
 -- captured_payment_refunds (settleCapturedRefunds): 相談本体に集約した分を除き、個々の返金記録を優先。
 UNION ALL SELECT f.source,f.id::text,f.status='failed',f.created_at FROM captured_payment_refunds f
 WHERE f.status IN ('pending','failed') AND NOT (f.source='consultation' AND EXISTS (SELECT 1 FROM consult c WHERE c.id=f.payment_id))
 -- ListReviewPaymentsToRelease
 UNION ALL SELECT 'release',pay.id::text,false,pay.authorized_at FROM review_payments pay LEFT JOIN review_requests r ON r.id=pay.request_id
 WHERE NOT EXISTS (SELECT 1 FROM captured_payment_refunds f WHERE f.source='review' AND f.payment_id=pay.id AND f.status IN ('pending','failed'))
 AND pay.status IN ('authorized', 'captured')
  AND r.health_hold_at IS NULL
  AND pay.authorized_at <= now() - interval '1 minute'
  -- 依頼が消えたもの: 支払った人が残っているもの。支払った人も退会して消えたもの（payer_id も NULL）のうち、
  -- 確定済み（captured）は返却済みで確定した代金なので返さない。
  -- 仮押さえ（authorized）のまま payer_id も NULL のものは、仮押さえがあるあいだは退会できない（WithdrawBlockers）ので、
  -- 退会後に支払い画面で払われた親のない仮押さえでしかない。納品のしようがないので取り消す（#2345）。
  AND ((r.id IS NULL AND pay.payer_id IS NOT NULL)
       OR (r.id IS NULL AND pay.payer_id IS NULL AND pay.status = 'authorized')
       OR r.status IN ('expired', 'awaiting_payment')
       -- 二重の支払い: 返却のあとでも、最初の1本以外は返す。
       OR EXISTS (
           SELECT 1 FROM review_payments o
           WHERE o.request_id = pay.request_id AND o.id <> pay.id
             AND o.status IN ('authorized', 'captured') AND (o.authorized_at, o.id) < (pay.authorized_at, pay.id)))
 -- ListUnstartedPaidPayments / ListSilentPaidContracts
 UNION ALL SELECT 'plan',pay.id::text,false,pay.paid_at FROM coaching_payments pay JOIN coaching_contracts ct ON ct.id=pay.contract_id
 WHERE NOT EXISTS (SELECT 1 FROM support s WHERE s.payment_id=pay.id)
 AND ((pay.status = 'paid'
  AND pay.paid_at <= now() - interval '1 minute'
  AND (pay.must_refund
       -- 精算で閉じた契約の支払いは、保存済みの操作IDで再開する。未開始返金の別キーでは返さない。
       OR (ct.status NOT IN ('active', 'suspended', 'ended')
           AND NOT (ct.fulfillment_version IN (1, 2) AND ct.fulfillment_state IN ('refund_pending', 'refund_failed')))
       OR EXISTS (SELECT 1 FROM coaching_payments o WHERE o.contract_id = pay.contract_id AND o.id <> pay.id
                  AND o.status <> 'pending' AND NOT o.must_refund AND o.paid_at < pay.paid_at))) OR (pay.status='paid' AND ct.status = 'active' AND ct.payment_required AND ct.fulfillment_version=0
  AND ct.ends_at - make_interval(days => ct.duration_days + ct.absence_days) <= now() - interval '72 hours'
  AND NOT EXISTS (SELECT 1 FROM coaching_messages m WHERE m.contract_id = ct.id AND m.sender_role = 'coach' AND m.system_kind IS NULL)
))
)
SELECT a.source::text AS category,a.failed::boolean AS manual,count(*)::bigint AS total, bool_or(a.since_at IS NULL)::boolean AS unknown_start,
 coalesce(floor(extract(epoch from now()-min(a.since_at))/86400),0)::int AS oldest,
 coalesce(jsonb_agg(jsonb_build_object('target',a.target,'since',a.since_at)) FILTER (WHERE a.since_at IS NULL OR a.since_at<=now()-interval '336 hours'),'[]')::jsonb AS alerts
FROM obligations a GROUP BY a.source,a.failed ORDER BY a.source,a.failed;

-- name: ListAdminOrderRecords :many
-- 検索・詳細・出力の母数。機微列 (payment_id / checkout_id / user_id) は
-- 取得しても adminops.Record の Sensitive に入れ、公開ビューから除去する。
SELECT order_id, user_id, coach_id, product, declared_country, declared_state,
       currency, charged_minor, status, payment_id, checkout_id, contracted_at
FROM order_records
ORDER BY contracted_at DESC, order_id ASC
LIMIT 500;

-- name: LatestSalesGateAction :one
SELECT action, actor_id, after_state, created_at
FROM admin_actions
WHERE action IN ('ops.sales_stop', 'ops.sales_resume')
ORDER BY created_at DESC, id DESC
LIMIT 1;
