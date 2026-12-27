-- name: CreateReviewPayment :one
INSERT INTO review_payments (id, request_id, payer_id, method, amount_yen, checkout_session_id, checkout_url, session_expires_at, minor, referral_code)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
RETURNING *;

-- name: GetReusableReviewPayment :one
-- まだ使える支払い画面があれば、作り直さずにそれを開く。
SELECT * FROM review_payments
WHERE request_id = $1 AND method = $2 AND status = 'pending' AND session_expires_at > now() + interval '5 minutes'
ORDER BY created_at DESC
LIMIT 1;

-- name: GetReviewPaymentBySession :one
SELECT * FROM review_payments
WHERE checkout_session_id = $1;

-- name: MarkReviewPaymentPaid :one
-- Stripe から支払い（カードは仮押さえ）が届いた。同じ知らせが2回届いても、2回目は行が返らない。
UPDATE review_payments
SET status = sqlc.arg(status)::text,
    payment_intent_id = sqlc.arg(payment_intent_id),
    authorized_at = now(),
    captured_at = CASE WHEN sqlc.arg(status)::text = 'captured' THEN now() END,
    updated_at = now()
WHERE checkout_session_id = sqlc.arg(checkout_session_id) AND status = 'pending'
RETURNING *;

-- name: StartPaidReviewRequest :one
-- 支払い受付の期限内なら割り当てへ進む。添削期限はコーチへの割り当て時に設定する。
UPDATE review_requests
SET status = 'queued',
    due_at = now() + interval '48 hours',
    updated_at = now()
WHERE id = $1 AND status = 'awaiting_payment' AND due_at > COALESCE(health_hold_at, now())
RETURNING *;

-- name: MarkReviewPaymentCaptured :one
UPDATE review_payments
SET status = 'captured',
    captured_at = now(),
    updated_at = now()
WHERE id = $1 AND status = 'authorized'
RETURNING *;

-- name: MarkReviewPaymentReleased :one
-- 仮押さえなら取り消し、確定済み（PayPay）なら返金した。
UPDATE review_payments
SET status = CASE WHEN status = 'authorized' THEN 'canceled' ELSE 'refunded' END,
    canceled_at = CASE WHEN status = 'authorized' THEN now() END,
    refunded_at = CASE WHEN status = 'captured' THEN now() END,
    updated_at = now()
WHERE id = $1 AND status IN ('authorized', 'captured')
RETURNING *;

-- name: ListReviewPaymentsToCapture :many
-- 返却された依頼の、まだ確定していない仮押さえ。二重の支払いは確定せず（下の Release で解放する）、最初の1本だけ確定する。
SELECT pay.* FROM review_payments pay
JOIN review_requests r ON r.id = pay.request_id
WHERE pay.status = 'authorized' AND r.returned_at IS NOT NULL
  AND NOT EXISTS (
      SELECT 1 FROM review_payments o
      WHERE o.request_id = pay.request_id AND o.id <> pay.id
        AND o.status IN ('authorized', 'captured') AND (o.authorized_at, o.id) < (pay.authorized_at, pay.id))
-- 失敗した行は TouchReviewPayment で後ろに回るので、断られ続ける行がたまっても他の行が詰まらない。
ORDER BY pay.updated_at, pay.id
LIMIT 50;

-- 条件変更時は admin_ops.sql の OpsRefunds も更新する。
-- name: ListReviewPaymentsToRelease :many
-- 取り消すか返金する支払い: 目安を過ぎた依頼のもの、支払いが遅れて始められなかったもの、二重の支払い、依頼が消えたもの。
SELECT pay.* FROM review_payments pay
LEFT JOIN review_requests r ON r.id = pay.request_id
WHERE pay.status IN ('authorized', 'captured')
  AND r.health_hold_at IS NULL
  AND pay.authorized_at <= now() - interval '1 minute'
  -- 依頼が消えたもの: 支払った人が残っているもの。支払った人も退会して消えたもの（payer_id も NULL）のうち、
  -- 確定済み（captured）は返却済みで確定した代金なので返さない。
  -- 仮押さえ（authorized）のまま payer_id も NULL のものは、仮押さえがあるあいだは退会できない（WithdrawBlockers）ので、
  -- 退会後に支払い画面で払われた親のない仮押さえでしかない。納品のしようがないので取り消す（#2345）。
  AND ((r.id IS NULL AND pay.payer_id IS NOT NULL)
       OR (r.id IS NULL AND pay.payer_id IS NULL AND pay.status = 'authorized')
       OR r.status IN ('expired', 'awaiting_payment')
       -- 二重の支払い: 返却のあとでも、最初の1本以外は返す。
       OR EXISTS (
           SELECT 1 FROM review_payments o
           WHERE o.request_id = pay.request_id AND o.id <> pay.id
             AND o.status IN ('authorized', 'captured') AND (o.authorized_at, o.id) < (pay.authorized_at, pay.id)))
ORDER BY pay.updated_at, pay.id
LIMIT 50;

-- name: SyncReviewPaymentIntentCanceled :many
-- Stripe 側で取り消された・失効した仮押さえ（payment_intent.canceled）を DB に写す（#2345）。
-- 確定（captured）以降には触れない。同じ知らせが何度届いても、2回目からは行が返らない。
UPDATE review_payments
SET status = 'canceled',
    canceled_at = now(),
    updated_at = now()
WHERE payment_intent_id = sqlc.arg(payment_intent_id)::text AND status IN ('pending', 'authorized')
RETURNING id;

-- name: TouchReviewPayment :exec
-- Stripe で確定・取り消し・返金ができなかった支払いを、次の tick で後ろに回す。
UPDATE review_payments SET updated_at = now() WHERE id = $1;

-- name: DeleteUnpaidReviewRequests :many
-- 払わないまま支払い画面が閉じた依頼を消す。同じ動画で送り直せるようにする。
DELETE FROM review_requests r
WHERE r.status = 'awaiting_payment'
  AND r.health_hold_at IS NULL
  AND COALESCE(r.unpaid_cleanup_at, r.created_at + interval '2 hours') <= now()
  AND NOT EXISTS (SELECT 1 FROM review_payments pay WHERE pay.request_id = r.id AND pay.status IN ('authorized', 'captured', 'partially_refunded', 'refund_pending'))
RETURNING r.id;

-- name: ListPendingReviewPayments :many
-- 支払い画面を開いたまま、まだ届いていない支払い（戻り画面で Stripe の状態を確かめる。本体 #569）。
SELECT * FROM review_payments WHERE request_id = $1 AND status = 'pending' ORDER BY created_at DESC LIMIT 5;

-- name: GetLatestReviewPayment :one
-- 画面に出す支払い。支払い画面を開いただけのものは出さない。
SELECT * FROM review_payments
WHERE request_id = $1 AND status <> 'pending'
ORDER BY authorized_at
LIMIT 1;

-- name: DeleteAwaitingReviewRequest :exec
DELETE FROM review_requests
WHERE id = $1 AND status = 'awaiting_payment';

-- name: GetReviewPaymentForRefund :one
SELECT * FROM review_payments WHERE id=$1 FOR UPDATE;

-- name: CountAwaitingPaymentReviews :one
-- 同じ人の未払いの依頼（スタンダード・プレミアム）の数。未払いの申込みの量産を止める（穴調査 9-5）。
SELECT count(*)::bigint FROM review_requests
WHERE requester_id = sqlc.arg(requester_id)::uuid AND status = 'awaiting_payment';

-- 仮押さえの期限切れへの備え（本体 B-1）。円のカード払いは仮押さえ（manual capture）で、返却時に確定する。
-- 表示停止などで返却が仮押さえの期限（capture_before）を越えると、Stripe が仮押さえを取り消し、代金を受け取れなくなる。

-- name: ListReviewPaymentsMissingCaptureBefore :many
-- 返却前の仮押さえで、期限をまだ Stripe から読んでいないもの。通常の流れで1日以内に返却されるものは読まない。
-- 読めなかった行は TouchReviewPayment で updated_at を進めて後ろに回すので、並びは updated_at にする
-- （authorized_at 順だと、読めない行が20件たまると後ろの行の期限がいつまでも埋まらない）。
SELECT pay.* FROM review_payments pay
JOIN review_requests r ON r.id = pay.request_id
WHERE pay.status = 'authorized' AND pay.capture_before IS NULL
  AND pay.payment_intent_id IS NOT NULL
  AND pay.authorized_at <= now() - interval '1 day'
  AND r.returned_at IS NULL
ORDER BY pay.updated_at, pay.id
LIMIT 20;

-- name: SetReviewPaymentCaptureBefore :exec
UPDATE review_payments
SET capture_before = sqlc.arg(capture_before)::timestamptz
WHERE id = sqlc.arg(id) AND capture_before IS NULL;

-- name: ClaimReviewAuthExpiryNotices :many
-- 仮押さえの期限まで72時間を切った、返却前の依頼の支払い。運営者へ1回だけ知らせる印を付ける。
-- 表示停止中のもの、差し戻し中のもの、返却の目安が仮押さえの期限より後のもの（間に合わない）だけ。
-- 二重の支払いの2本目以降（Release で返す）は対象にしない。
UPDATE review_payments pay
SET auth_expiry_noticed_at = now()
FROM review_requests r
WHERE r.id = pay.request_id
  AND pay.status = 'authorized' AND pay.auth_expiry_noticed_at IS NULL
  AND pay.capture_before IS NOT NULL
  AND pay.capture_before > now() AND pay.capture_before <= now() + interval '72 hours'
  AND r.returned_at IS NULL
  AND r.status IN ('queued', 'offered', 'in_review', 'needs_info')
  AND (r.health_hold_at IS NOT NULL OR r.status = 'needs_info' OR r.due_at > pay.capture_before)
  AND NOT EXISTS (
      SELECT 1 FROM review_payments o
      WHERE o.request_id = pay.request_id AND o.id <> pay.id
        AND o.status IN ('authorized', 'captured') AND (o.authorized_at, o.id) < (pay.authorized_at, pay.id))
RETURNING pay.id, r.id AS request_id, r.plan, r.status, r.health_hold_at, r.due_at, r.resubmit_by,
          r.coach_id, pay.capture_before, pay.auth_expiry_noticed_at AS claimed_at;

-- name: ReleaseReviewAuthExpiryNotice :exec
-- 知らせを送れなかったときに印を戻し、次の tick で送り直す。
UPDATE review_payments
SET auth_expiry_noticed_at = NULL
WHERE id = sqlc.arg(id) AND auth_expiry_noticed_at = sqlc.arg(claimed_at)::timestamptz;

-- name: ListReviewPaymentsPastCaptureBefore :many
-- 仮押さえの期限を過ぎても返却されていない支払い。Stripe で失効したかを確かめる。
SELECT pay.* FROM review_payments pay
JOIN review_requests r ON r.id = pay.request_id
WHERE pay.status = 'authorized' AND pay.capture_before <= now()
  AND pay.payment_intent_id IS NOT NULL
  AND r.returned_at IS NULL
ORDER BY pay.updated_at, pay.id
LIMIT 20;

-- name: ReviewPaymentLapsed :one
-- 依頼の代金の仮押さえが切れているか（Stripe で取り消された・期限を過ぎた）。有効な支払いが1本でもあれば切れていない。
-- 支払いのない依頼（チケット・0円）は切れていない扱い。
SELECT (
    EXISTS (
        SELECT 1 FROM review_payments pay
        WHERE pay.request_id = sqlc.arg(request_id)::uuid AND pay.method = 'card' AND pay.authorized_at IS NOT NULL
          AND (pay.status = 'canceled' OR (pay.status = 'authorized' AND pay.capture_before <= now())))
    AND NOT EXISTS (
        SELECT 1 FROM review_payments pay
        WHERE pay.request_id = sqlc.arg(request_id)::uuid
          AND (pay.status IN ('captured', 'partially_refunded', 'refund_pending')
               OR (pay.status = 'authorized' AND (pay.capture_before IS NULL OR pay.capture_before > now()))))
)::boolean AS lapsed;

-- name: EndLapsedReviewRequest :one
-- 代金の仮押さえが Stripe で取り消された（失効した）返却前の依頼を終える（本体 B-1）。
-- 期限切れと同じく expired にし、確保していたクーポンの戻しなどは tick の既存の処理が行う。
-- コーチの遅れではないので timed_out_at は付けず、受付も止めない。返事待ちの打診も閉じる。
WITH target AS (
    SELECT rr.id, rr.status AS old_status
    FROM review_requests rr
    WHERE rr.id = sqlc.arg(id)::uuid
      AND rr.returned_at IS NULL
      AND rr.status IN ('queued', 'offered', 'in_review', 'needs_info')
      AND EXISTS (
          SELECT 1 FROM review_payments pay
          WHERE pay.request_id = rr.id AND pay.method = 'card' AND pay.authorized_at IS NOT NULL AND pay.status = 'canceled')
      AND NOT EXISTS (
          SELECT 1 FROM review_payments pay
          WHERE pay.request_id = rr.id AND pay.status IN ('authorized', 'captured', 'partially_refunded', 'refund_pending'))
    FOR UPDATE
), ended AS (
    UPDATE review_requests r
    SET status = 'expired',
        updated_at = now()
    FROM target
    WHERE r.id = target.id
    RETURNING r.id, r.requester_id, r.coach_id, r.requested_coach_id, r.plan, r.health_hold_at, target.old_status
), closed AS (
    UPDATE review_offers o
    SET result = 'expired',
        answered_at = now()
    FROM ended
    WHERE o.request_id = ended.id
      AND o.result IS NULL
)
SELECT id, requester_id, coach_id, requested_coach_id, plan, health_hold_at, old_status FROM ended;
