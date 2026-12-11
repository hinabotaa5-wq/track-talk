-- name: DailyUsageCollectionStart :one
SELECT started_at FROM daily_usage_collection WHERE singleton;

-- name: AdminDailyUsage :many
-- データがない日も0を返す。開始日以前は呼び出し側で除外する。
WITH days AS (
    SELECT generate_series(sqlc.arg(since)::date::timestamp,
        sqlc.arg(until)::date::timestamp, interval '1 day')::date AS day
)
SELECT d.day,
    COALESCE(sum(c.count) FILTER (WHERE c.metric = 'signup'), 0)::bigint AS signups,
    COALESCE(sum(c.count) FILTER (WHERE c.metric = 'post'), 0)::bigint AS posts,
    COALESCE(sum(c.count) FILTER (WHERE c.metric = 'comment'), 0)::bigint AS comments,
    COALESCE(sum(c.count) FILTER (WHERE c.metric = 'like'), 0)::bigint AS likes,
    COALESCE(sum(c.count) FILTER (WHERE c.metric = 'sense_note'), 0)::bigint AS sense_notes,
    COALESCE(sum(c.count) FILTER (WHERE c.metric = 'race_record'), 0)::bigint AS race_records,
    COALESCE(sum(c.count) FILTER (WHERE c.metric = 'product_review'), 0)::bigint AS product_reviews,
    COALESCE(sum(c.count) FILTER (WHERE c.metric = 'deletion'), 0)::bigint AS deletions
FROM days d
LEFT JOIN daily_usage_counts c ON c.day = d.day
GROUP BY d.day
ORDER BY d.day DESC;

-- name: DailyUsageSummary :one
-- 日次報告用の集計だけを返す。個人情報は含めない。
-- signups_yesterday は収集開始日より前なら NULL（未収集を0と混同しない）。
SELECT
    (EXISTS (SELECT 1 FROM daily_usage_collection WHERE singleton)
        AND (sqlc.arg(day)::timestamptz AT TIME ZONE 'Asia/Tokyo')::date >= (SELECT (started_at AT TIME ZONE 'Asia/Tokyo')::date
            FROM daily_usage_collection WHERE singleton)) AS signups_collected,
    COALESCE((SELECT sum(count) FROM daily_usage_counts
        WHERE day = (sqlc.arg(day)::timestamptz AT TIME ZONE 'Asia/Tokyo')::date AND metric = 'signup'), 0)::bigint AS signups_yesterday,
    (SELECT count(*) FROM review_requests
        WHERE created_at >= sqlc.arg(day_start)::timestamptz
            AND created_at < sqlc.arg(day_end)::timestamptz)::bigint AS review_requests_created_yesterday,
    (SELECT count(*) FROM review_requests
        WHERE returned_at >= sqlc.arg(day_start)::timestamptz
            AND returned_at < sqlc.arg(day_end)::timestamptz)::bigint AS review_returned_yesterday,
    (SELECT count(*) FROM review_requests
        WHERE status IN ('queued', 'offered', 'in_review'))::bigint AS review_pending,
    (SELECT count(*) FROM review_requests
        WHERE status IN ('queued', 'offered', 'in_review')
            AND due_at <= sqlc.arg(now)::timestamptz)::bigint AS review_overdue,
    (SELECT count(*) FROM review_requests
        WHERE status IN ('queued', 'offered', 'in_review')
            AND due_at > sqlc.arg(now)::timestamptz
            AND due_at <= sqlc.arg(now)::timestamptz + interval '12 hours')::bigint AS review_due_within_12h,
    (SELECT count(*) FROM coach_profiles
        WHERE status = 'pending')::bigint AS coach_applications_pending,
    (SELECT count(*) FROM coach_profiles
        WHERE status = 'approved' AND on_duty)::bigint AS coaches_on_duty;
