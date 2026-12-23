-- name: GetUSExposureStateForUpdate :one
SELECT * FROM us_exposure_state WHERE id = 1 FOR UPDATE;

-- name: GetUSExposureState :one
SELECT * FROM us_exposure_state WHERE id = 1;

-- name: StartUSExposure :one
UPDATE us_exposure_state
SET started_at = now(), warned_at = NULL, updated_by = sqlc.arg(updated_by)::text, updated_at = now()
WHERE id = 1 AND started_at IS NULL
RETURNING *;

-- name: MarkUSExposureLimitReached :exec
UPDATE us_exposure_state SET updated_at = clock_timestamp() WHERE id = 1;

-- name: DeleteUnpaidUSExposureIntent :execrows
DELETE FROM us_exposure_intents i
USING commerce_orders o
WHERE i.order_id = o.order_id
  AND i.order_id = sqlc.arg(order_id)::text
  AND o.paid_at IS NULL;

-- name: CountUSExposureIntents :one
SELECT count(*)::bigint FROM us_exposure_intents
WHERE counted_at > sqlc.arg(since)::timestamptz;

-- name: InsertUSExposureIntent :execrows
INSERT INTO us_exposure_intents (order_id, counted_at) VALUES (sqlc.arg(order_id)::text, sqlc.arg(counted_at)::timestamptz)
ON CONFLICT (order_id) DO NOTHING;

-- name: MarkUSExposureWarned :execrows
UPDATE us_exposure_state SET warned_at = now(), updated_at = now()
WHERE id = 1;

-- name: GetUSAutoCutoffState :one
SELECT * FROM us_auto_cutoff_state WHERE id = 1;

-- name: ActivateUSAutoCutoff :one
UPDATE us_auto_cutoff_state
SET active = true, trigger_kind = sqlc.arg(trigger_kind)::text,
    reason = sqlc.arg(reason)::text, activated_at = now(),
    updated_by = sqlc.arg(updated_by)::text, updated_at = now()
WHERE id = 1
RETURNING *;

-- name: ReleaseUSAutoCutoff :one
UPDATE us_auto_cutoff_state
SET active = false, trigger_kind = '', reason = '', activated_at = NULL,
    updated_by = sqlc.arg(updated_by)::text, updated_at = now()
WHERE id = 1
RETURNING *;

-- name: InsertCostEvent :exec
INSERT INTO cost_events (kind, amount_yen)
VALUES (sqlc.arg(kind)::text, sqlc.arg(amount_yen)::numeric);

-- name: SumCostEventsSince :one
SELECT coalesce(sum(amount_yen), 0)::numeric FROM cost_events
WHERE created_at >= sqlc.arg(since)::timestamptz;

-- name: USExposureIntentExists :one
SELECT EXISTS (SELECT 1 FROM us_exposure_intents WHERE order_id = sqlc.arg(order_id)::text);

-- name: CountUnpaidUSExposureIntentsForUser :one
SELECT count(*)::bigint FROM us_exposure_intents i
JOIN commerce_orders o USING (order_id)
WHERE o.user_id = sqlc.arg(user_id)::uuid AND o.paid_at IS NULL
  AND i.counted_at > sqlc.arg(since)::timestamptz;

-- name: ListUSExposureUsers :many
SELECT o.user_id, count(*) FILTER (WHERE o.paid_at IS NULL)::bigint AS unpaid,
       count(*) FILTER (WHERE o.paid_at IS NOT NULL)::bigint AS paid
FROM us_exposure_intents i JOIN commerce_orders o USING (order_id)
WHERE i.counted_at > sqlc.arg(since)::timestamptz
GROUP BY o.user_id ORDER BY unpaid DESC, o.user_id LIMIT 10;
