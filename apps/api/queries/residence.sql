-- name: GetProfileResidence :one
SELECT * FROM profile_residences WHERE user_id = sqlc.arg(user_id)::uuid;

-- name: RecordRegistrationResidence :exec
INSERT INTO profile_residences (user_id, country, state)
VALUES (sqlc.arg(user_id)::uuid, sqlc.arg(country)::text, sqlc.narg(state)::text)
ON CONFLICT (user_id) DO NOTHING;

-- name: UpsertProfileResidence :one
-- 居住国・州の申告を保存する。再判定完了時にだけ呼び、pending を下ろす。
INSERT INTO profile_residences (user_id, country, state, reassessment_pending, declared_at, updated_at)
VALUES (sqlc.arg(user_id)::uuid, sqlc.arg(country)::text, sqlc.narg(state)::text, false, now(), now())
ON CONFLICT (user_id) DO UPDATE
SET country = EXCLUDED.country,
    state = EXCLUDED.state,
    reassessment_pending = false,
    declared_at = now(),
    updated_at = now()
RETURNING *;

-- name: MarkResidenceReassessmentPending :execrows
-- 居住国・州の変更を始めたら、再判定完了まで購入資格を停止する。
-- 行が無い（未申告）場合は何もしない。未申告は購入資格なしとして扱う。
UPDATE profile_residences
SET reassessment_pending = true, updated_at = now()
WHERE user_id = sqlc.arg(user_id)::uuid;

-- name: LatestAdultAgeAssessment :one
-- 現在の申告居住地で成年判定が済んでいるかを見る。生年月日の実値は持たない。
SELECT count(*) FROM age_assessments
WHERE user_id = sqlc.arg(user_id)::uuid
  AND declared_country = sqlc.arg(country)::text
  AND COALESCE(declared_state, '') = COALESCE(sqlc.narg(state)::text, '')
  AND result = 'adult';
