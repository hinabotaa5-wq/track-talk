-- name: ContractRetentionHeld :one
SELECT held FROM video_retention_holds WHERE root_type = 'contract' AND id = $1;

-- name: SetReviewRetentionHold :one
-- 運営の保全ホールドを立てる・外す。
UPDATE review_requests SET retention_hold_at = CASE WHEN sqlc.arg(hold)::bool THEN COALESCE(retention_hold_at, now()) END,
    retention_was_held = retention_was_held OR sqlc.arg(hold)::bool
WHERE id = sqlc.arg(id)
RETURNING id, retention_hold_at, videos_purged_at;

-- name: SetContractRetentionHold :one
UPDATE coaching_contracts SET retention_hold_at = CASE WHEN sqlc.arg(hold)::bool THEN COALESCE(retention_hold_at, now()) END,
    retention_was_held = retention_was_held OR sqlc.arg(hold)::bool
WHERE id = sqlc.arg(id)
RETURNING id, retention_hold_at, videos_purged_at;

-- name: ClaimContractCloseNotices :many
-- 終了の3日前に、文章とメニューの履歴を1回だけ案内する。
UPDATE coaching_contracts SET close_notice_at = now()
WHERE status = 'active' AND close_notice_at IS NULL AND ends_at > now() AND ends_at <= now() + interval '3 days'
RETURNING id, requester_id, coach_id, plan_title, ends_at;

-- name: ListDisputeRetentionTargets :many
-- チャージバック（異議の申立て）を受けた支払いから、保全ホールドを立てる対象を引く（本体 #1471）。
-- 動画添削（スタンダード・プレミアム）の支払いは依頼、サポートプランの支払いは契約。
-- 追加相談の支払いは、相談の元の依頼か契約（追加相談の動画は元の依頼・契約のホールドで止まる）。
-- 米国（USD）の注文は、取引記録の支払いから注文と同じ ID の依頼（本体 #2077。依頼を作らずに返金へ回った注文は対象なし）。
-- 動画のない支払いは対象なし。
-- 追加相談の元の依頼・契約は外部キーが無く、元が退会で消えると ID だけ残るので、いま在る行だけを引く（本体 #2344。
-- 無い依頼にホールドを立てにいって異議の通知ごと失敗させない）。依頼が消えた円の支払いは request_id が NULL になり対象なし。
SELECT 'review'::text AS target, p.request_id::uuid AS id FROM review_payments p
WHERE p.payment_intent_id = sqlc.arg(payment_intent)::text AND p.request_id IS NOT NULL
UNION
SELECT 'review'::text, r.id FROM coaching_consultations c JOIN review_requests r ON r.id = c.review_request_id
WHERE c.payment_intent_id = sqlc.arg(payment_intent)::text
UNION
SELECT 'contract'::text, p.contract_id::uuid FROM coaching_payments p
WHERE p.payment_intent_id = sqlc.arg(payment_intent)::text AND p.contract_id IS NOT NULL
UNION
SELECT 'contract'::text, ct.id FROM coaching_consultations c JOIN coaching_contracts ct ON ct.id = c.contract_id
WHERE c.payment_intent_id = sqlc.arg(payment_intent)::text
UNION
SELECT 'review'::text, r.id FROM order_records o JOIN review_requests r ON r.id::text = o.order_id
WHERE o.payment_id = sqlc.arg(payment_intent)::text
ORDER BY 1, 2;
