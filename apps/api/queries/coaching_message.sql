-- name: CreateCoachingMessage :one
INSERT INTO coaching_messages (id, contract_id, sender_id, sender_role, body, video_public_id, menu)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING *;

-- name: ListCoachingMessages :many
-- やりとり欄。古い順に、最大1000件。
SELECT * FROM coaching_messages
WHERE contract_id = $1
ORDER BY created_at, id
LIMIT 1000;

-- name: CountBlockedContact :exec
-- 連絡先の自動検出で止めた回数を1つ増やす。
INSERT INTO coaching_blocked_counts (contract_id, profile_id, count)
VALUES ($1, $2, 1)
ON CONFLICT (contract_id, profile_id) DO UPDATE
SET count = coaching_blocked_counts.count + 1,
    last_blocked_at = now();

-- name: RateCoachingContract :one
-- 期間が終わったものだけ、利用者が1回だけ★をつけられる。
INSERT INTO coaching_contract_ratings (contract_id, stars)
SELECT ct.id, sqlc.arg(stars)::smallint
FROM coaching_contracts ct
WHERE ct.id = sqlc.arg(contract_id) AND ct.requester_id = sqlc.arg(requester_id) AND ct.status = 'ended'
ON CONFLICT (contract_id) DO NOTHING
RETURNING *;

-- name: GetCoachingContractRating :one
SELECT * FROM coaching_contract_ratings
WHERE contract_id = $1;

-- name: GetCoachingMessageContract :one
-- 通報する1通と、その契約。
SELECT m.id, m.sender_id, m.sender_role, ct.id AS contract_id, ct.requester_id, ct.coach_id, ct.minor
FROM coaching_messages m
JOIN coaching_contracts ct ON ct.id = m.contract_id
WHERE m.id = $1;

-- name: ListContractsToPurge :many
-- 旧条件が適用される契約の文章。再同意期間と、未解決の通報・保全中は削除を待つ。
SELECT ct.id FROM coaching_contracts ct
CROSS JOIN coaching_text_retention_transition t
WHERE ct.text_retention_policy = 'legacy1y' AND now() > t.started_at + interval '30 days'
  AND ct.status IN ('ended', 'refunded')
  AND ct.text_legacy_delete_at <= now()
  AND ct.retention_hold_at IS NULL
  AND (ct.videos_purged_at IS NOT NULL OR NOT EXISTS (
          SELECT 1 FROM coaching_messages cm WHERE cm.contract_id = ct.id AND cm.video_public_id IS NOT NULL))
  AND NOT EXISTS (SELECT 1 FROM video_retention_roots v WHERE v.root_type = 'contract' AND v.id = ct.id
    AND (v.held OR GREATEST(v.player_due, v.coach_due) > now()))
  AND NOT EXISTS (SELECT 1 FROM support_fault_determinations f WHERE f.contract_id=ct.id AND f.objected_at IS NOT NULL AND f.reviewed_at IS NULL)
  AND ct.messages_purged_at IS NULL AND (ct.fulfillment_version=0 OR ct.fulfillment_state='settled')
  AND NOT EXISTS (SELECT 1 FROM coaching_consultations c WHERE c.contract_id=ct.id AND c.purged_at IS NULL AND c.text_retention_policy = 'legacy1y')
  AND NOT EXISTS (
      SELECT 1 FROM reports rp
      JOIN coaching_messages m ON m.id = rp.target_id
      WHERE rp.target_type = 'coaching_message' AND rp.status = 'open' AND m.contract_id = ct.id)
ORDER BY ct.text_legacy_delete_at
LIMIT 20;

-- name: ListContractMessageVideos :many
SELECT video_public_id::text FROM coaching_messages
WHERE contract_id = $1 AND video_public_id IS NOT NULL;

-- name: DeleteContractMessages :execrows
-- 期間が終わった契約のやり取りを消す。訳は項目行（ref_type='message'・ref_id=メッセージID）で持つため、
-- 外部キーでは消えないのでここで一緒に消す（本体 #1565）。
WITH del_translations AS (
    DELETE FROM coaching_translation_items
    WHERE ref_type = 'message' AND ref_id IN (SELECT id FROM coaching_messages WHERE contract_id = $1)
)
DELETE FROM coaching_messages WHERE coaching_messages.contract_id = $1;

-- name: MarkContractMessagesPurged :exec
UPDATE coaching_contracts
SET messages_purged_at = now()
WHERE id = $1;

-- name: CoachingVideoInUse :one
-- 非公開動画の ID がもうどこかで使われているか。ID は再生 URL に出るので、他人の動画の ID を
-- 自分のやりとりや見本動画に付けて流用（保存期間が過ぎると元の動画まで消える）させないために見る。
SELECT (EXISTS (SELECT 1 FROM review_requests WHERE video_public_id = sqlc.arg(public_id)::text)
     OR EXISTS (SELECT 1 FROM review_request_videos WHERE video_public_id = sqlc.arg(public_id)::text)
     OR EXISTS (SELECT 1 FROM review_responses WHERE demo_video_public_id = sqlc.arg(public_id)::text)
     OR EXISTS (SELECT 1 FROM coaching_messages WHERE video_public_id = sqlc.arg(public_id)::text)
     OR EXISTS (SELECT 1 FROM coaching_consultations WHERE video_public_id=sqlc.arg(public_id)::text OR answer_video_public_id=sqlc.arg(public_id)::text))::boolean AS in_use;

-- name: LockCoachingVideo :exec
SELECT pg_advisory_xact_lock(hashtext('coaching-video:' || sqlc.arg(public_id)::text));
