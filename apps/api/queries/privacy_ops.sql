-- name: CreatePrivacyRightsRequest :one
INSERT INTO privacy_rights_requests (id, user_id, kind, detail)
VALUES (sqlc.arg(id)::uuid, sqlc.arg(user_id)::uuid,
        sqlc.arg(kind)::text, sqlc.arg(detail)::text)
RETURNING *;

-- name: ListMyPrivacyRightsRequests :many
SELECT * FROM privacy_rights_requests
WHERE user_id = sqlc.arg(user_id)::uuid
ORDER BY received_at DESC, id DESC
LIMIT 50;

-- name: GetPrivacyRightsRequest :one
SELECT * FROM privacy_rights_requests
WHERE anonymized_at IS NULL AND id = sqlc.arg(id)::uuid;

-- name: ListAdminPrivacyRightsRequests :many
SELECT * FROM privacy_rights_requests WHERE anonymized_at IS NULL
ORDER BY received_at DESC, id DESC
LIMIT 100;

-- name: AppealPrivacyRightsRequest :execrows
UPDATE privacy_rights_requests
SET status = 'appealed', appeal_received_at = now(), updated_at = now()
WHERE id = sqlc.arg(id)::uuid
  AND user_id = sqlc.arg(user_id)::uuid
  AND status = 'denied'
  AND appeal_received_at IS NULL;

-- name: DenyPrivacyRightsRequest :execrows
UPDATE privacy_rights_requests
SET status = 'denied', denial_note = sqlc.arg(denial_note)::text,
    denied_at = now(), updated_at = now(),
    appeal_decided_at = CASE WHEN status = 'appealed' THEN now() ELSE appeal_decided_at END
WHERE id = sqlc.arg(id)::uuid
  AND status IN ('received', 'processing', 'appealed');

-- name: ProcessingPrivacyRightsRequest :execrows
UPDATE privacy_rights_requests
SET status = 'processing', updated_at = now()
WHERE id = sqlc.arg(id)::uuid AND status = 'received';

-- name: ExtendPrivacyRightsRequest :execrows
UPDATE privacy_rights_requests
SET extended = true, reminded_deadline = NULL, overdue_notified_deadline = NULL, updated_at = now()
WHERE id = sqlc.arg(id)::uuid
  AND status IN ('received', 'processing')
  AND NOT extended
  AND received_at + interval '45 days' > sqlc.arg(now)::timestamptz;

-- name: CompletePrivacyRightsRequest :execrows
UPDATE privacy_rights_requests
SET status = 'completed', completed_at = now(), updated_at = now(),
    appeal_decided_at = CASE WHEN status = 'appealed' THEN now()
                             ELSE appeal_decided_at END
WHERE id = sqlc.arg(id)::uuid
  AND status IN ('received', 'processing', 'appealed');

-- name: CreatePrivacyPropagationRecord :one
INSERT INTO privacy_propagation_records
    (request_id, target, vendor_name, executor, method, completed_at,
     legal_hold_reason, legal_hold_until)
VALUES (sqlc.arg(request_id)::uuid, sqlc.arg(target)::text,
        sqlc.arg(vendor_name)::text, sqlc.arg(executor)::text,
        sqlc.arg(method)::text, sqlc.narg(completed_at)::timestamptz,
        sqlc.arg(legal_hold_reason)::text,
        sqlc.narg(legal_hold_until)::date)
RETURNING *;

-- name: ListPrivacyPropagationRecords :many
SELECT * FROM privacy_propagation_records
WHERE request_id = sqlc.arg(request_id)::uuid
ORDER BY target, id;

-- name: SuppressPromotionalEmail :exec
INSERT INTO promotional_email_suppressions
    (recipient_hash, user_id, stopped_at, retain_until)
VALUES (sqlc.arg(recipient_hash)::text, sqlc.narg(user_id)::uuid,
        now(), sqlc.arg(retain_until)::date)
ON CONFLICT (recipient_hash) DO UPDATE
SET user_id = COALESCE(EXCLUDED.user_id, promotional_email_suppressions.user_id),
    retain_until = GREATEST(promotional_email_suppressions.retain_until, EXCLUDED.retain_until);

-- name: IsPromotionalEmailSuppressed :one
SELECT EXISTS (
    SELECT 1 FROM promotional_email_suppressions
    WHERE recipient_hash = sqlc.arg(recipient_hash)::text
);

-- 配信停止はアドレス単位だけでなく user_id 単位でも引く（M-13）。
-- メールアドレスを変更しても、同じ利用者の停止が外れないようにする。
-- name: IsPromotionalEmailSuppressedForUser :one
SELECT EXISTS (
    SELECT 1 FROM promotional_email_suppressions
    WHERE recipient_hash = sqlc.arg(recipient_hash)::text
       OR (sqlc.narg(user_id)::uuid IS NOT NULL AND user_id = sqlc.narg(user_id)::uuid)
);

-- name: ListPrivacyNoticeCandidates :many
-- 通常の最短期限の7日前から。本文・利用者IDを通知処理に渡さない。
SELECT id, kind, status, received_at, extended, appeal_received_at,
       reminded_deadline, overdue_notified_deadline
FROM privacy_rights_requests
WHERE status IN ('received','processing','appealed')
  AND received_at <= sqlc.arg(as_of)::timestamptz - interval '38 days'
ORDER BY received_at, id;

-- name: MarkPrivacyDeadlineNotice :exec
UPDATE privacy_rights_requests
SET reminded_deadline = CASE WHEN NOT sqlc.arg(overdue)::boolean THEN sqlc.arg(deadline)::timestamptz ELSE reminded_deadline END,
    overdue_notified_deadline = CASE WHEN sqlc.arg(overdue)::boolean THEN sqlc.arg(deadline)::timestamptz ELSE overdue_notified_deadline END
WHERE id = sqlc.arg(id)::uuid AND status = sqlc.arg(status)::text AND extended = sqlc.arg(extended)::boolean
  AND appeal_received_at IS NOT DISTINCT FROM sqlc.narg(appeal_received_at)::timestamptz;

-- name: AnonymizePrivacyRequests :one
SELECT anonymize_privacy_requests(sqlc.arg(as_of)::timestamptz)::bigint AS affected;

-- name: ListPrivacyReceiptCandidates :many
-- 現在の局面の受付から14日以内だけ、アプリ内通知を再確認する。
SELECT id, kind, received_at, extended, appeal_received_at
FROM privacy_rights_requests
WHERE status IN ('received','processing','appealed')
  AND coalesce(appeal_received_at,received_at) BETWEEN sqlc.arg(as_of)::timestamptz - interval '336 hours' AND sqlc.arg(as_of)::timestamptz;
