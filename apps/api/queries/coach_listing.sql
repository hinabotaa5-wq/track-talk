-- name: ListCoachListingCandidates :many
-- 特集コーチの掲載候補。承認済み・特集指定ありだけを返す。
-- active_singles は対応中の単発依頼数 (offered / in_review / clarifying / needs_info)。
SELECT
    c.profile_id,
    c.reviewed_at,
    c.on_duty,
    c.capacity_limit,
    c.is_featured,
    c.featured_order,
    EXISTS (SELECT 1 FROM coach_prices p
            WHERE p.coach_id = c.profile_id AND p.plan = 'standard') AS standard_price_set,
    EXISTS (SELECT 1 FROM coach_prices p
            WHERE p.coach_id = c.profile_id AND p.plan = 'premium') AS premium_price_set,
    (SELECT count(*) FROM review_requests rr
     WHERE rr.coach_id = c.profile_id
       AND rr.status IN ('offered', 'in_review', 'clarifying', 'needs_info'))::int AS active_singles
FROM coach_profiles c
WHERE c.status = 'approved' AND c.is_featured AND NOT c.is_test
ORDER BY c.featured_order ASC, c.profile_id ASC;

-- name: InsertCoachListingSnapshot :exec
INSERT INTO coach_listing_snapshots
    (snapshot_date, country, coach_id, position, sellable, capacity_full, active_singles, capacity_limit)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (snapshot_date, country, coach_id) DO NOTHING;

-- name: ListCoachListingSnapshot :many
SELECT * FROM coach_listing_snapshots
WHERE snapshot_date = $1 AND country = $2
ORDER BY position ASC;

-- name: SetCoachCapacityLimit :one
UPDATE coach_profiles
SET capacity_limit = sqlc.narg(capacity_limit),
    updated_at = now()
WHERE profile_id = sqlc.arg(profile_id)
RETURNING *;
