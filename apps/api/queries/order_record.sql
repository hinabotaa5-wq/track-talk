-- name: CreateOrderRecord :one
INSERT INTO order_records (
    order_id, user_id, coach_id, product, contracted_at,
    declared_country, declared_state, currency,
    price_minor, coupon_minor, tax_rate_bps, tax_minor, charged_minor,
    coupon_id, payment_id, checkout_id, status, retain_until,
    is_test, billing_state, coupon_face_currency, discount_kind)
VALUES (
    sqlc.arg(order_id)::text, sqlc.arg(user_id)::uuid, sqlc.arg(coach_id)::uuid,
    sqlc.arg(product)::text, sqlc.arg(contracted_at)::timestamptz,
    sqlc.arg(declared_country)::text, sqlc.narg(declared_state)::text,
    sqlc.arg(currency)::text,
    sqlc.arg(price_minor)::bigint, sqlc.arg(coupon_minor)::bigint,
    sqlc.arg(tax_rate_bps)::bigint, sqlc.arg(tax_minor)::bigint,
    sqlc.arg(charged_minor)::bigint,
    sqlc.narg(coupon_id)::text, sqlc.narg(payment_id)::text,
    sqlc.narg(checkout_id)::text, sqlc.arg(status)::text,
    sqlc.arg(retain_until)::date, sqlc.arg(is_test)::boolean,
    sqlc.narg(billing_state)::text, sqlc.narg(coupon_face_currency)::text,
    sqlc.narg(discount_kind)::text)
RETURNING *;

-- name: GetOrderRecord :one
SELECT * FROM order_records WHERE order_id = sqlc.arg(order_id)::text;

-- name: CreateOrderRecordUnit :exec
INSERT INTO order_record_units (order_id, unit_index, weight, allocation_minor)
VALUES (sqlc.arg(order_id)::text, sqlc.arg(unit_index)::integer,
        sqlc.arg(weight)::bigint, sqlc.arg(allocation_minor)::bigint);

-- name: ListOrderRecordUnits :many
SELECT * FROM order_record_units
WHERE order_id = sqlc.arg(order_id)::text
ORDER BY unit_index;

-- name: RecognizeOrderRecordUnit :one
UPDATE order_record_units
SET status = sqlc.arg(status)::text, recognized_at = sqlc.arg(recognized_at)::timestamptz
WHERE order_id = sqlc.arg(order_id)::text
  AND unit_index = sqlc.arg(unit_index)::integer
  AND status = 'pending'
RETURNING *;

-- name: RecordOrderRecordEvent :one
INSERT INTO order_record_events (
    order_id, kind, unit_index, occurred_at, currency, amount_minor,
    ttm_rate_micros, rate_source, jpy_amount, stripe_object_id, received_jpy,
    ttm_published_on)
VALUES (
    sqlc.arg(order_id)::text, sqlc.arg(kind)::text,
    sqlc.narg(unit_index)::integer, sqlc.arg(occurred_at)::timestamptz,
    sqlc.arg(currency)::text, sqlc.arg(amount_minor)::bigint,
    sqlc.arg(ttm_rate_micros)::bigint, sqlc.arg(rate_source)::text,
    sqlc.arg(jpy_amount)::bigint, sqlc.narg(stripe_object_id)::text,
    sqlc.narg(received_jpy)::bigint, sqlc.narg(ttm_published_on)::date)
ON CONFLICT DO NOTHING
RETURNING *;

-- name: ListOrderRecordEvents :many
SELECT * FROM order_record_events
WHERE order_id = sqlc.arg(order_id)::text
ORDER BY occurred_at, id;

-- name: GetOrderRecordByPayment :one
SELECT * FROM order_records WHERE payment_id = sqlc.arg(payment_id)::text;

-- name: UpdateOrderRecordStatus :one
UPDATE order_records
SET status = sqlc.arg(status)::text
WHERE order_id = sqlc.arg(order_id)::text
RETURNING *;

-- name: RefundOrderRecordUnit :one
-- 返金確定時に単位を refunded へ進め、返金時刻を残す（#1754 前受導出）。
-- 認識済み単位は recognized_at を保持したまま refunded になる。
UPDATE order_record_units
SET status = 'refunded', refunded_at = sqlc.arg(refunded_at)::timestamptz
WHERE order_id = sqlc.arg(order_id)::text
  AND unit_index = sqlc.arg(unit_index)::integer
  AND status <> 'refunded'
RETURNING *;
