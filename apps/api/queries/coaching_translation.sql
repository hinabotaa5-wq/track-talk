-- 海外コーチとのやり取りの自動翻訳（本体 #916、項目単位の状態管理は #1565）。対象はコーチの profiles.locale が 'en' のペアだけ。

-- name: GetProfileLocale :one
SELECT locale FROM profiles WHERE id = $1;

-- name: ListTranslationItems :many
-- 対象レコード（種類＋ID）の訳の項目をまとめて引く。
SELECT * FROM coaching_translation_items
WHERE ref_type = sqlc.arg(ref_type) AND ref_id = ANY(sqlc.arg(ids)::uuid[]);

-- name: GetReviewTranslation :one
SELECT * FROM review_translations WHERE request_id = $1;

-- name: ListCoachingMessageTranslations :many
SELECT * FROM coaching_message_translations WHERE message_id = ANY(sqlc.arg(ids)::uuid[]);

-- name: UpsertTranslationItem :exec
-- 1項目の訳を保存する。原文が変わった・版が古い・訳が空だった場合は同じキーを上書きする。
INSERT INTO coaching_translation_items (ref_type, ref_id, item_key, source_hash, translation, state, translation_version)
VALUES (sqlc.arg(ref_type), sqlc.arg(ref_id), sqlc.arg(item_key), sqlc.arg(source_hash), sqlc.narg(translation), sqlc.arg(state), sqlc.arg(translation_version))
ON CONFLICT (ref_type, ref_id, item_key) DO UPDATE
SET source_hash = EXCLUDED.source_hash, translation = EXCLUDED.translation, state = EXCLUDED.state,
    translation_version = EXCLUDED.translation_version, updated_at = now();

-- name: ListEnCoachReviewRequests :many
-- backfill の対象：担当コーチの locale が 'en' の添削依頼。
SELECT r.* FROM review_requests r
JOIN profiles p ON p.id = r.coach_id
WHERE p.locale = 'en'
ORDER BY r.created_at;

-- name: ListEnCoachConsultations :many
-- backfill の対象：担当コーチの locale が 'en' の送達済み追加質問。隠した・消した相談は除く。
SELECT c.* FROM coaching_consultations c
JOIN profiles p ON p.id = c.coach_id
WHERE p.locale = 'en'
  AND (c.status IN ('offered','in_review','answered','declined')
       OR (c.status IN ('expired','cancelled') AND c.offered_at IS NOT NULL))
  AND c.hidden_at IS NULL
  AND c.purged_at IS NULL
ORDER BY c.created_at;

-- name: ListEnCoachMessages :many
-- backfill の対象：契約のコーチの locale が 'en' のやりとり欄のメッセージ。
SELECT m.* FROM coaching_messages m
JOIN coaching_contracts ct ON ct.id = m.contract_id
JOIN profiles p ON p.id = ct.coach_id
WHERE p.locale = 'en'
ORDER BY m.created_at;
