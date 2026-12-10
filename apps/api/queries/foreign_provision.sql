-- 海外コーチへの提供の特定同意と29条記録（本体 #1557）。

-- name: InsertForeignProvisionRecord :exec
-- 同意記録の挿入。同一の申込×コーチでは二重に作らない（冪等）。
INSERT INTO foreign_provision_records (
    id, user_id, coach_id, coach_display_name, coach_country_code,
    ref_type, ref_id, consent_version, consent_label, data_items, consented_by
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
ON CONFLICT (ref_type, ref_id, coach_id) DO NOTHING;

-- name: HasForeignProvisionConsent :one
SELECT EXISTS (
    SELECT 1 FROM foreign_provision_records
    WHERE ref_type = sqlc.arg(ref_type)::text
      AND ref_id = sqlc.arg(ref_id)::uuid
      AND coach_id = sqlc.arg(coach_id)::uuid
);

-- name: MarkForeignProvisionProvided :exec
-- 提供開始の記録。provided_at は最初の1回だけ入れ、last_provided_at は毎回進める。
-- 記録が無い（国内コーチ等）場合は何もしない。
UPDATE foreign_provision_records
SET provided_at = COALESCE(provided_at, statement_timestamp()),
    last_provided_at = statement_timestamp()
WHERE ref_type = sqlc.arg(ref_type)::text
  AND ref_id = sqlc.arg(ref_id)::uuid
  AND coach_id = sqlc.arg(coach_id)::uuid;

-- name: TouchForeignProvision :exec
-- 補足・追加質問・チャット等で新たなデータが渡ったときの最終提供の更新と項目の和集合マージ。
-- まだ提供開始前（provided_at が NULL）の記録は進めない。記録が無い場合は何もしない。
UPDATE foreign_provision_records
SET last_provided_at = statement_timestamp(),
    data_items = (
        SELECT array_agg(DISTINCT item ORDER BY item)
        FROM unnest(data_items || sqlc.arg(data_items)::text[]) AS item
    )
WHERE ref_type = sqlc.arg(ref_type)::text
  AND ref_id = sqlc.arg(ref_id)::uuid
  AND coach_id = sqlc.arg(coach_id)::uuid
  AND provided_at IS NOT NULL;

-- name: MarkForeignProvisionAccountDeleted :exec
-- 選手退会の印付け。記録自体は消さない（最後の提供から3年残す）。
UPDATE foreign_provision_records
SET account_deleted_at = COALESCE(account_deleted_at, statement_timestamp())
WHERE user_id = $1;

-- name: DeleteExpiredForeignProvisionRecords :execrows
-- 最後の提供から3年を過ぎた記録を消す。未提供の同意行は同意から3年を過ぎたら消す。
-- ちょうど3年のものは残す（境界は「過ぎたものだけ」）。
DELETE FROM foreign_provision_records
WHERE (last_provided_at IS NOT NULL AND last_provided_at < sqlc.arg(cutoff)::timestamptz)
   OR (last_provided_at IS NULL AND consented_at < sqlc.arg(cutoff)::timestamptz);

-- name: ListForeignProvisionRecords :many
-- 管理者による記録の確認。user_id か coach_id のどちらかで絞る（両方指定も可）。最大100件。
SELECT * FROM foreign_provision_records
WHERE (sqlc.narg(user_id)::uuid IS NULL OR user_id = sqlc.narg(user_id)::uuid)
  AND (sqlc.narg(coach_id)::uuid IS NULL OR coach_id = sqlc.narg(coach_id)::uuid)
ORDER BY consented_at DESC, id DESC
LIMIT 100;
