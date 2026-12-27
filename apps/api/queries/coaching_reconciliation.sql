-- 条件変更時は admin_ops.sql の OpsRefunds も更新する。
-- name: CoachingReconciliation :one
-- 一つのスナップショットで確認し、回答・決済の同時処理による見かけの不一致を避ける。
SELECT
 (SELECT count(*)::int FROM coaching_contracts
   WHERE fulfillment_version IN (1,2) AND fulfillment_state IN ('refund_pending','refund_failed')
 ) AS pending_support_refunds,
 (SELECT count(*)::int FROM coaching_consultations WHERE payment_state='refund_pending') AS pending_consultation_refunds,
 (SELECT count(*)::int FROM coach_earnings WHERE payout_id IS NULL) AS unpaid_coach_earnings;
