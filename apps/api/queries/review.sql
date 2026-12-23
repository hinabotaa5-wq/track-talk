-- name: UpdateCoachDuty :one
-- 承認済みのコーチだけが受付中にできる。
UPDATE coach_profiles
SET on_duty = sqlc.arg(on_duty),
    daily_cap = sqlc.arg(daily_cap),
    updated_at = now()
WHERE profile_id = sqlc.arg(profile_id)
  AND status = 'approved'
RETURNING *;

-- name: CountCoachReturnedReviews :one
-- コーチ本人が今までに返却した1回プランの依頼の数（コーチ画面の表示用）。
-- returned_at は返却時に入り、その後の追加質問（clarifying）でも消えないので、これを完了の目印にする。
-- 期限切れ・辞退・対応中・差し戻し中は returned_at が無いので数えない。表示以外には使わない。
SELECT count(*) FROM review_requests
WHERE coach_id = $1 AND returned_at IS NOT NULL;

-- name: CreateReviewRequest :one
-- status は queued（支払いなしのデモ版）か awaiting_payment（支払いが届いたら queued になる）。
-- plan はスタンダード（standard）かプレミアム（premium、本体 #1053）。プレミアムの動画は review_request_videos に持ち、video_public_id は NULL。
INSERT INTO review_requests (id, requester_id, tier, event, focus, video_public_id, due_at, status, question, requested_coach_id, requested_coach_name, base_price_yen, use_tickets, pb, goal_time, wind_speed, body_condition, coupon_discount_yen, plan, focus_note, subject_description, events, answer_min_length_version)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23)
RETURNING *;

-- name: ListMyReviewRequests :many
SELECT * FROM review_requests
WHERE requester_id = $1
ORDER BY created_at DESC
LIMIT $2 OFFSET $3;

-- name: CountMyReviewRequests :one
SELECT count(*) FROM review_requests
WHERE requester_id = $1;

-- name: GetReviewRequest :one
SELECT * FROM review_requests
WHERE id = $1;

-- name: MarkReviewAthleteOpened :exec
-- 選手本人が、回答の届いた依頼詳細を開いた印（本体 #2095）。一覧の「開封済み」に使う。
-- 回答前（添削中など）の閲覧では付けない。最初の1回だけ入れる。
UPDATE review_requests
SET athlete_opened_at = now()
WHERE id = $1 AND requester_id = $2 AND health_hold_at IS NULL
  AND status IN ('returned', 'clarifying')
  AND athlete_opened_at IS NULL;

-- name: LockReviewRequest :one
SELECT * FROM review_requests WHERE id = $1 FOR UPDATE;

-- name: LockReviewAssignment :exec
-- 割り当ては1つずつ行い、同じコーチに上限を超えて回さないようにする。
SELECT pg_advisory_xact_lock(7351002);

-- name: ListQueuedReviewRequests :many
SELECT id FROM review_requests
WHERE status = 'queued' AND health_hold_at IS NULL
  AND due_at > now()
ORDER BY created_at
LIMIT 50;

-- name: LockQueuedReviewRequest :one
SELECT * FROM review_requests
WHERE id = $1
  AND status = 'queued' AND health_hold_at IS NULL
  AND due_at > now()
FOR UPDATE;

-- name: PickCoachForRequest :one
-- 種目が合う受付中のコーチのうち、最後の割り当てが一番古い人。
-- おまかせ割当の候補は国内コーチだけ（本体 #1557）。海外コーチへの提供は担当コーチを
-- 特定した同意が前提なので、同意していない海外コーチへ自動割当しない。
SELECT c.profile_id
FROM coach_profiles c
WHERE c.status = 'approved'
  AND c.on_duty
  AND NOT c.is_test
  AND c.country_code = 'JP'
  AND c.tier = sqlc.arg(tier)
  AND (sqlc.narg(requested_coach_id)::uuid IS NULL OR c.profile_id = sqlc.narg(requested_coach_id)::uuid)
  AND sqlc.arg(event)::text = ANY (c.events)
  AND c.profile_id <> sqlc.arg(requester_id)
ORDER BY c.last_offered_at NULLS FIRST, c.applied_at
LIMIT 1 FOR NO KEY UPDATE;

-- name: TouchCoachOffered :exec
UPDATE coach_profiles
SET last_offered_at = now()
WHERE profile_id = $1;

-- name: ExpireOverdueReviewRequests :many
-- 返却の目安を過ぎた依頼を expired にする。添削中だった依頼はコーチを残し、遵守率に使う。
WITH target AS (
    SELECT id, status AS old_status
    FROM review_requests
    WHERE status IN ('queued', 'offered', 'in_review') AND health_hold_at IS NULL
      AND due_at <= now()
    FOR UPDATE
), overdue AS (
    UPDATE review_requests r
    SET status = 'expired',
        coach_id = CASE WHEN target.old_status = 'in_review' THEN r.coach_id END,
        timed_out_at = CASE WHEN target.old_status = 'in_review' THEN now() END,
        updated_at = now()
    FROM target
    WHERE r.id = target.id
    RETURNING r.id, r.requester_id, r.coach_id, r.requested_coach_id, target.old_status, r.plan
), closed AS (
    UPDATE review_offers o
    SET result = 'expired',
        answered_at = now()
    FROM overdue
    WHERE o.request_id = overdue.id
      AND o.result IS NULL
)
SELECT id, requester_id, coach_id, requested_coach_id, old_status, plan FROM overdue;

-- name: CountOnDutyCoaches :one
SELECT count(*) FROM coach_profiles c
WHERE c.status = 'approved'
  AND c.on_duty
  AND NOT c.is_test
  AND c.tier = sqlc.arg(tier)
  AND sqlc.arg(event)::text = ANY (c.events)
  AND c.profile_id <> sqlc.arg(requester_id);

-- name: ListCoachReviewing :many
-- 確認質問への補足待ち（clarifying、本体 #1181）も、コーチが書く番なので対応中に出す。
SELECT * FROM review_requests
WHERE coach_id = sqlc.arg(coach_id)::uuid
  AND status IN ('in_review', 'needs_info', 'clarifying')
ORDER BY due_at;

-- name: ListCoachCompleted :many
-- コーチの履歴（本体 #1014）。返却済み（returned）と補足回答待ち（clarifying）を、返却の新しい順に最大100件。
SELECT * FROM review_requests
WHERE coach_id = sqlc.arg(coach_id)::uuid
  AND status IN ('returned', 'clarifying')
ORDER BY returned_at DESC NULLS LAST, id DESC
LIMIT 100;

-- name: LockReviewRequester :exec
-- 同じ人の依頼の作成を1つずつにする。「同意待ちの18歳未満は1本目まで」の確認と作成のあいだに、別の作成を割り込ませない。
SELECT pg_advisory_xact_lock(hashtext('review_requester:' || sqlc.arg(requester_id)::uuid::text));

-- name: ListReviewNominees :many
-- 動画添削で選べるコーチ。受付中で、担当種目・報酬口座の条件を満たす人。
-- 海外コーチは運営が Wise で送金するため、Stripe の口座状態を条件にしない (本体 #1155)。
-- 並びは人気や実績によらず日替わり(コーチの ID と今日の日付から決める)にし、全員が上に来る日が同じように回る。
SELECT c.profile_id, COALESCE(NULLIF(c.name, ''), 'コーチ')::text AS name, c.events, c.years, c.best_record, c.achievements, c.photo_public_id, c.country_code, c.is_test
FROM coach_profiles c
WHERE c.status = 'approved'
  AND c.on_duty
  -- 受付可能な海外コーチの国は当面 US と GB のみ（本体 #1557）。それ以外の国の制度説明を
  -- 用意するまで指名候補に出さない（fail closed）。
  AND c.country_code IN ('JP', 'US', 'GB')
  -- テスト用コーチは運営（admin）の指名候補にだけ出し、口座未登録でも申込みテストができる（本体 #2101）。
  AND (NOT c.is_test OR EXISTS (SELECT 1 FROM profiles p WHERE p.id = sqlc.arg(requester_id) AND p.is_admin))
  AND (NOT sqlc.arg(payments)::boolean OR c.payouts_enabled OR c.country_code <> 'JP' OR c.is_test)
  AND c.tier = sqlc.arg(tier)
  AND (sqlc.narg(requested_coach_id)::uuid IS NULL OR c.profile_id = sqlc.narg(requested_coach_id)::uuid)
  AND sqlc.arg(event)::text = ANY (c.events)
  AND c.profile_id <> sqlc.arg(requester_id)
ORDER BY md5(c.profile_id::text || extract(epoch FROM sqlc.arg(day_start)::timestamptz)::bigint::text)
LIMIT 200;

-- name: RequestReviewInfo :one
-- 担当のコーチが、返却期限までに相談内容の補足を1回だけ求める。
-- 差し戻す前の状態を info_from_status に残す（SET の右辺の status は更新前の値）。
UPDATE review_requests
SET status = 'needs_info',
    info_request = sqlc.arg(body)::text,
    info_reason = sqlc.narg(reason)::text,
    info_requested_at = now(),
    info_from_status = status,
    resubmit_by = sqlc.arg(resubmit_by)::timestamptz,
    updated_at = now()
WHERE id = sqlc.arg(id)
  AND coach_id = sqlc.arg(coach_id)::uuid
  AND health_hold_at IS NULL
  AND status = 'in_review'
  AND info_requested_at IS NULL
  AND due_at > now()
RETURNING *;

-- name: ResubmitReviewRequest :one
-- 依頼者が、差し戻された依頼の相談内容を直して（動画は差し替えてもよい）再提出する。再提出期限までに1回だけ。
-- 返却期限は再提出から48時間に数え直し、差し戻す前の状態（引受前・引受後）に戻す。
UPDATE review_requests
SET status = 'in_review',
    original_question = question,
    question = sqlc.arg(question)::text,
    video_public_id = COALESCE(sqlc.narg(video_public_id)::text, video_public_id),
    video_replaced = (sqlc.narg(video_public_id)::text IS NOT NULL AND sqlc.narg(video_public_id)::text IS DISTINCT FROM video_public_id),
    due_at = statement_timestamp() + interval '48 hours',
    resubmitted_at = now(),
    reminder_12h_at = NULL,
    reminder_4h_at = NULL,
    updated_at = now()
WHERE id = sqlc.arg(id)
  AND requester_id = sqlc.arg(requester_id)
  AND health_hold_at IS NULL
  AND status = 'needs_info'
  AND resubmit_by > now()
RETURNING *;

-- name: ExpireUnresubmittedReviewRequests :many
-- 再提出期限までに再提出がなかった差し戻しを終える。既存の期限切れと同じく expired にし、
-- 支払いの取り消し・返金は tick の既存の処理が行う。返事待ちのままの打診も閉じる。
WITH target AS (
    SELECT id, info_from_status
    FROM review_requests
    WHERE status = 'needs_info' AND health_hold_at IS NULL
      AND resubmit_by <= now()
    FOR UPDATE
), ended AS (
    UPDATE review_requests r
    SET status = 'expired',
        updated_at = now()
    FROM target
    WHERE r.id = target.id
    RETURNING r.id, r.requester_id, r.coach_id, target.info_from_status
), closed AS (
    UPDATE review_offers o
    SET result = 'expired',
        answered_at = now()
    FROM ended
    WHERE o.request_id = ended.id
      AND o.result IS NULL
)
SELECT id, requester_id, coach_id, info_from_status FROM ended;

-- name: WithdrawReviewRequest :one
-- 担当のコーチが、引き受けた依頼を返却する前に辞退する。添削中か、引受後に差し戻して再提出を待っている間に限る。
-- その場で expired にし、支払いの取り消し・返金は既存の期限切れと同じく tick が行う。別のコーチには回さない。
-- 辞退した時の状態を withdrawn_from_status に残す（SET の右辺の status は更新前の値）。
UPDATE review_requests
SET status = 'expired',
    withdrawn_at = now(),
    withdrawn_by = sqlc.arg(coach_id)::uuid,
    withdrawn_from_status = status,
    withdraw_reason = sqlc.narg(reason)::text,
    return_reason = sqlc.arg(return_reason)::text,
    updated_at = now()
WHERE id = sqlc.arg(id)
  AND coach_id = sqlc.arg(coach_id)::uuid
  AND health_hold_at IS NULL
  AND (status = 'in_review' OR (status = 'needs_info' AND info_from_status = 'in_review'))
  AND returned_at IS NULL
  AND due_at > statement_timestamp()
RETURNING *;

-- name: AssignReviewRequest :one
-- The transaction that assigns the coach also makes the request visible in their queue.
UPDATE review_requests r
SET status = 'in_review',
    coach_id = sqlc.arg(coach_id)::uuid,
    assigned_at = statement_timestamp(),
    due_at = statement_timestamp() + interval '48 hours',
    updated_at = statement_timestamp()
WHERE id = sqlc.arg(id) AND status = 'queued' AND health_hold_at IS NULL
  AND EXISTS (
      SELECT 1 FROM coach_profiles c
      WHERE c.profile_id = sqlc.arg(coach_id)::uuid AND c.status = 'approved'
      FOR NO KEY UPDATE
  )
RETURNING *;

-- name: StartReviewWork :one
UPDATE review_requests
SET started_at = COALESCE(started_at, statement_timestamp()),
    updated_at = statement_timestamp()
WHERE id = sqlc.arg(id)
  AND coach_id = sqlc.arg(coach_id)::uuid
  AND health_hold_at IS NULL
  AND status = 'in_review'
  AND due_at > statement_timestamp()
RETURNING *;

-- name: CancelUnstartedReview :one
UPDATE review_requests
SET status = 'expired', canceled_at = statement_timestamp(), updated_at = statement_timestamp()
WHERE id = sqlc.arg(id)
  AND requester_id = sqlc.arg(requester_id)::uuid
  AND health_hold_at IS NULL
  AND started_at IS NULL
  AND ((status = 'in_review' AND due_at > statement_timestamp())
    OR (status = 'needs_info' AND resubmit_by > statement_timestamp())
    OR status = 'awaiting_payment')
RETURNING *;

-- name: PauseCoachAfterReviewTimeout :exec
UPDATE coach_profiles SET on_duty = false, updated_at = now() WHERE profile_id = $1;

-- name: ListRecentReviewOutcomes :many
SELECT id, timed_out_at FROM review_requests
WHERE coach_id = $1 AND (timed_out_at IS NOT NULL OR returned_at IS NOT NULL)
ORDER BY COALESCE(timed_out_at, returned_at) DESC, id DESC
LIMIT 4;

-- reminder_12h_at は列名が旧仕様（24時間期限時代）の名残で、48時間化以降は「残り24時間リマインド送信済み」の印として使う（rename しない決定。Issue #1438 補足1）。
-- name: ClaimReviewDueReminders :many
UPDATE review_requests
SET reminder_12h_at = CASE WHEN sqlc.arg(hours_left)::int = 24 THEN now() ELSE reminder_12h_at END,
    reminder_4h_at = CASE WHEN sqlc.arg(hours_left)::int = 4 THEN now() ELSE reminder_4h_at END
WHERE status = 'in_review' AND coach_id IS NOT NULL AND health_hold_at IS NULL
  AND due_at > now()
  AND due_at <= now() + make_interval(hours => sqlc.arg(hours_left)::int)
  AND CASE WHEN sqlc.arg(hours_left)::int = 24
           THEN reminder_12h_at IS NULL AND due_at > now() + interval '4 hours'
           ELSE reminder_4h_at IS NULL END
RETURNING id, coach_id, due_at, plan;

-- name: ReviewCoachAcceptingPayments :one
-- 本体 #2000: 指名コーチが今も有料の申込みを受け付けているか（承認済み・受付中・国内コーチは報酬口座が有効）。
-- 申込み作成時の ListReviewNominees と同じ条件のうち、作成後に変わりうるものを支払い画面の作成と割り当ての時に確かめ直す。
SELECT EXISTS (
    SELECT 1 FROM coach_profiles c
    WHERE c.profile_id = sqlc.arg(coach_id)
      AND c.status = 'approved'
      AND c.on_duty
      AND (c.payouts_enabled OR c.country_code <> 'JP' OR c.is_test)
)::boolean AS accepting;
