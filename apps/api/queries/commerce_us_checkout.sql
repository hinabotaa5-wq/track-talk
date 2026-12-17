-- name: CreateUSDCheckout :one
INSERT INTO commerce_us_checkouts (
    order_id, request_digest, application, video_public_ids, billing_state, billing_zip,
    declared_state, price_cents, coupon_cents, tax_cents, total_cents, rate_bps, coupon_id,
    language, reserved_until, stripe_expires_at, referral_code)
VALUES (
    sqlc.arg(order_id)::text, sqlc.arg(request_digest)::bytea, sqlc.arg(application)::jsonb,
    sqlc.arg(video_public_ids)::text[], sqlc.arg(billing_state)::text, sqlc.arg(billing_zip)::text,
    sqlc.arg(declared_state)::text, sqlc.arg(price_cents)::bigint, sqlc.arg(coupon_cents)::bigint,
    sqlc.arg(tax_cents)::bigint, sqlc.arg(total_cents)::bigint, sqlc.arg(rate_bps)::bigint, sqlc.narg(coupon_id)::text,
    sqlc.arg(language)::text, sqlc.arg(reserved_until)::timestamptz,
    sqlc.arg(stripe_expires_at)::timestamptz, sqlc.narg(referral_code)::text)
RETURNING *;

-- name: GetUSDCheckoutForUpdate :one
SELECT * FROM commerce_us_checkouts WHERE order_id = sqlc.arg(order_id)::text FOR UPDATE;

-- name: USDCheckoutUsesVideo :one
SELECT EXISTS (
    SELECT 1 FROM commerce_us_checkouts c
    JOIN commerce_orders o USING (order_id)
    WHERE c.video_public_ids @> ARRAY[sqlc.arg(video_public_id)::text]
      AND (o.paid_at IS NOT NULL
        OR (c.closed_at IS NULL AND (c.checkout_id IS NOT NULL OR c.reserved_until >= now())))
);

-- name: SetUSDCheckoutSessionID :execrows
UPDATE commerce_us_checkouts SET checkout_id = sqlc.arg(checkout_id)::text
WHERE order_id = sqlc.arg(order_id)::text AND checkout_id IS NULL;

-- name: CloseUSDCheckout :exec
UPDATE commerce_us_checkouts SET closed_at = COALESCE(closed_at, now())
WHERE order_id = sqlc.arg(order_id)::text;

-- name: GetOwnedUSDCheckout :one
SELECT o.paid_at, c.total_cents,
       (c.closed_at IS NOT NULL OR (c.checkout_id IS NULL AND c.reserved_until <= now()))::boolean AS expired
FROM commerce_orders o JOIN commerce_us_checkouts c USING (order_id)
WHERE o.order_id = sqlc.arg(order_id)::text AND o.user_id = sqlc.arg(user_id)::uuid;

-- name: LockUSDCheckoutResidence :one
SELECT user_id FROM profile_residences WHERE user_id = sqlc.arg(user_id)::uuid FOR SHARE;

-- name: ClearUSCheckoutApplication :exec
UPDATE commerce_us_checkouts SET application = '{}'::jsonb
WHERE order_id = sqlc.arg(order_id)::text AND application <> '{}'::jsonb;

-- name: ClearExpiredUSCheckoutApplications :execrows
UPDATE commerce_us_checkouts AS c SET application = '{}'::jsonb
FROM commerce_orders AS o
WHERE c.order_id = o.order_id AND o.paid_at IS NULL AND c.application <> '{}'::jsonb
  AND (c.closed_at IS NOT NULL OR c.stripe_expires_at <= sqlc.arg(now)::timestamptz - interval '24 hours');

-- name: ClearUSCheckoutApplicationsForUser :exec
UPDATE commerce_us_checkouts AS c SET application = '{}'::jsonb
FROM commerce_orders AS o
WHERE c.order_id = o.order_id AND o.user_id = sqlc.arg(user_id)::uuid AND c.application <> '{}'::jsonb;
