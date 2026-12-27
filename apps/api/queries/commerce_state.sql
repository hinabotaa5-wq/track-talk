-- A05 commerce 状態機械の永続化。遷移は行ロック下で判定してから
-- スナップショット更新と追記記録を同じトランザクションで書く。

-- name: InsertCommerceOrder :one
INSERT INTO commerce_orders (order_id, user_id, coach_id, product, state, is_test, paid_at, declared_at)
VALUES (sqlc.arg(order_id)::text, sqlc.arg(user_id)::uuid, sqlc.arg(coach_id)::uuid,
        sqlc.arg(product)::text, sqlc.arg(state)::text, sqlc.arg(is_test)::boolean,
        sqlc.narg(paid_at)::timestamptz, sqlc.narg(declared_at)::timestamptz)
RETURNING *;

-- name: GetCommerceOrderForUpdate :one
SELECT * FROM commerce_orders WHERE order_id = sqlc.arg(order_id)::text FOR UPDATE;

-- name: GetCommerceOrder :one
SELECT * FROM commerce_orders WHERE order_id = sqlc.arg(order_id)::text;

-- name: UpdateCommerceOrderState :one
UPDATE commerce_orders
SET state = sqlc.arg(state)::text,
    declared_at = COALESCE(sqlc.narg(declared_at)::timestamptz, declared_at),
    provision_completed_at = COALESCE(sqlc.narg(provision_completed_at)::timestamptz, provision_completed_at),
    updated_at = now()
WHERE order_id = sqlc.arg(order_id)::text
RETURNING *;

-- name: MarkCommerceOrderPaid :one
-- 支払い成立時刻を1回だけ固定する（A09 Webhook。再送では上書きしない）。
UPDATE commerce_orders
SET paid_at = COALESCE(paid_at, sqlc.arg(paid_at)::timestamptz), updated_at = now()
WHERE order_id = sqlc.arg(order_id)::text
RETURNING *;

-- name: InsertCommerceUnit :one
INSERT INTO commerce_units (unit_id, order_id, kind, state)
VALUES (sqlc.arg(unit_id)::text, sqlc.arg(order_id)::text, sqlc.arg(kind)::text, sqlc.arg(state)::text)
RETURNING *;

-- name: GetCommerceUnitForUpdate :one
SELECT * FROM commerce_units WHERE unit_id = sqlc.arg(unit_id)::text FOR UPDATE;

-- name: ListCommerceUnits :many
SELECT * FROM commerce_units WHERE order_id = sqlc.arg(order_id)::text ORDER BY unit_id;

-- name: UpdateCommerceUnit :one
UPDATE commerce_units
SET state = sqlc.arg(state)::text,
    terminal = sqlc.arg(terminal)::boolean,
    fulfillment_state = sqlc.arg(fulfillment_state)::text,
    quality_state = sqlc.arg(quality_state)::text,
    refund_state = sqlc.arg(refund_state)::text,
    reward_state = sqlc.arg(reward_state)::text,
    quarantine_state = sqlc.arg(quarantine_state)::text,
    submitted_at = sqlc.narg(submitted_at)::timestamptz,
    answer_started_at = sqlc.narg(answer_started_at)::timestamptz,
    provided_at = sqlc.narg(provided_at)::timestamptz,
    quality_deadline = sqlc.narg(quality_deadline)::timestamptz,
    finalized_at = sqlc.narg(finalized_at)::timestamptz,
    updated_at = now()
WHERE unit_id = sqlc.arg(unit_id)::text
RETURNING *;

-- name: GetCommerceUnitTransitionByKey :one
SELECT * FROM commerce_unit_transitions WHERE idempotency_key = sqlc.arg(idempotency_key)::text;

-- name: InsertCommerceUnitTransition :one
INSERT INTO commerce_unit_transitions (
    record_id, idempotency_key, order_id, unit_id, from_state, to_state,
    terminal_before, reason_code, actor_kind, actor_id,
    refund_id, coupon_id, tax_adjustment_id, reverses_event_id, occurred_at)
VALUES (sqlc.arg(record_id)::text, sqlc.arg(idempotency_key)::text,
        sqlc.arg(order_id)::text, sqlc.arg(unit_id)::text,
        sqlc.arg(from_state)::text, sqlc.arg(to_state)::text,
        sqlc.arg(terminal_before)::boolean, sqlc.arg(reason_code)::text,
        sqlc.arg(actor_kind)::text, sqlc.arg(actor_id)::text,
        sqlc.narg(refund_id)::text, sqlc.narg(coupon_id)::text,
        sqlc.narg(tax_adjustment_id)::text, sqlc.narg(reverses_event_id)::text,
        sqlc.arg(occurred_at)::timestamptz)
RETURNING *;

-- name: GetCommerceOrderTransitionByKey :one
SELECT * FROM commerce_order_transitions WHERE idempotency_key = sqlc.arg(idempotency_key)::text;

-- name: InsertCommerceOrderTransition :one
INSERT INTO commerce_order_transitions (
    record_id, idempotency_key, order_id, from_state, to_state,
    reason_code, actor_kind, actor_id, occurred_at)
VALUES (sqlc.arg(record_id)::text, sqlc.arg(idempotency_key)::text,
        sqlc.arg(order_id)::text, sqlc.arg(from_state)::text, sqlc.arg(to_state)::text,
        sqlc.arg(reason_code)::text, sqlc.arg(actor_kind)::text,
        sqlc.arg(actor_id)::text, sqlc.arg(occurred_at)::timestamptz)
RETURNING *;

-- name: ListCommercePauseEvents :many
SELECT * FROM commerce_pause_events
WHERE order_id = sqlc.arg(order_id)::text
ORDER BY occurred_at, record_id;

-- name: GetCommercePauseEventByKey :one
SELECT * FROM commerce_pause_events WHERE idempotency_key = sqlc.arg(idempotency_key)::text;

-- name: InsertCommercePauseEvent :one
INSERT INTO commerce_pause_events (
    record_id, idempotency_key, interval_id, order_id, unit_id, reason, action,
    effective_at, evidence_id, user_notified_at, prevents_submission,
    actor_kind, actor_id, reason_code, occurred_at)
VALUES (sqlc.arg(record_id)::text, sqlc.arg(idempotency_key)::text,
        sqlc.arg(interval_id)::text, sqlc.arg(order_id)::text, sqlc.narg(unit_id)::text,
        sqlc.arg(reason)::text, sqlc.arg(action)::text,
        sqlc.arg(effective_at)::timestamptz, sqlc.narg(evidence_id)::text,
        sqlc.narg(user_notified_at)::timestamptz, sqlc.arg(prevents_submission)::boolean,
        sqlc.arg(actor_kind)::text, sqlc.arg(actor_id)::text,
        sqlc.arg(reason_code)::text, sqlc.arg(occurred_at)::timestamptz)
RETURNING *;

-- name: CommerceCapacityLock :exec
SELECT pg_advisory_xact_lock(hashtextextended(sqlc.arg(lock_key)::text, 0));

-- name: GetCommerceReservationByKey :one
SELECT * FROM commerce_capacity_reservations WHERE idempotency_key = sqlc.arg(idempotency_key)::text;

-- name: InsertCommerceReservation :one
INSERT INTO commerce_capacity_reservations (
    reservation_id, idempotency_key, coach_id, user_id, order_id, is_test,
    premium_sale, summary, reserved_at, expires_at)
VALUES (sqlc.arg(reservation_id)::text, sqlc.arg(idempotency_key)::text,
        sqlc.arg(coach_id)::uuid, sqlc.arg(user_id)::uuid, sqlc.narg(order_id)::text,
        sqlc.arg(is_test)::boolean, sqlc.arg(premium_sale)::boolean,
        sqlc.arg(summary)::boolean, sqlc.arg(reserved_at)::timestamptz,
        sqlc.arg(expires_at)::timestamptz)
RETURNING *;

-- name: SetCommerceReservationStatus :one
UPDATE commerce_capacity_reservations
SET status = sqlc.arg(status)::text, updated_at = now()
WHERE reservation_id = sqlc.arg(reservation_id)::text
  AND (status = 'active' OR status = sqlc.arg(status)::text)
RETURNING *;

-- name: ExpireCommerceReservations :execrows
UPDATE commerce_capacity_reservations
SET status = 'expired', updated_at = now()
WHERE status = 'active' AND expires_at <= sqlc.arg(now)::timestamptz;

-- 容量スナップショット。テスト注文は全ての集計から除く。
-- name: CommerceCapacitySnapshot :one
SELECT
    (SELECT count(*) FROM commerce_units u JOIN commerce_orders o ON o.order_id = u.order_id
      WHERE o.coach_id = sqlc.arg(coach_id)::uuid AND NOT o.is_test
        AND u.state IN ('awaiting_answer', 'answer_started'))::bigint AS simultaneous_active,
    (SELECT count(*) FROM commerce_units u JOIN commerce_orders o ON o.order_id = u.order_id
      WHERE o.coach_id = sqlc.arg(coach_id)::uuid AND o.user_id = sqlc.arg(user_id)::uuid
        AND NOT o.is_test AND u.state IN ('awaiting_answer', 'answer_started'))::bigint AS same_user_coach_active,
    (SELECT count(*) FROM commerce_orders o
      WHERE o.coach_id = sqlc.arg(coach_id)::uuid AND NOT o.is_test
        AND o.product = 'premium' AND o.state IN ('undeclared', 'in_progress'))::bigint AS premium_unfinished,
    (SELECT count(*) FROM commerce_orders o
      WHERE NOT o.is_test AND o.product = 'premium'
        AND o.state IN ('undeclared', 'in_progress'))::bigint AS all_coach_premium;

-- name: ListCommerceRollingAccepted :many
SELECT u.submitted_at FROM commerce_units u
JOIN commerce_orders o ON o.order_id = u.order_id
WHERE o.coach_id = sqlc.arg(coach_id)::uuid AND NOT o.is_test
  AND u.submitted_at IS NOT NULL
  AND u.submitted_at > sqlc.arg(now)::timestamptz - interval '168 hours'
  AND u.submitted_at <= sqlc.arg(now)::timestamptz;

-- name: ListCommerceActiveReservations :many
SELECT reserved_at FROM commerce_capacity_reservations
WHERE coach_id = sqlc.arg(coach_id)::uuid AND NOT is_test
  AND status = 'active' AND expires_at > sqlc.arg(now)::timestamptz;

-- 集計境界 (売上・紹介・容量・報酬)。テスト注文は数えない。
-- name: CountCommerceAggregateOrders :one
SELECT count(*) FROM commerce_orders
WHERE coach_id = sqlc.arg(coach_id)::uuid AND NOT is_test;

-- name: ListCommerceTickOrders :many
SELECT * FROM commerce_orders
WHERE state = 'undeclared' AND paid_at IS NOT NULL
ORDER BY paid_at LIMIT 500;

-- name: ListCommerceTickUnits :many
SELECT u.* FROM commerce_units u
JOIN commerce_orders o ON o.order_id = u.order_id
WHERE (u.state = 'unconfirmed' AND u.kind = 'group' AND o.paid_at IS NOT NULL)
   OR (u.state IN ('awaiting_answer', 'answer_started') AND u.submitted_at IS NOT NULL)
   OR (u.state = 'provided' AND NOT u.terminal AND u.quality_deadline IS NOT NULL)
ORDER BY u.updated_at LIMIT 500;

-- 返金実行待ちの USD 単位（US配線 A12）。tick が拾って返金を実行する。
-- 条件変更時は admin_ops.sql の OpsRefunds も更新する。
-- name: ListCommerceRefundAwaitingUnits :many
SELECT u.* FROM commerce_units u
JOIN commerce_us_checkouts c ON c.order_id = u.order_id
JOIN commerce_orders o ON o.order_id = u.order_id
WHERE u.state IN ('canceled_before_start', 'unfulfilled_awaiting_refund',
                  'refund_approved_awaiting_execution')
  AND o.paid_at IS NOT NULL
ORDER BY u.updated_at LIMIT 50;
