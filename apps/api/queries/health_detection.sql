-- 健康情報検知に当たった申込み・回答の記録。本文は持たず、欄名・件数・レベルだけ。

-- name: UpsertHealthDetection :one
-- 同じ依頼・同じ経路で再び当たったら、内容を最新にして未確認へ戻す。
INSERT INTO health_detections (id, request_id, kind, source, fields, level, red_count, yellow_count, detected_at)
VALUES (
    sqlc.arg(id)::uuid, sqlc.arg(request_id)::uuid, sqlc.arg(kind)::text, sqlc.arg(source)::text,
    sqlc.arg(fields)::text[], sqlc.arg(level)::text,
    sqlc.arg(red_count)::integer, sqlc.arg(yellow_count)::integer, sqlc.arg(detected_at)::timestamptz)
ON CONFLICT (request_id, source) DO UPDATE SET
    fields = EXCLUDED.fields, level = EXCLUDED.level,
    red_count = EXCLUDED.red_count, yellow_count = EXCLUDED.yellow_count,
    detected_at = EXCLUDED.detected_at, checked_at = NULL, checked_by = NULL
RETURNING *;

-- name: ListHealthDetections :many
-- 一覧。all=false なら未確認だけ。依頼の表示停止・マスキングの状態を添える（本文は返さない）。
SELECT d.id, d.request_id, d.kind, d.source, d.fields, d.level, d.red_count, d.yellow_count,
       d.detected_at, d.checked_at, d.checked_by,
       r.plan, r.status AS request_status, r.health_hold_at, r.health_masked_at
FROM health_detections d
JOIN review_requests r ON r.id = d.request_id
WHERE sqlc.arg(include_checked)::boolean OR d.checked_at IS NULL
ORDER BY d.detected_at DESC
LIMIT 200;

-- name: GetHealthDetection :one
SELECT * FROM health_detections WHERE id = sqlc.arg(id)::uuid;

-- name: MarkHealthDetectionChecked :one
UPDATE health_detections
SET checked_at = COALESCE(checked_at, sqlc.arg(checked_at)::timestamptz),
    checked_by = COALESCE(checked_by, sqlc.arg(checked_by)::uuid)
WHERE id = sqlc.arg(id)::uuid
RETURNING *;

-- name: CountUncheckedHealthDetections :one
SELECT count(*)::bigint FROM health_detections WHERE checked_at IS NULL;
