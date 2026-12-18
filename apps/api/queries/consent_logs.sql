-- name: RecordConsentLog :exec
INSERT INTO consent_logs (user_id, kind, version, language, declared_value, judgment_result, order_id)
VALUES (sqlc.arg(user_id)::uuid, sqlc.arg(kind)::text, sqlc.arg(version)::text,
        sqlc.narg(language)::text, sqlc.narg(declared_value)::jsonb,
        sqlc.narg(judgment_result)::text, sqlc.narg(order_id)::text);

-- name: LatestConsentLog :one
SELECT * FROM consent_logs
WHERE user_id = sqlc.arg(user_id)::uuid AND kind = sqlc.arg(kind)::text
ORDER BY consented_at DESC, id DESC
LIMIT 1;

-- name: RecordAgeAssessment :one
-- 生年月日の実値は受け取らない。申告国・州、基準、判定結果、方法、規約版だけを残す。
INSERT INTO age_assessments (user_id, declared_country, declared_state, threshold_age, result, method, terms_version, identifier_hash)
VALUES (sqlc.narg(user_id)::uuid, sqlc.arg(declared_country)::text, sqlc.narg(declared_state)::text,
        sqlc.arg(threshold_age)::integer, sqlc.arg(result)::text, sqlc.arg(method)::text,
        sqlc.arg(terms_version)::text, sqlc.narg(identifier_hash)::text)
RETURNING id;

-- name: ClaimRegistrationAgeAssessment :execrows
-- The signup hook attaches a recent adult decision to exactly one newly created user.
UPDATE age_assessments
SET user_id = sqlc.arg(user_id)::uuid
WHERE id = sqlc.arg(id)::bigint AND user_id IS NULL
  AND declared_country = 'US' AND declared_state = sqlc.arg(state)::text
  AND result = 'adult' AND terms_version = sqlc.arg(terms_version)::text
  AND assessed_at > sqlc.arg(since)::timestamptz;

-- name: CountRecentUnderageAssessments :one
SELECT count(*) FROM age_assessments
WHERE identifier_hash = sqlc.arg(identifier_hash)::text
  AND result = 'underage'
  AND assessed_at > sqlc.arg(since)::timestamptz;

-- name: DeleteExpiredAgeAssessmentIdentifiers :execrows
-- 再入力制限の識別子ハッシュは24時間で消す。判定記録自体（申告州・結果・日時）は残す。
UPDATE age_assessments SET identifier_hash = NULL
WHERE identifier_hash IS NOT NULL
  AND assessed_at <= sqlc.arg(cutoff)::timestamptz;

-- name: HasTranslationConsentForRefs :one
-- 翻訳同意（本体 #2023）: 選手本人の申込単位の記録が、渡した "ref_type:ref_id" のどれかにあるか。
SELECT EXISTS (
    SELECT 1 FROM consent_logs
    WHERE user_id = sqlc.arg(user_id)::uuid AND kind = 'translation' AND judgment_result = 'consented'
      AND ((declared_value ->> 'ref_type') || ':' || (declared_value ->> 'ref_id')) = ANY(sqlc.arg(refs)::text[])
)::boolean;
