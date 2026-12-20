-- name: GetProfileByID :one
-- ほぼ全リクエストで呼ぶので、既存の行を更新せずに読むだけにする（行ロックや dead tuple を作らない）。
SELECT * FROM profiles WHERE id = $1;

-- name: EnsureProfile :one
-- 退会したアカウントでは作らない（行が返らない）。
INSERT INTO profiles (id)
SELECT sqlc.arg(id)::uuid
WHERE NOT EXISTS (SELECT 1 FROM deleted_accounts d WHERE d.id = sqlc.arg(id)::uuid)
ON CONFLICT (id) DO UPDATE
SET updated_at = profiles.updated_at
RETURNING *;

-- name: EnsureProfileWithLocale :one
-- 登録時の表示言語（user_metadata.locale）を初期値にして作る（英語化 R-23）。
-- 既存行の locale は変えない。退会したアカウントでは作らない。
INSERT INTO profiles (id, locale)
SELECT sqlc.arg(id)::uuid, sqlc.arg(locale)::text
WHERE NOT EXISTS (SELECT 1 FROM deleted_accounts d WHERE d.id = sqlc.arg(id)::uuid)
ON CONFLICT (id) DO UPDATE
SET updated_at = profiles.updated_at
RETURNING *;

-- name: UpdateProfile :one
-- locale は送らなければそのまま、送ったら ja / en だけ受け付ける（判定はハンドラ側）。
-- 生まれた年（本体 #1045）は、年の情報（birth_year か birth_month）がまだない人だけが一度だけ登録できる。
-- 送ったのに年の情報がすでにあるときは行を返さない（ハンドラが 409 にする）。
UPDATE profiles
SET events = COALESCE(sqlc.narg(events)::text[], events),
    event = CASE WHEN sqlc.narg(events)::text[] IS NOT NULL THEN (sqlc.narg(events)::text[])[1] ELSE event END,
    locale = COALESCE(sqlc.narg(locale)::text, locale),
    birth_year = COALESCE(sqlc.narg(birth_year)::int, birth_year),
    updated_at = now()
WHERE id = $1
  AND (sqlc.narg(birth_year)::int IS NULL OR (birth_year IS NULL AND birth_month IS NULL))
RETURNING *;

-- name: UpdateProfileLocale :one
-- 表示言語だけを変える（本体 #535）。他の項目には触れない。
UPDATE profiles
SET locale = $2,
    updated_at = now()
WHERE id = $1
RETURNING *;

-- name: SetUsAdultAssessed :execrows
-- 米国居住で成人判定済みかどうかを写す。日本へ変更したら false に戻す。
UPDATE profiles SET us_adult_assessed = $2 WHERE id = $1;
