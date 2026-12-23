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
