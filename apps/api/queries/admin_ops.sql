-- A16 (CM-11): adminops 配線。migration なし。
-- 停止状態は最新の admin_actions 停止/再開記録から導出する。

-- name: CountOpenCommerceOrders :one
SELECT count(*)::bigint FROM commerce_orders
WHERE NOT is_test
  AND state IN ('undeclared', 'in_progress', 'canceled_awaiting_refund');

-- name: ListPendingRefundUnits :many
SELECT u.order_id, u.updated_at AS approved_at
FROM commerce_units u
JOIN commerce_orders o ON o.order_id = u.order_id
WHERE NOT o.is_test
  AND u.refund_state = 'approved_awaiting_execution'
ORDER BY u.updated_at ASC
LIMIT 500;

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
