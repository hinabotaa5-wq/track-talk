-- name: CreateReport :one
INSERT INTO reports (id, reporter_id, target_type, target_id, reason, detail)
VALUES ($1, sqlc.arg(reporter_id)::uuid, $2, $3, $4, $5)
RETURNING id, reporter_id, target_type, target_id, reason, detail, status, created_at;

-- name: CreateGuardianReport :one
-- 保護者からの通報。保護者はアカウントを持たないので、子のアカウントで by_guardian を立てる。
INSERT INTO reports (id, reporter_id, by_guardian, target_type, target_id, reason, detail)
VALUES ($1, sqlc.arg(reporter_id)::uuid, true, 'coaching_message', $2, $3, $4)
RETURNING id, reporter_id, target_type, target_id, reason, detail, status, created_at;

-- name: CountReports :one
SELECT count(*) FROM reports;

-- name: CountOpenReports :one
-- 管理画面タブの件数は未対応数で出す（確認済みを含めると対応漏れに見えるため。本体 #1812）。
SELECT count(*) FROM reports WHERE status = 'open';

-- name: ReportExists :one
SELECT EXISTS(
    SELECT 1 FROM reports
    WHERE reporter_id = sqlc.arg(reporter_id)::uuid
      AND by_guardian = sqlc.arg(by_guardian)
      AND target_type = sqlc.arg(target_type)
      AND target_id = sqlc.arg(target_id)
)::boolean;

-- name: ListAdminReports :many
-- 先に新しい順で20件台に絞ってから表引きする。全件に6つの LEFT JOIN を当てて並べ替えると遅くなるため。
WITH recent AS (
    SELECT * FROM reports
    ORDER BY created_at DESC
    LIMIT $1 OFFSET $2
)
SELECT
    r.id,
    r.target_type,
    r.target_id,
    r.reason,
    r.detail,
    r.status,
    r.created_at,
    r.reporter_id,
    r.by_guardian,
    -- やりとり欄の通報は中身を出さず、契約の ID だけ返す（開くと記録が残る）。
    COALESCE(cm.contract_id, '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS coaching_contract_id,
    COALESCE(p.id, c.post_id, '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS post_id,
    COALESCE(p.title, ''::text)::text AS target_title,
    COALESCE(p.body, c.body, n.note, rr.good_point, pr.comment, ''::text)::text AS target_body,
    (COALESCE(p.hidden_at, c.hidden_at, n.hidden_at, rr.hidden_at, pr.hidden_at) IS NOT NULL)::boolean AS target_hidden,
    COALESCE(n.body_part, ''::text)::text AS injury_part,
    -- 対象の行が無く、その種別が退会でしか消えないもの（投稿・コメント・練習の評価。本人の削除は deleted_at を
    -- 付けるだけで行は残る）。管理画面で「退会に伴い削除」と分かるようにする。通報の記録自体は消さない。
    (CASE r.target_type
        WHEN 'post' THEN p.id IS NULL
        WHEN 'comment' THEN c.id IS NULL
        WHEN 'practice_rating' THEN pr.id IS NULL
        ELSE false
    END)::boolean AS target_withdrawn
FROM recent r
LEFT JOIN posts p ON r.target_type = 'post' AND p.id = r.target_id
LEFT JOIN comments c ON r.target_type = 'comment' AND c.id = r.target_id
LEFT JOIN injury_group_stage_log n ON r.target_type = 'injury_note' AND n.note_id = r.target_id
LEFT JOIN review_responses rr ON r.target_type = 'review_response' AND rr.request_id = r.target_id
LEFT JOIN coaching_messages cm ON r.target_type = 'coaching_message' AND cm.id = r.target_id
LEFT JOIN practice_ratings pr ON r.target_type = 'practice_rating' AND pr.id = r.target_id
ORDER BY r.created_at DESC;

-- name: ListMyReportedTargets :many
SELECT target_type, target_id
FROM reports
WHERE reporter_id = sqlc.arg(reporter_id)::uuid
  AND (
    (target_type = 'post' AND target_id = sqlc.arg(post_id)::uuid)
    OR (target_type = 'comment' AND target_id IN (SELECT c.id FROM comments c WHERE c.post_id = sqlc.arg(post_id)::uuid))
  );

-- name: CloseReport :one
-- 運営が通報の対応を終える。やりとり欄の通報は、終えるまで保存期間を過ぎても会話を消さない。
UPDATE reports
SET status = 'reviewed'
WHERE id = $1 AND status = 'open'
RETURNING id, reporter_id, target_type, target_id, reason, detail, status, created_at;
