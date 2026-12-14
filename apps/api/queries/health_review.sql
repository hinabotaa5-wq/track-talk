-- A14 (CM-08): 健康情報審査キュー。原文は保存せずマスキング後テキストのみ。

-- name: InsertHealthReviewItem :one
INSERT INTO health_review_items (
    id, source_kind, source_id, order_id, author_id, level,
    red_count, yellow_count, masked_text, uploaded_at, review_deadline_at)
VALUES (
    sqlc.arg(id)::uuid, sqlc.arg(source_kind)::text, sqlc.arg(source_id)::text,
    sqlc.narg(order_id)::text, sqlc.arg(author_id)::uuid, sqlc.arg(level)::text,
    sqlc.arg(red_count)::integer, sqlc.arg(yellow_count)::integer,
    sqlc.arg(masked_text)::text, sqlc.arg(uploaded_at)::timestamptz,
    sqlc.arg(review_deadline_at)::timestamptz)
ON CONFLICT (source_kind, source_id) DO UPDATE SET updated_at = now()
RETURNING *;

-- name: ListHealthReviewQueue :many
-- 赤→黄、同一レベルは古い順 (commerce.ReviewQueue と同じ順序)。
SELECT * FROM health_review_items
WHERE status = 'quarantined'
ORDER BY CASE level WHEN 'red' THEN 0 ELSE 1 END, uploaded_at ASC
LIMIT 200;

-- name: ListHealthReviewItems :many
SELECT * FROM health_review_items
ORDER BY uploaded_at DESC
LIMIT 200;

-- name: GetHealthReviewItem :one
SELECT * FROM health_review_items WHERE id = sqlc.arg(id)::uuid FOR UPDATE;

-- name: DecideHealthReviewItem :one
UPDATE health_review_items
SET status = sqlc.arg(status)::text,
    decision = sqlc.arg(decision)::text,
    refund_state = sqlc.arg(refund_state)::text,
    decided_by = sqlc.arg(decided_by)::uuid,
    decided_at = sqlc.arg(decided_at)::timestamptz,
    updated_at = now()
WHERE id = sqlc.arg(id)::uuid AND status = 'quarantined'
RETURNING *;

-- name: PurgeHealthReviewItem :one
-- 削除伝播: マスキング後テキストも消し、状態だけを残す。
UPDATE health_review_items
SET masked_text = '', status = 'deleted', updated_at = now()
WHERE id = sqlc.arg(id)::uuid
RETURNING *;

-- name: ListQuarantinedHealthSourceIDs :many
SELECT source_id FROM health_review_items
WHERE source_kind = sqlc.arg(source_kind)::text
  AND status = 'quarantined'
  AND source_id = ANY(sqlc.arg(source_ids)::text[]);
