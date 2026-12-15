-- 海外コーチとのやり取りの自動翻訳（本体 #916、項目単位の状態管理は #1565）。対象はコーチの profiles.locale が 'en' のペアだけ。
-- 選手側 locale も 'en' のペアは対象外（本体 #1897）。backfill の一覧はコーチ側だけで集め、選手側の除外は Go 側で行う。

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
