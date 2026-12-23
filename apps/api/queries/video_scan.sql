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

-- name: DeleteStaleVideoScanStates :execrows
-- 動画の実体が消えたあとの検査状態を消す（日次の storage cleanup、実行プロンプト E）。
-- 状態行がない動画は「既存・JP」として配信可になる（videoDeliverable）ので、動画が残っている間は
-- 状態（clean・infected・pending）にかかわらず消さない。infected の行を消すと配信できるようになってしまうため。
-- 実体が消えた＝回収済み（cloudinary_retirements、退会の削除待ちが消化済み）か、保持期限で削除済み
-- （video_asset_deletions の deleted）。どちらも付け直しはできない。保持は mail_sends と同じく、
-- 実体が消えてから7日（状態の最終更新からも7日）。
DELETE FROM video_scan_states v
WHERE v.updated_at < now() - interval '7 days'
  AND (
    EXISTS (
        SELECT 1 FROM cloudinary_retirements r
        WHERE r.public_id = v.public_id AND r.purge_resource IS NULL
          AND r.retired_at < now() - interval '7 days'
    )
    OR EXISTS (
        SELECT 1 FROM video_asset_deletions d
        WHERE d.asset_id = v.public_id AND d.state = 'deleted'
          AND d.completed_at < now() - interval '7 days'
    )
  );
