-- name: CreateCoachInvite :one
INSERT INTO coach_invite_codes (
    code, label, name, events, best_record, best_record_display, achievements, years, sns_urls, hitokoto,
    photo_public_id, country_code, desired_standard_price_yen, desired_premium_price_yen, created_by,
    intended_for, intended_email, expires_at
) VALUES (
    sqlc.arg(code), sqlc.arg(label), sqlc.arg(name), sqlc.arg(events), sqlc.arg(best_record),
    sqlc.arg(best_record_display),
    sqlc.arg(achievements), sqlc.arg(years), sqlc.arg(sns_urls), sqlc.arg(hitokoto),
    sqlc.arg(photo_public_id), sqlc.arg(country_code), sqlc.narg(desired_standard_price_yen),
    sqlc.narg(desired_premium_price_yen), sqlc.narg(created_by),
    -- 新規発行の有効期限は発行から30日（本体 #1465 の180日を穴調査 2-6 で短縮）。宛先メールは必須（同 2-6）。
    sqlc.arg(intended_for), sqlc.arg(intended_email)::text, now() + interval '30 days'
)
RETURNING *;

-- name: ListCoachInvites :many
SELECT code, label, intended_for, intended_email, name, country_code, created_at, expires_at, used_by, used_at
FROM coach_invite_codes
ORDER BY created_at DESC;

-- name: CountUnusedCoachInvitesWithPhoto :one
SELECT count(*)::bigint
FROM coach_invite_codes
WHERE photo_public_id = sqlc.arg(photo_public_id) AND used_at IS NULL;

-- name: GetCoachInvite :one
SELECT * FROM coach_invite_codes
WHERE code = $1;

-- name: UseCoachInvite :one
-- 期限切れのコードは使えない（本体 #1465）。行が返らなければ、呼び出し側が GetCoachInvite で期限切れかを見分ける。
UPDATE coach_invite_codes
SET used_by = sqlc.arg(used_by), used_at = now()
WHERE code = sqlc.arg(code) AND used_at IS NULL AND expires_at > now()
RETURNING *;

-- name: AcceptCoachInvite :one
-- 承認の時点で有効なスタンダード価格があるコーチだけ、受付中で始める（本体 #1388）。
-- 価格が無ければ受付停止のまま承認し、スタンダード価格が初めて有効になった時点で受付中にする（ApplyDueCoachPrices）。
INSERT INTO coach_profiles (
    profile_id, tier, events, best_record, best_record_display, achievements, years, sns_urls, hitokoto, name,
    photo_public_id, country_code, status, on_duty, applied_at, reviewed_at
) VALUES (
    sqlc.arg(profile_id), 'coach', sqlc.arg(events), sqlc.arg(best_record), sqlc.arg(best_record_display), sqlc.arg(achievements),
    sqlc.arg(years), sqlc.arg(sns_urls), sqlc.arg(hitokoto), sqlc.arg(name),
    sqlc.arg(photo_public_id), sqlc.arg(country_code), 'approved',
    EXISTS (SELECT 1 FROM coach_prices p WHERE p.coach_id = sqlc.arg(profile_id) AND p.plan = 'standard'),
    now(), now()
)
ON CONFLICT (profile_id) DO UPDATE
SET tier = EXCLUDED.tier,
    events = EXCLUDED.events,
    best_record = EXCLUDED.best_record,
    best_record_display = EXCLUDED.best_record_display,
    achievements = EXCLUDED.achievements,
    years = EXCLUDED.years,
    sns_urls = EXCLUDED.sns_urls,
    hitokoto = EXCLUDED.hitokoto,
    name = EXCLUDED.name,
    photo_public_id = EXCLUDED.photo_public_id,
    country_code = EXCLUDED.country_code,
    status = 'approved',
    on_duty = EXCLUDED.on_duty,
    applied_at = now(),
    reviewed_at = now(),
    updated_at = now()
WHERE coach_profiles.status IN ('pending', 'rejected', 'withdrawn')
RETURNING *;

-- name: DeleteUnusedCoachInvite :one
DELETE FROM coach_invite_codes
WHERE code = sqlc.arg(code) AND used_at IS NULL
RETURNING photo_public_id;
