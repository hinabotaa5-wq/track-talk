-- name: CreateVideoScanState :exec
INSERT INTO video_scan_states (public_id, owner_id)
VALUES (sqlc.arg(public_id)::text, sqlc.arg(owner_id)::uuid)
ON CONFLICT (public_id) DO NOTHING;

-- name: GetVideoScanState :one
SELECT * FROM video_scan_states
WHERE public_id = sqlc.arg(public_id)::text;

-- name: UpdateVideoScanResult :execrows
UPDATE video_scan_states
SET status = sqlc.arg(status)::text,
    scanner = sqlc.arg(scanner)::text,
    detail = sqlc.arg(detail)::text,
    checked_at = now(), updated_at = now()
WHERE public_id = sqlc.arg(public_id)::text;
