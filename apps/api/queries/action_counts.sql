-- name: CountPlayerActionItems :one
-- コーチタブの円ボタン（選手）に出す「自分が対応しないと進まない用事」の件数（本体 #891）。
-- 1回プランの差し戻し・支払い待ち、無料相談の提案への返事待ち、継続プランの開始手続き待ちの合計。
SELECT (
    (SELECT count(*) FROM review_requests rr
      WHERE rr.requester_id = sqlc.arg(profile_id)::uuid AND rr.status IN ('needs_info', 'awaiting_payment'))
  + (SELECT count(*) FROM support_consults sc
      WHERE sc.athlete_id = sqlc.arg(profile_id)::uuid AND sc.status = 'proposed')
  + (SELECT count(*) FROM coaching_contracts cc
      WHERE cc.requester_id = sqlc.arg(profile_id)::uuid AND cc.status = 'accepted')
  + (SELECT count(*) FROM notifications n
      WHERE n.recipient_id = sqlc.arg(profile_id)::uuid AND n.coaching_role = 'player' AND n.read_at IS NULL
        AND COALESCE(split_part(n.url, '#', 1), '') NOT IN ('/coach/contracts', '/coach/support-consults')
        AND NOT EXISTS (SELECT 1 FROM review_requests rr
          WHERE rr.requester_id = sqlc.arg(profile_id)::uuid AND rr.status IN ('needs_info', 'awaiting_payment')
            AND (rr.id = n.review_request_id OR split_part(n.url, '#', 1) = '/coaching/requests/' || rr.id::text))
        AND NOT EXISTS (SELECT 1 FROM support_consults sc
          WHERE sc.athlete_id = sqlc.arg(profile_id)::uuid AND sc.status = 'proposed'
            AND split_part(n.url, '#', 1) = '/coaching/support-consults/' || sc.id::text)
        AND NOT EXISTS (SELECT 1 FROM coaching_contracts cc
          WHERE cc.requester_id = sqlc.arg(profile_id)::uuid AND cc.status = 'accepted'
            AND split_part(n.url, '#', 1) = '/coaching/personal/' || cc.id::text)
        -- 行き先の契約がコーチの退会で消えた未読は、開いて既読にする画面が無いので数えない。
        AND NOT COALESCE(split_part(n.url, '#', 1) ~ '^/coaching/personal/[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$'
        AND NOT EXISTS (SELECT 1 FROM coaching_contracts gc
            WHERE gc.id = CASE WHEN split_part(n.url, '#', 1) ~ '^/coaching/personal/[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$'
                THEN substring(split_part(n.url, '#', 1) FROM 20)::uuid END), false))
)::bigint AS player_count;

-- name: CountCoachActionItems :one
-- コーチタブの円ボタン（コーチ）に出す件数。コーチ画面で数字バッジを持つのは対応中タイルだけなので、
-- 件数は対応中一覧（ListCoachReviewing）と同じ条件の件数だけにする（本体 #2094）。
-- 休眠中の相談・契約・無料相談や、未読のコーチング通知は数えない。数えると対応中が空でも
-- バッジが残り、開いても対応する場所が無い件数になる（2026-12-20 実購入テストで確認）。
-- 添削の clarifying（選手の確認質問への補足待ち、本体 #1181）はコーチが書く番なので、ListCoachReviewing と同じく数える。
SELECT CASE WHEN EXISTS (
    SELECT 1 FROM coach_profiles cp
    WHERE cp.profile_id = sqlc.arg(profile_id)::uuid AND cp.status = 'approved'
  ) THEN (
    SELECT count(*) FROM review_requests rr
      WHERE rr.coach_id = sqlc.arg(profile_id)::uuid AND rr.status IN ('in_review', 'needs_info', 'clarifying')
  ) ELSE 0
END::bigint AS coach_count;

-- name: CountPlayerTileItems :one
-- 選手ページ（/player）のタイル別の件数（本体 #1003）。CountPlayerActionItems（円ボタンの player_count）の
-- (a) 未対応の用事＋(b) 未読のコーチング通知を、行き先のタイルごとに分けたもの。新しい数え方は作らない。
-- (b) は CountPlayerActionItems と同じ条件（除外 URL・(a) に紐づく通知の NOT EXISTS）で残った未読だけを、
-- URL（# より前）と review_request_id で上から順に振り分ける。どれにも当たらない未読（例：/me/coaching ちょうど）は
-- どのタイルにも入らず、player_count にだけ入る。
-- プラン別（本体 #1267）：スタンダードとプレミアムを別タイルにするため、(a) の依頼は plan で、(b) の未読は
-- 依頼の plan で分け、プレミアムの分を player_premium_count に出す。依頼は review_request_id を優先し、無いときは
-- URL パス /coaching/requests/<UUID> から切り出した依頼IDで引く（本体 #2124：返金完了通知は review_request_id を
-- 持たず URL だけを持つため。表題側 refundNoticePlan と判定材料を揃える。既存の未読も遡って振り分け直される）。
-- どちらでも依頼を引けない未読（一覧パス・UUIDでないパス・実在しない依頼）は従来どおり one_time 側。
-- 不変条件：player_one_time_count +
-- player_premium_count は変更前の player_one_time_count と一致し、他のタイルの件数と player_count は変わらない。
-- クーポン（本体 #2126）：クーポン通知の未読を player_coupon_count に出す。数え方はクーポン画面を開く既読化
-- （MarkCoachingNotificationsRead）と同じ条件に揃える：パスが /me/coaching/tickets のものと、旧形 url='/me'＋
-- 表題「紹介特典：」で始まるもの。タイル合計（one_time＋premium＋personal＋support＋coupon）は、どのタイルにも
-- 入らない未読（例：/me/coaching ちょうど）の分を除き player_count と一致する。
WITH unread AS (
  SELECT u.path, u.url, u.review_request_id, u.title, rq.plan AS req_plan
    FROM (
      SELECT split_part(n.url, '#', 1) AS path, n.url, n.review_request_id, COALESCE(n.title, '') AS title,
             COALESCE(n.review_request_id,
               CASE WHEN split_part(n.url, '#', 1) ~ '^/coaching/requests/[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}(\?.*)?$'
                    THEN substring(split_part(n.url, '#', 1) FROM '^/coaching/requests/([0-9a-fA-F-]{36})')::uuid
               END) AS join_request_id
        FROM notifications n
       WHERE n.recipient_id = sqlc.arg(profile_id)::uuid AND n.coaching_role = 'player' AND n.read_at IS NULL
     AND COALESCE(split_part(n.url, '#', 1), '') NOT IN ('/coach/contracts', '/coach/support-consults')
     AND NOT EXISTS (SELECT 1 FROM review_requests rr
       WHERE rr.requester_id = sqlc.arg(profile_id)::uuid AND rr.status IN ('needs_info', 'awaiting_payment')
         AND (rr.id = n.review_request_id OR split_part(n.url, '#', 1) = '/coaching/requests/' || rr.id::text))
     AND NOT EXISTS (SELECT 1 FROM support_consults sc
       WHERE sc.athlete_id = sqlc.arg(profile_id)::uuid AND sc.status = 'proposed'
         AND split_part(n.url, '#', 1) = '/coaching/support-consults/' || sc.id::text)
     AND NOT EXISTS (SELECT 1 FROM coaching_contracts cc
       WHERE cc.requester_id = sqlc.arg(profile_id)::uuid AND cc.status = 'accepted'
         AND split_part(n.url, '#', 1) = '/coaching/personal/' || cc.id::text)
     -- CountPlayerActionItems と同じく、行き先の契約がコーチの退会で消えた未読は数えない。
     AND NOT COALESCE(split_part(n.url, '#', 1) ~ '^/coaching/personal/[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$'
        AND NOT EXISTS (SELECT 1 FROM coaching_contracts gc
            WHERE gc.id = CASE WHEN split_part(n.url, '#', 1) ~ '^/coaching/personal/[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$'
                THEN substring(split_part(n.url, '#', 1) FROM 20)::uuid END), false)
    ) u
    LEFT JOIN review_requests rq ON rq.id = u.join_request_id
), tiled AS (
  SELECT CASE
           WHEN u.path = '/me/coaching/tickets'
             OR (u.url = '/me' AND u.title LIKE '紹介特典：%') THEN 'coupon'
           WHEN u.req_plan = 'premium' THEN 'premium'
           WHEN u.review_request_id IS NOT NULL
             OR u.path = '/coaching/requests' OR starts_with(u.path, '/coaching/requests/') THEN 'one_time'
           WHEN starts_with(u.path, '/coaching/personal/') THEN 'personal'
           WHEN u.path = '/coaching/support-consults' OR starts_with(u.path, '/coaching/support-consults/') THEN 'support'
         END AS tile
    FROM unread u
)
SELECT
  ((SELECT count(*) FROM review_requests rr
     WHERE rr.requester_id = sqlc.arg(profile_id)::uuid AND rr.status IN ('needs_info', 'awaiting_payment')
       AND rr.plan IS DISTINCT FROM 'premium')
   + (SELECT count(*) FROM tiled WHERE tile = 'one_time'))::bigint AS player_one_time_count,
  ((SELECT count(*) FROM review_requests rr
     WHERE rr.requester_id = sqlc.arg(profile_id)::uuid AND rr.status IN ('needs_info', 'awaiting_payment')
       AND rr.plan = 'premium')
   + (SELECT count(*) FROM tiled WHERE tile = 'premium'))::bigint AS player_premium_count,
  ((SELECT count(*) FROM coaching_contracts cc
     WHERE cc.requester_id = sqlc.arg(profile_id)::uuid AND cc.status = 'accepted')
   + (SELECT count(*) FROM tiled WHERE tile = 'personal'))::bigint AS player_personal_count,
  ((SELECT count(*) FROM support_consults sc
     WHERE sc.athlete_id = sqlc.arg(profile_id)::uuid AND sc.status = 'proposed')
   + (SELECT count(*) FROM tiled WHERE tile = 'support'))::bigint AS player_support_count,
  (SELECT count(*) FROM tiled WHERE tile = 'coupon')::bigint AS player_coupon_count;

-- name: CountCoachFeedbackUnread :one
-- コーチ画面「感想」タイルの赤バッジ（本体 #2384）。感想が届いたときのコーチ宛てコーチング通知（行き先 /coach/feedback）の
-- 未読数。感想一覧（GET /v1/coach/feedback）の既読化（MarkCoachingNotificationsRead、role=coach、urls=['/coach/feedback']、
-- review_request_id なし）と同じ条件で数えるので、一覧を開けば 0 になる。URL は # より前で照合し、クエリ文字列付きは
-- 既読化と同じく一致しない扱い。coach_count（対応中の依頼数）には混ぜない。
SELECT count(*)::bigint AS coach_feedback_unread_count
  FROM notifications
 WHERE recipient_id = sqlc.arg(profile_id)::uuid
   AND coaching_role = 'coach'
   AND read_at IS NULL
   AND split_part(url, '#', 1) = '/coach/feedback';
