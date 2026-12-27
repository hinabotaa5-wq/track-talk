-- name: ClaimMailSend :one
-- 本体 #1998: キーを claim する。新しいキー、または10分を過ぎた未送信の claim なら claimed_at を返す。
-- 送信済み・送信中（10分以内）のキーは行を返さない（呼び出し側が GetMailSend で見分ける）。
INSERT INTO mail_sends (idempotency_key) VALUES (sqlc.arg(idempotency_key))
ON CONFLICT (idempotency_key) DO UPDATE SET claimed_at = now()
WHERE mail_sends.sent_at IS NULL AND mail_sends.claimed_at < now() - interval '10 minutes'
RETURNING claimed_at;

-- name: GetMailSend :one
SELECT idempotency_key, claimed_at, sent_at FROM mail_sends WHERE idempotency_key = $1;

-- name: MarkMailSent :exec
UPDATE mail_sends SET sent_at = now() WHERE idempotency_key = $1;

-- name: ReleaseMailClaim :exec
-- 送信に失敗したら自分の claim だけを消す（その間に奪い直した別の claim は消さない）。
DELETE FROM mail_sends WHERE idempotency_key = sqlc.arg(idempotency_key) AND claimed_at = sqlc.arg(claimed_at) AND sent_at IS NULL;

-- name: DeleteOldMailSends :execrows
-- 7日より古い送信記録を消す（日次の storage cleanup）。
-- 冪等は7日間だけ。7日を超えて一度だけにしたいメールは、期間や状態をキーに含めるか、送信済み状態を本体側に残すこと。
DELETE FROM mail_sends WHERE coalesce(sent_at, claimed_at) < now() - interval '7 days';
