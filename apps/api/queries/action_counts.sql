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
            AND split_part(n.url, '#', 1) = '/coaching/personal/' || cc.id::text))
)::bigint AS player_count;

-- name: CountCoachActionItems :one
-- コーチタブの円ボタン（コーチ）に出す件数。条件は ListCoachReviewing・ListCoachConsultations・
-- コーチ画面の契約タイル（applied）と同じで、無料相談の未返信（requested のみ）だけが新規。
-- 無料相談の clarifying はコーチが確認質問を出して選手の回答待ちなので数えない（#891 補足 2026-11-17）。
-- 添削の clarifying（選手の確認質問への補足待ち、本体 #1181）はコーチが書く番なので、ListCoachReviewing と同じく数える。
SELECT CASE WHEN EXISTS (
    SELECT 1 FROM coach_profiles cp
    WHERE cp.profile_id = sqlc.arg(profile_id)::uuid AND cp.status = 'approved'
  ) THEN (
    (SELECT count(*) FROM review_requests rr
      WHERE rr.coach_id = sqlc.arg(profile_id)::uuid AND rr.status IN ('in_review', 'needs_info', 'clarifying'))
  + (SELECT count(*) FROM coaching_consultations c
      WHERE c.coach_id = sqlc.arg(profile_id)::uuid AND c.purged_at IS NULL
        AND (c.status IN ('offered', 'in_review')
             OR (c.status = 'answered' AND c.clarify_requested_at IS NOT NULL AND c.clarified_at IS NULL)))
  + (SELECT count(*) FROM coaching_contracts cc
      WHERE cc.coach_id = sqlc.arg(profile_id)::uuid AND cc.status = 'applied')
  + (SELECT count(*) FROM support_consults sc
      WHERE sc.coach_id = sqlc.arg(profile_id)::uuid AND sc.status = 'requested')
  + (SELECT count(*) FROM notifications n
      WHERE n.recipient_id = sqlc.arg(profile_id)::uuid AND n.coaching_role = 'coach' AND n.read_at IS NULL
        AND COALESCE(split_part(n.url, '#', 1), '') NOT IN ('/coach/contracts', '/coach/support-consults')
        AND NOT EXISTS (SELECT 1 FROM review_requests rr
          WHERE rr.coach_id = sqlc.arg(profile_id)::uuid
            AND rr.status IN ('in_review', 'needs_info', 'clarifying', 'returned', 'expired')
            AND (rr.id = n.review_request_id OR split_part(n.url, '#', 1) = '/coach/requests/' || rr.id::text))
        AND NOT EXISTS (SELECT 1 FROM coaching_contracts cc
          WHERE cc.coach_id = sqlc.arg(profile_id)::uuid
            AND cc.status IN ('applied', 'declined', 'cancelled', 'completed', 'ended', 'expired')
            AND split_part(n.url, '#', 1) = '/coaching/personal/' || cc.id::text)
        AND NOT EXISTS (SELECT 1 FROM coaching_consultations c
          WHERE c.coach_id = sqlc.arg(profile_id)::uuid
            AND (c.purged_at IS NOT NULL OR c.status IN ('offered', 'in_review', 'answered', 'declined', 'expired', 'cancelled'))
            AND split_part(n.url, '#', 1) = '/coach/requests/' || c.review_request_id::text))
  ) ELSE 0
END::bigint AS coach_count;

-- name: CountPlayerTileItems :one
-- 選手ページ（/player）のタイル別の件数（本体 #1003）。CountPlayerActionItems（円ボタンの player_count）の
-- (a) 未対応の用事＋(b) 未読のコーチング通知を、行き先のタイルごとに分けたもの。新しい数え方は作らない。
-- (b) は CountPlayerActionItems と同じ条件（除外 URL・(a) に紐づく通知の NOT EXISTS）で残った未読だけを、
-- URL（# より前）と review_request_id で上から順に振り分ける。どれにも当たらない未読（例：/me/coaching ちょうど）は
-- どのタイルにも入らず、player_count にだけ入る。チケットに (a) は無い。
-- プラン別（本体 #1267）：スタンダードとプレミアムを別タイルにするため、(a) の依頼は plan で、(b) の未読は
-- review_request_id から引けた依頼の plan で分け、プレミアムの分を player_premium_count に出す。依頼を引けない未読
-- （review_request_id が無い・パスだけの通知）は従来どおり one_time 側。不変条件：player_one_time_count +
-- player_premium_count は変更前の player_one_time_count と一致し、他のタイルの件数と player_count は変わらない。
WITH unread AS (
  SELECT split_part(n.url, '#', 1) AS path, n.review_request_id, COALESCE(n.title, '') AS title, rq.plan AS req_plan
    FROM notifications n
    LEFT JOIN review_requests rq ON rq.id = n.review_request_id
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
), tiled AS (
  SELECT CASE
           WHEN u.req_plan = 'premium' THEN 'premium'
           WHEN u.review_request_id IS NOT NULL
             OR u.path = '/coaching/requests' OR starts_with(u.path, '/coaching/requests/') THEN 'one_time'
           WHEN starts_with(u.path, '/coaching/personal/') THEN 'personal'
           WHEN u.path = '/coaching/support-consults' OR starts_with(u.path, '/coaching/support-consults/') THEN 'support'
           WHEN u.path = '/me/coaching/tickets' OR (u.path = '/me' AND starts_with(u.title, '紹介特典：')) THEN 'ticket'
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
  (SELECT count(*) FROM tiled WHERE tile = 'ticket')::bigint AS player_ticket_count;
