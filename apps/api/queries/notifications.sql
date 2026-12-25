-- name: InsertNotification :exec
INSERT INTO notifications (id, recipient_id, kind, post_id, comment_id, application_id)
VALUES ($1, $2, $3, $4, $5, $6);

-- name: InsertReviewNotification :exec
INSERT INTO notifications (id, recipient_id, kind, review_request_id, url, coaching_role)
VALUES ($1, $2, $3, $4, $5, CASE
    WHEN $3 IN ('review_offer', 'review_offer_reminder', 'review_resubmitted',
        'review_resubmitted_after_accept', 'review_nomination_ended', 'review_clarify') THEN 'coach'
    ELSE 'player' END);

-- name: InsertRecruitmentPostNotifications :exec
INSERT INTO notifications (id, recipient_id, kind, post_id)
SELECT gen_random_uuid(), profiles.id, 'recruitment_post', sqlc.arg('post_id')::uuid
FROM profiles
WHERE profiles.id <> sqlc.arg('author_id')
  AND NOT EXISTS (
    SELECT 1 FROM notification_settings ns
    WHERE ns.profile_id = profiles.id AND ns.category = 'recruitment' AND NOT ns.in_app
  );

-- name: InsertMessageNotification :exec
-- 投稿や依頼にひもづかない知らせ。同じ場所への同じ見出しの未読があれば、新しく足さずにそれを最新にする。
WITH bumped AS (
    UPDATE notifications
    SET body = sqlc.arg('body'), created_at = now(), coaching_role = sqlc.narg('coaching_role')::text
    WHERE recipient_id = sqlc.arg('recipient_id')
      AND kind = 'message'
      AND announcement_id IS NULL
      AND title = sqlc.arg('title')
      AND url = sqlc.arg('url')
      AND read_at IS NULL
    RETURNING id
)
INSERT INTO notifications (id, recipient_id, kind, title, body, url, coaching_role)
SELECT sqlc.arg('id'), sqlc.arg('recipient_id'), 'message', sqlc.arg('title'), sqlc.arg('body'), sqlc.arg('url'), sqlc.narg('coaching_role')::text
WHERE NOT EXISTS (SELECT 1 FROM bumped);

-- name: InsertMonthlyReminderNotifications :exec
-- 月1回の記録のお知らせを、ベルで受け取る人全員に入れる。文面は本人の表示言語に合わせる。
INSERT INTO notifications (id, recipient_id, kind, title, body, url)
SELECT gen_random_uuid(), profiles.id, 'message',
    CASE WHEN profiles.locale = 'en' THEN sqlc.arg('title_en') ELSE sqlc.arg('title') END AS title,
    CASE WHEN profiles.locale = 'en' THEN sqlc.arg('body_en') ELSE sqlc.arg('body') END AS body,
    sqlc.arg('url') AS url
FROM profiles
WHERE NOT EXISTS (
    SELECT 1 FROM notification_settings ns
    WHERE ns.profile_id = profiles.id AND ns.category = 'monthly' AND NOT ns.in_app
);

-- name: ListNotificationSettings :many
SELECT category, in_app, push FROM notification_settings
WHERE profile_id = $1;

-- name: GetNotificationSetting :one
SELECT in_app, push FROM notification_settings
WHERE profile_id = $1 AND category = $2;

-- name: UpsertNotificationSetting :exec
INSERT INTO notification_settings (profile_id, category, in_app, push)
VALUES ($1, $2, $3, $4)
ON CONFLICT (profile_id, category) DO UPDATE
SET in_app = EXCLUDED.in_app,
    push = EXCLUDED.push,
    updated_at = now();

-- name: ListPushRecipients :many
-- 通知をオンにした端末があり、その種類のプッシュを受け取る人。設定の行がない人は push_default に従う。
SELECT DISTINCT ps.profile_id
FROM push_subscriptions ps
LEFT JOIN notification_settings ns
  ON ns.profile_id = ps.profile_id AND ns.category = sqlc.arg('category')
WHERE ps.profile_id <> ALL (sqlc.arg('exclude')::uuid[])
  AND COALESCE(ns.push, sqlc.arg('push_default')::boolean)
ORDER BY ps.profile_id;

-- name: ListMyNotifications :many
-- お知らせのベルは挿入時の言語で固定せず、announcements から現在の表示言語で選び直す。
SELECT
    n.id,
    n.kind,
    n.post_id,
    n.review_request_id,
    -- お知らせの行（a.id あり）は表示言語で選び、それ以外は通知の行の値。COALESCE と ::text は sqlc に
    -- 「NULL になりうる text（*string）」と推論させるための形で、announcements.title は NOT NULL なので意味は従来の CASE と同じ（本体 #2549）。
    COALESCE((CASE
        WHEN a.id IS NOT NULL AND rp.locale = 'en' AND a.title_en IS NOT NULL THEN a.title_en
        WHEN a.id IS NOT NULL THEN a.title
    END)::text, n.title) AS title,
    -- お知らせの行（a.id あり）は表示言語で選び、それ以外は通知の行の値。COALESCE と ::text は sqlc に
    -- 「NULL になりうる text（*string）」と推論させるための形で、announcements.body は NOT NULL なので意味は従来の CASE と同じ（本体 #2549）。
    COALESCE((CASE
        WHEN a.id IS NOT NULL AND rp.locale = 'en' AND a.body_en IS NOT NULL THEN a.body_en
        WHEN a.id IS NOT NULL THEN a.body
    END)::text, n.body) AS body,
    n.url,
    n.read_at,
    n.created_at,
    p.title AS post_title,
    -- 行き先の契約が消えている（契約の相手の退会で契約ごと削除された）。url が無い行は false。通知の行は消さず残し、
    -- ベル側でリンクを外して「相手は退会済み」と出す。契約は退会でしか消えない（account.sql）。
    COALESCE(split_part(n.url, '#', 1) ~ '^/coaching/personal/[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$'
        AND NOT EXISTS (SELECT 1 FROM coaching_contracts gc
            WHERE gc.id = CASE WHEN split_part(n.url, '#', 1) ~ '^/coaching/personal/[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$'
                THEN substring(split_part(n.url, '#', 1) FROM 20)::uuid END), false)::boolean AS link_gone
FROM notifications n
LEFT JOIN posts p ON p.id = n.post_id
LEFT JOIN comments c ON c.id = n.comment_id
LEFT JOIN announcements a ON a.id = n.announcement_id
LEFT JOIN profiles rp ON rp.id = n.recipient_id
WHERE n.recipient_id = sqlc.arg('recipient_id')
  AND n.coaching_role IS NULL
  AND p.deleted_at IS NULL
  AND p.hidden_at IS NULL
  AND (
    n.comment_id IS NULL
    OR (c.deleted_at IS NULL AND c.hidden_at IS NULL)
  )
ORDER BY n.created_at DESC
LIMIT sqlc.arg('limit') OFFSET sqlc.arg('offset');

-- name: CountMyNotifications :one
SELECT count(*)
FROM notifications n
LEFT JOIN posts p ON p.id = n.post_id
LEFT JOIN comments c ON c.id = n.comment_id
WHERE n.recipient_id = sqlc.arg('recipient_id')
  AND n.coaching_role IS NULL
  AND p.deleted_at IS NULL
  AND p.hidden_at IS NULL
  AND (
    n.comment_id IS NULL
    OR (c.deleted_at IS NULL AND c.hidden_at IS NULL)
  );

-- name: CountUnreadNotifications :one
SELECT count(*)
FROM notifications n
LEFT JOIN posts p ON p.id = n.post_id
LEFT JOIN comments c ON c.id = n.comment_id
WHERE n.recipient_id = sqlc.arg('recipient_id')
  AND n.coaching_role IS NULL
  AND n.read_at IS NULL
  AND p.deleted_at IS NULL
  AND p.hidden_at IS NULL
  AND (
    n.comment_id IS NULL
    OR (c.deleted_at IS NULL AND c.hidden_at IS NULL)
  );

-- name: CountUnreadNotificationsForBadge :one
-- アプリアイコンのバッジ用の未読総数（本体 #2408）。利用者が実際に既読にできる未読だけを数える。
-- ベルの未読（役割なし）はベルで既読にできるので従来どおり数える。役割付きのコーチング通知は
-- ベルに出ず、行き先の画面を開いたときにだけ既読になる（MarkCoachingNotificationsRead）ので、
-- 既読化の呼び出し（httpx の coachingReadOnSuccess）がある行き先で、受信者がその画面を開ける
-- ものだけを数える。既読化の経路がない行き先（例：/coach/payouts・/coach/support-consults・
-- /coach/contracts）や、行き先が消えた・開けなくなったもの（相手の退会で消えた個人契約、
-- 担当でなくなった依頼など）は、残っていても利用者には消せないので数えない（行は消さず、保持期間で消える）。
-- 可視性の条件は CountUnreadNotifications と同一で、coach 宛は承認済みコーチだけを数える（#1268 補足）。
-- 行き先を足したり既読化の呼び出しを変えたりしたら、ここと httpx/badge_reachable_test.go の表を一緒に直すこと。
SELECT count(*)
FROM notifications n
LEFT JOIN posts p ON p.id = n.post_id
LEFT JOIN comments c ON c.id = n.comment_id
WHERE n.recipient_id = sqlc.arg('recipient_id')
  AND n.read_at IS NULL
  AND (n.coaching_role IS DISTINCT FROM 'coach' OR EXISTS (
    SELECT 1 FROM coach_profiles cp
    WHERE cp.profile_id = sqlc.arg('recipient_id') AND cp.status = 'approved'
  ))
  AND (
    n.coaching_role IS NULL
    OR (n.coaching_role = 'coach' AND (
      -- GET /v1/coach/me（/coach・/coach/apply・/coach/reviewing）、/coach/me/prices と
      -- /coach/me/offers（/coach/price）、/coach/feedback。
      split_part(n.url, '#', 1) IN ('/coach', '/coach/apply', '/coach/reviewing', '/coach/price', '/coach/feedback')
      -- GET /v1/coach/requests/{id}：担当の依頼で、開ける状態（GetCoachReviewRequest と同じ）かつ表示停止中でない
      -- （表示停止中は既読化せずに返すため）。行き先の URL か依頼 ID のどちらかで既読になる。
      OR EXISTS (
        SELECT 1 FROM review_requests rr
        WHERE rr.id = COALESCE(n.review_request_id, CASE WHEN split_part(n.url, '#', 1) ~ '^/coach/requests/[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$'
                THEN substring(split_part(n.url, '#', 1) FROM 17)::uuid END)
          AND rr.coach_id = sqlc.arg('recipient_id')
          AND rr.status IN ('in_review', 'needs_info', 'returned', 'clarifying')
          AND rr.health_hold_at IS NULL)
      -- GET /v1/coach/support-contracts/{id}：自分が担当の契約が残っている。
      OR EXISTS (
        SELECT 1 FROM coaching_contracts sc
        WHERE sc.id = CASE WHEN split_part(n.url, '#', 1) ~ '^/coach/support-contracts/[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$'
                THEN substring(split_part(n.url, '#', 1) FROM 26)::uuid END
          AND sc.coach_id = sqlc.arg('recipient_id'))
      -- GET /v1/coaching/contracts/{id}（/coaching/personal/{id}）：コーチとして当事者の契約が残っている。
      OR EXISTS (
        SELECT 1 FROM coaching_contracts pc
        WHERE pc.id = CASE WHEN split_part(n.url, '#', 1) ~ '^/coaching/personal/[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$'
                THEN substring(split_part(n.url, '#', 1) FROM 20)::uuid END
          AND pc.coach_id = sqlc.arg('recipient_id'))
    ))
    OR (n.coaching_role = 'player' AND (
      -- GET /v1/me/coaching（/me/coaching）、GET /v1/me/coaching/coupons（/me/coaching/tickets と、旧紹介特典の /me）。
      split_part(n.url, '#', 1) IN ('/me/coaching', '/me/coaching/tickets')
      OR (n.url = '/me' AND n.title LIKE '紹介特典：%')
      -- GET /v1/coaching/requests/{id}：自分が頼んだ依頼が残っている。行き先の URL か依頼 ID のどちらかで既読になる。
      OR EXISTS (
        SELECT 1 FROM review_requests pr
        WHERE pr.id = COALESCE(n.review_request_id, CASE WHEN split_part(n.url, '#', 1) ~ '^/coaching/requests/[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$'
                THEN substring(split_part(n.url, '#', 1) FROM 20)::uuid END)
          AND pr.requester_id = sqlc.arg('recipient_id'))
      -- GET /v1/coaching/support-consults/{id}：選手として自分の相談が残っている。
      OR EXISTS (
        SELECT 1 FROM support_consults ac
        WHERE ac.id = CASE WHEN split_part(n.url, '#', 1) ~ '^/coaching/support-consults/[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$'
                THEN substring(split_part(n.url, '#', 1) FROM 28)::uuid END
          AND ac.athlete_id = sqlc.arg('recipient_id'))
      -- GET /v1/coaching/contracts/{id}（/coaching/personal/{id}）：選手として当事者の契約が残っている。
      OR EXISTS (
        SELECT 1 FROM coaching_contracts rc
        WHERE rc.id = CASE WHEN split_part(n.url, '#', 1) ~ '^/coaching/personal/[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$'
                THEN substring(split_part(n.url, '#', 1) FROM 20)::uuid END
          AND rc.requester_id = sqlc.arg('recipient_id'))
    ))
  )
  AND p.deleted_at IS NULL
  AND p.hidden_at IS NULL
  AND (
    n.comment_id IS NULL
    OR (c.deleted_at IS NULL AND c.hidden_at IS NULL)
  );

-- name: MarkNotificationRead :execrows
UPDATE notifications
SET read_at = COALESCE(read_at, now())
WHERE id = sqlc.arg('id')
  AND recipient_id = sqlc.arg('recipient_id');

-- name: MarkAllNotificationsRead :exec
UPDATE notifications
SET read_at = now()
WHERE recipient_id = $1
  AND coaching_role IS NULL
  AND read_at IS NULL;

-- name: CoachingContractNotificationRole :one
SELECT CASE WHEN coach_id = sqlc.arg('recipient_id')::uuid THEN 'coach'
            WHEN requester_id = sqlc.arg('recipient_id')::uuid THEN 'player' ELSE '' END::text AS role
FROM coaching_contracts WHERE id = sqlc.arg('contract_id')::uuid;

-- name: MarkCoachingNotificationsRead :exec
-- Only the authenticated recipient's matching role and screen; ordinary bell rows are untouched.
UPDATE notifications SET read_at = now()
WHERE recipient_id = sqlc.arg('recipient_id')::uuid
  AND coaching_role = sqlc.arg('coaching_role')::text
  AND read_at IS NULL
  AND (split_part(url, '#', 1) = ANY(sqlc.arg('urls')::text[])
       OR (url = '/me' AND title LIKE '紹介特典：%' AND '/me/coaching/tickets' = ANY(sqlc.arg('urls')::text[]))
       OR (sqlc.narg('review_request_id')::uuid IS NOT NULL
           AND review_request_id = sqlc.narg('review_request_id')::uuid));

-- name: DeleteOldNotificationsFor :exec
-- その人の古い通知を消す。読んだものは届いてから90日、読んでいないものは180日で消す(プライバシーポリシー第10条)。
DELETE FROM notifications
WHERE recipient_id = $1
  AND (
      (read_at IS NOT NULL AND created_at < now() - interval '90 days')
      OR created_at < now() - interval '180 days'
  );

-- name: DeleteOldNotifications :execrows
-- 全員の古い通知を消す。月1回のお知らせのときに流し、ベルを開かない人の通知もたまらないようにする。
DELETE FROM notifications
WHERE (read_at IS NOT NULL AND created_at < now() - interval '90 days')
   OR created_at < now() - interval '180 days';

-- name: HasRecentAnnouncementTest :one
-- 全員へのお知らせの前に、同じ文面を自分に試し送信したか（穴調査 8-4）。試し送信はベルに kind=message で入る。
SELECT EXISTS (
    SELECT 1 FROM notifications
    WHERE recipient_id = sqlc.arg('recipient_id')
      AND kind = 'message'
      AND announcement_id IS NULL
      AND title = sqlc.arg('title')
      AND body = sqlc.arg('body')
      AND url = sqlc.arg('url')
      AND created_at > now() - interval '24 hours'
)::boolean AS tested;
