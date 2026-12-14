-- コーチのログイン確認コード（メール）（本体 #1505）。

-- name: CoachEmailGateState :one
-- 対象コーチ（承認済み・管理者でない）か、このセッションが確認済み（確認から30日以内）かを1回で引く。
SELECT
    EXISTS (
        SELECT 1 FROM coach_profiles c JOIN profiles p ON p.id = c.profile_id
        WHERE c.profile_id = sqlc.arg(user_id)::uuid AND c.status = 'approved' AND NOT p.is_admin
    )::boolean AS target,
    EXISTS (
        SELECT 1 FROM coach_email_login_codes e
        WHERE e.user_id = sqlc.arg(user_id)::uuid AND e.session_id = sqlc.arg(session_id)::text
          AND e.verified_at IS NOT NULL AND e.verified_at > now() - interval '30 days'
    )::boolean AS verified;

-- name: CoachEmailCodeSendState :one
-- 再送の制限（そのユーザーの全セッション通算）。送信に失敗した発行（send_failed_at）は
-- 60秒の間隔にも1時間5回にも数えず、失敗込みの試行だけを別に数える（#1827）。
SELECT
    EXISTS (
        SELECT 1 FROM coach_email_login_codes
        WHERE user_id = sqlc.arg(user_id)::uuid AND send_failed_at IS NULL
          AND created_at > now() - interval '60 seconds'
    )::boolean AS too_soon,
    (SELECT count(*) FROM coach_email_login_codes
     WHERE user_id = sqlc.arg(user_id)::uuid AND send_failed_at IS NULL
       AND created_at > now() - interval '1 hour')::int AS last_hour,
    (SELECT count(*) FROM coach_email_login_codes
     WHERE user_id = sqlc.arg(user_id)::uuid
       AND created_at > now() - interval '1 hour')::int AS attempts_last_hour;

-- name: SupersedeOpenCoachEmailCodes :exec
UPDATE coach_email_login_codes SET superseded_at = now()
WHERE user_id = $1 AND session_id = $2 AND verified_at IS NULL AND superseded_at IS NULL;

-- name: InsertCoachEmailCode :exec
INSERT INTO coach_email_login_codes (id, user_id, session_id, code_digest, expires_at)
VALUES ($1, $2, $3, $4, now() + interval '10 minutes');

-- name: MarkCoachEmailCodeSendFailed :exec
-- メール送信の失敗を記録する。届かなかったコードは無効にし、再送制限には数えない印を付ける。
UPDATE coach_email_login_codes SET superseded_at = now(), send_failed_at = now()
WHERE id = $1 AND superseded_at IS NULL;

-- name: LatestCoachEmailCodeForSession :one
-- そのセッションの最新の発行。照合はこの1行だけに対して行う。
SELECT id, code_digest, attempts, verified_at, superseded_at, (expires_at > now())::boolean AS live
FROM coach_email_login_codes
WHERE user_id = $1 AND session_id = $2
ORDER BY created_at DESC
LIMIT 1
FOR UPDATE;

-- name: FailCoachEmailCode :one
-- 照合の失敗を1つ数え、5回に達したら無効にする。
UPDATE coach_email_login_codes
SET attempts = attempts + 1,
    superseded_at = CASE WHEN attempts + 1 >= 5 THEN now() ELSE superseded_at END
WHERE id = $1
RETURNING attempts;

-- name: VerifyCoachEmailCode :exec
UPDATE coach_email_login_codes SET verified_at = now()
WHERE id = $1 AND verified_at IS NULL AND superseded_at IS NULL;
