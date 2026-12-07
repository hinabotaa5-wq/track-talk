-- name: CreateCoachInvite :one
INSERT INTO coach_invite_codes (
    code, label, name, events, best_record, best_record_display, achievements, years, sns_urls, hitokoto,
    photo_public_id, country_code, desired_standard_price_yen, desired_premium_price_yen, created_by
) VALUES (
    sqlc.arg(code), sqlc.arg(label), sqlc.arg(name), sqlc.arg(events), sqlc.arg(best_record),
    sqlc.arg(best_record_display),
    sqlc.arg(achievements), sqlc.arg(years), sqlc.arg(sns_urls), sqlc.arg(hitokoto),
    sqlc.arg(photo_public_id), sqlc.arg(country_code), sqlc.narg(desired_standard_price_yen),
    sqlc.narg(desired_premium_price_yen), sqlc.narg(created_by)
)
RETURNING *;

-- name: ListCoachInvites :many
SELECT code, label, name, country_code, created_at, used_by, used_at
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
UPDATE coach_invite_codes
SET used_by = sqlc.arg(used_by), used_at = now()
WHERE code = sqlc.arg(code) AND used_at IS NULL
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
