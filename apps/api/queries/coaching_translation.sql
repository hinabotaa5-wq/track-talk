-- 言語の異なるコーチとのやり取りの自動翻訳（本体 #916、項目単位の状態管理は #1565、双方向化は #1912）。
-- 対象は、コーチの登録国から決まる言語（JP=ja、それ以外=en、本体 #2097）と
-- 選手側の profiles.locale（ブラウザ言語）が異なるペア。同言語ペア（ja/ja・en/en）は対象外。
-- 選手側 locale が読めない（プロフィールが無い）場合は ja とみなす。

-- name: GetProfileLocale :one
SELECT locale FROM profiles WHERE id = $1;

-- name: GetCoachCountryCode :one
-- コーチの登録国。翻訳要否・翻訳同意枠・コーチ宛て通知の言語判定に使う（本体 #2097）。
SELECT country_code FROM coach_profiles WHERE profile_id = $1;

-- name: ListTranslationItems :many
-- 対象レコード（種類＋ID）の訳の項目をまとめて引く。
SELECT * FROM coaching_translation_items
WHERE ref_type = sqlc.arg(ref_type) AND ref_id = ANY(sqlc.arg(ids)::uuid[]);

-- name: GetReviewTranslation :one
SELECT * FROM review_translations WHERE request_id = $1;

-- name: ListCoachingMessageTranslations :many
SELECT * FROM coaching_message_translations WHERE message_id = ANY(sqlc.arg(ids)::uuid[]);

-- name: ListBackfillReviewRequests :many
-- backfill の対象：担当コーチの登録国言語と選手側の locale が異なる添削依頼。
SELECT r.* FROM review_requests r
JOIN coach_profiles cp ON cp.profile_id = r.coach_id
LEFT JOIN profiles ap ON ap.id = r.requester_id
WHERE (CASE WHEN cp.country_code = 'JP' THEN 'ja' ELSE 'en' END) <> coalesce(ap.locale, 'ja')
ORDER BY r.created_at;

-- name: ListBackfillConsultations :many
-- backfill の対象：担当コーチの登録国言語と選手側の locale が異なる送達済み追加質問。隠した・消した相談は除く。
-- requester_id が null の場合は選手側 ja とみなす（コーチ en なら対象、コーチ ja なら対象外）。
SELECT c.* FROM coaching_consultations c
JOIN coach_profiles cp ON cp.profile_id = c.coach_id
LEFT JOIN profiles ap ON ap.id = c.requester_id
WHERE (CASE WHEN cp.country_code = 'JP' THEN 'ja' ELSE 'en' END) <> coalesce(ap.locale, 'ja')
  AND (c.status IN ('offered','in_review','answered','declined')
       OR (c.status IN ('expired','cancelled') AND c.offered_at IS NOT NULL))
  AND c.hidden_at IS NULL
  AND c.purged_at IS NULL
ORDER BY c.created_at;

-- name: ListBackfillMessages :many
-- backfill の対象：契約のコーチの登録国言語と選手側の locale が異なるやりとり欄のメッセージ。
SELECT m.* FROM coaching_messages m
JOIN coaching_contracts ct ON ct.id = m.contract_id
JOIN coach_profiles cp ON cp.profile_id = ct.coach_id
LEFT JOIN profiles ap ON ap.id = ct.requester_id
WHERE (CASE WHEN cp.country_code = 'JP' THEN 'ja' ELSE 'en' END) <> coalesce(ap.locale, 'ja')
ORDER BY m.created_at;
