-- A06 クーポン永続化。判定は commerce/referral_coupon.go が正本で、
-- ここは紹介者・所有者ロック下で判定してからスナップショットと
-- 追記イベントを同じトランザクションで書くためのクエリだけを持つ。

-- name: CommerceCouponLock :exec
SELECT pg_advisory_xact_lock(hashtextextended(sqlc.arg(lock_key)::text, 0));

-- name: InsertCommerceAttribution :exec
INSERT INTO commerce_referral_attributions (referee_id, referrer_id, registered_at)
VALUES (sqlc.arg(referee_id)::uuid, sqlc.arg(referrer_id)::uuid, sqlc.arg(registered_at)::timestamptz)
ON CONFLICT (referee_id) DO NOTHING;

-- name: GetCommerceAttribution :one
SELECT * FROM commerce_referral_attributions WHERE referee_id = sqlc.arg(referee_id)::uuid;

-- name: GetCommerceReferralCountByOrder :one
SELECT * FROM commerce_referral_counts WHERE order_id = sqlc.arg(order_id)::text;

-- name: InsertCommerceReferralCount :one
INSERT INTO commerce_referral_counts (
    count_id, order_id, referrer_id, referee_id, purchased_at, coupon_used, status, referral_code)
VALUES (sqlc.arg(count_id)::text, sqlc.arg(order_id)::text,
        sqlc.arg(referrer_id)::uuid, sqlc.arg(referee_id)::uuid,
        sqlc.arg(purchased_at)::timestamptz, sqlc.arg(coupon_used)::boolean,
        sqlc.arg(status)::text, sqlc.narg(referral_code)::text)
RETURNING *;

-- name: ListCommerceReferralCounts :many
SELECT * FROM commerce_referral_counts
WHERE referrer_id = sqlc.arg(referrer_id)::uuid
ORDER BY purchased_at, count_id;

-- name: UpdateCommerceReferralCountStatus :one
UPDATE commerce_referral_counts
SET status = sqlc.arg(status)::text, pair_key = sqlc.narg(pair_key)::text, updated_at = now()
WHERE count_id = sqlc.arg(count_id)::text
RETURNING *;

-- name: InsertCommerceCouponPair :one
INSERT INTO commerce_coupon_pairs (
    pair_key, referrer_id, seq, currency, face_minor, min_price_minor, discount_percent, expiry_months, formed_at)
VALUES (sqlc.arg(pair_key)::text, sqlc.arg(referrer_id)::uuid, sqlc.arg(seq)::bigint,
        sqlc.arg(currency)::text, sqlc.arg(face_minor)::bigint,
        sqlc.arg(min_price_minor)::bigint, sqlc.narg(discount_percent)::smallint, sqlc.arg(expiry_months)::integer,
        sqlc.arg(formed_at)::timestamptz)
RETURNING *;

-- name: GetCommerceCouponPairForUpdate :one
SELECT * FROM commerce_coupon_pairs WHERE pair_key = sqlc.arg(pair_key)::text FOR UPDATE;

-- name: ListCommerceCouponPairs :many
SELECT * FROM commerce_coupon_pairs
WHERE referrer_id = sqlc.arg(referrer_id)::uuid
ORDER BY seq;

-- name: UpdateCommerceCouponPairState :one
UPDATE commerce_coupon_pairs
SET active = sqlc.arg(active)::boolean, dissolved = sqlc.arg(dissolved)::boolean, updated_at = now()
WHERE pair_key = sqlc.arg(pair_key)::text
RETURNING *;

-- name: InsertCommerceCoupon :one
INSERT INTO commerce_coupons (
    coupon_id, owner_id, pair_key, currency, face_minor, min_price_minor, discount_percent, expiry_months,
    balance_minor, status, issued_at, available_at, expires_at, expiry_suspended)
VALUES (sqlc.arg(coupon_id)::text, sqlc.arg(owner_id)::uuid, sqlc.narg(pair_key)::text,
        sqlc.arg(currency)::text, sqlc.arg(face_minor)::bigint,
        sqlc.arg(min_price_minor)::bigint, sqlc.narg(discount_percent)::smallint, sqlc.arg(expiry_months)::integer,
        sqlc.arg(balance_minor)::bigint, sqlc.arg(status)::text,
        sqlc.arg(issued_at)::timestamptz, sqlc.narg(available_at)::timestamptz,
        sqlc.narg(expires_at)::timestamptz, sqlc.arg(expiry_suspended)::boolean)
RETURNING *;

-- name: GetCommerceCouponForUpdate :one
SELECT * FROM commerce_coupons WHERE coupon_id = sqlc.arg(coupon_id)::text FOR UPDATE;

-- name: GetCommerceCoupon :one
SELECT * FROM commerce_coupons WHERE coupon_id = sqlc.arg(coupon_id)::text;

-- name: ListCommerceCouponsByOwner :many
SELECT * FROM commerce_coupons
WHERE owner_id = sqlc.arg(owner_id)::uuid AND currency = sqlc.arg(currency)::text
ORDER BY expires_at NULLS LAST, coupon_id;

-- name: ListCommerceCouponsByPair :many
SELECT * FROM commerce_coupons WHERE pair_key = sqlc.arg(pair_key)::text ORDER BY coupon_id;

-- name: UpdateCommerceCoupon :one
UPDATE commerce_coupons
SET balance_minor = sqlc.arg(balance_minor)::bigint,
    status = sqlc.arg(status)::text,
    available_at = sqlc.narg(available_at)::timestamptz,
    expires_at = sqlc.narg(expires_at)::timestamptz,
    reservation_id = sqlc.narg(reservation_id)::text,
    reserved_order_id = sqlc.narg(reserved_order_id)::text,
    reserved_minor = sqlc.arg(reserved_minor)::bigint,
    reservation_ends_at = sqlc.narg(reservation_ends_at)::timestamptz,
    expiry_suspended = sqlc.arg(expiry_suspended)::boolean,
    updated_at = now()
WHERE coupon_id = sqlc.arg(coupon_id)::text
RETURNING *;

-- name: InsertCommerceCouponClockStop :one
INSERT INTO commerce_coupon_clock_stops (stop_id, coupon_id, started_at)
VALUES (sqlc.arg(stop_id)::text, sqlc.arg(coupon_id)::text, sqlc.arg(started_at)::timestamptz)
RETURNING *;

-- name: CloseCommerceCouponClockStop :execrows
UPDATE commerce_coupon_clock_stops
SET ended_at = sqlc.arg(ended_at)::timestamptz
WHERE coupon_id = sqlc.arg(coupon_id)::text AND ended_at IS NULL;

-- name: ListCommerceCouponClockStops :many
SELECT * FROM commerce_coupon_clock_stops
WHERE coupon_id = sqlc.arg(coupon_id)::text
ORDER BY started_at, stop_id;

-- name: GetCommerceCouponEventByKey :one
SELECT * FROM commerce_coupon_events WHERE idempotency_key = sqlc.arg(idempotency_key)::text;

-- name: InsertCommerceCouponEvent :one
INSERT INTO commerce_coupon_events (
    event_id, idempotency_key, coupon_id, kind, amount_minor, order_id, occurred_at)
VALUES (sqlc.arg(event_id)::text, sqlc.arg(idempotency_key)::text,
        sqlc.arg(coupon_id)::text, sqlc.arg(kind)::text,
        sqlc.arg(amount_minor)::bigint, sqlc.narg(order_id)::text,
        sqlc.arg(occurred_at)::timestamptz)
RETURNING *;

-- tick 対象: 仮確保30分を過ぎたものと、失効時刻を過ぎた利用可能クーポン。
-- 時計停止・失効停止の最終判定は commerce 側で行うため、候補は広めに取る。
-- name: ListCommerceCouponTickCandidates :many
SELECT * FROM commerce_coupons
WHERE (status = 'reserved' AND reservation_ends_at IS NOT NULL
       AND reservation_ends_at < sqlc.arg(now)::timestamptz)
   OR (status = 'available' AND expires_at IS NOT NULL
       AND expires_at < sqlc.arg(now)::timestamptz)
ORDER BY coupon_id LIMIT 500;

-- 期限前通知の候補 (30日前・7日前)。通知済みは reminded_*_at で除外する。
-- 実効期限 (時計停止込み) の最終判定は commerce 側で行う。
-- name: ListCommerceCouponsToRemind :many
SELECT * FROM commerce_coupons
WHERE status = 'available' AND expires_at IS NOT NULL AND NOT expiry_suspended
  AND expires_at <= sqlc.arg(now)::timestamptz + make_interval(days => sqlc.arg(days)::integer)
  AND (CASE WHEN sqlc.arg(days)::integer >= 30 THEN reminded_30d_at ELSE reminded_7d_at END) IS NULL
ORDER BY expires_at, coupon_id LIMIT 500;

-- name: MarkCommerceCouponReminded :execrows
UPDATE commerce_coupons
SET reminded_30d_at = CASE WHEN sqlc.arg(days)::integer >= 30 THEN sqlc.arg(now)::timestamptz ELSE reminded_30d_at END,
    reminded_7d_at = CASE WHEN sqlc.arg(days)::integer < 30 THEN sqlc.arg(now)::timestamptz ELSE reminded_7d_at END,
    updated_at = now()
WHERE coupon_id = sqlc.arg(coupon_id)::text AND status = 'available'
  AND (CASE WHEN sqlc.arg(days)::integer >= 30 THEN reminded_30d_at ELSE reminded_7d_at END) IS NULL;

-- name: CommerceReferralAlreadyCounted :one
SELECT EXISTS (SELECT FROM commerce_referral_counts a
    JOIN coaching_referral_codes c ON c.owner_id = a.referrer_id
    WHERE c.code = $1 AND a.referee_id = $2 AND a.status <> 'dissolved')::boolean;

-- name: LockUSDReferralOwner :one
SELECT owner_id FROM coaching_referral_codes WHERE code = $1 AND closed_at IS NULL
FOR NO KEY UPDATE;

-- name: CountUSDReferralCarryover :one
SELECT count(*)::int FROM commerce_referral_counts
WHERE referrer_id = $1 AND status = 'unpaired' AND purchased_at >= now() - interval '365 days';

-- name: ListPendingUSDReferralPairs :many
SELECT pair_key FROM commerce_coupon_pairs
WHERE currency = 'USD' AND NOT active AND NOT dissolved AND discount_percent = 25
ORDER BY pair_key;

-- name: ListUSDReferralOrders :many
SELECT o.* FROM commerce_referral_counts c JOIN commerce_orders o USING (order_id)
WHERE c.pair_key = $1 AND NOT o.is_test
ORDER BY o.order_id FOR UPDATE OF o;
