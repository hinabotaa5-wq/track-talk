-- 運営者通知メール（価格申請は10分後、支払い完了は申込から1時間後）の claim。
-- 送信済みの印を先に付けてから送ることで、tick が重なっても二重に送らない。

-- name: ClaimDueCoachPriceOperatorNotices :many
-- コーチ画面からの価格申請（source='price'）で、最後の申請から10分たち、
-- まだ承認待ちのもの。招待・応募時の希望価格（source='coach_apply'）は
-- コーチ応募メールに載せるのでここでは送らない。
WITH claimed AS (
    UPDATE coach_price_applications
    SET operator_notice_sent_at = now()
    WHERE status = 'pending'
      AND source = 'price'
      AND operator_notice_sent_at IS NULL
      AND updated_at <= now() - interval '10 minutes'
      AND updated_at > now() - interval '72 hours'
    RETURNING id, coach_id, plan, price_yen, updated_at, operator_notice_sent_at
)
SELECT c.id, c.coach_id, c.plan, c.price_yen, c.updated_at, c.operator_notice_sent_at AS claimed_at,
       cp.name AS coach_name,
       b.currency AS base_currency, b.amount_minor AS base_amount_minor
FROM claimed c
JOIN coach_profiles cp ON cp.profile_id = c.coach_id
LEFT JOIN coach_base_price_applications b ON b.application_id = c.id
ORDER BY c.updated_at;

-- name: ClaimDueReviewOperatorNotices :many
-- 申込から1時間たち、支払いが完了しているもの（運営者決定 2026-12-22）。
-- 未払いのまま消える申込は通知しない。支払い完了は review_payments の
-- authorized（カード仮押さえ）・captured・partially_refunded で判定する。
-- pending・canceled・refunded・refund_pending は支払い完了として数えない。
-- 米国（USD）の依頼は Webhook で支払い完了後に作られ、review_payments の行を
-- 持たない（依頼 ID＝注文 ID）。commerce_orders.paid_at があれば支払い完了とし、
-- 金額はセント建ての内訳（commerce_us_checkouts）から返す。
-- 判定は tick 側で30分ごとに行う。
UPDATE review_requests r
SET operator_notice_sent_at = now()
WHERE r.operator_notice_sent_at IS NULL
  AND r.created_at <= now() - interval '1 hour'
  AND r.created_at > now() - interval '72 hours'
  AND (EXISTS (
      SELECT 1 FROM review_payments pay
      WHERE pay.request_id = r.id
        AND pay.status IN ('authorized', 'captured', 'partially_refunded'))
    OR EXISTS (
      SELECT 1 FROM commerce_orders o
      WHERE o.order_id = r.id::text AND o.paid_at IS NOT NULL))
RETURNING r.id, r.plan, r.status, r.base_price_yen, r.coupon_discount_yen,
          r.requested_coach_name, r.coach_id, r.requested_coach_id, r.created_at,
          r.operator_notice_sent_at AS claimed_at,
          COALESCE((SELECT c.price_cents FROM commerce_us_checkouts c WHERE c.order_id = r.id::text), 0)::bigint AS usd_price_cents,
          COALESCE((SELECT c.coupon_cents FROM commerce_us_checkouts c WHERE c.order_id = r.id::text), 0)::bigint AS usd_coupon_cents,
          COALESCE((SELECT c.tax_cents FROM commerce_us_checkouts c WHERE c.order_id = r.id::text), 0)::bigint AS usd_tax_cents,
          COALESCE((SELECT c.total_cents FROM commerce_us_checkouts c WHERE c.order_id = r.id::text), 0)::bigint AS usd_total_cents,
          EXISTS (SELECT 1 FROM commerce_us_checkouts c WHERE c.order_id = r.id::text) AS is_usd,
          COALESCE((SELECT o.is_test FROM commerce_orders o WHERE o.order_id = r.id::text), false)::boolean AS usd_is_test;

-- name: ClaimDisputeOperatorNotice :one
-- チャージバックの運営者メール。webhook が再送されても1通だけ送る。
-- 印を付けられなければ ErrNoRows（送信済み・記録なし）。
UPDATE fraud_disputes
SET operator_notice_sent_at = now()
WHERE dispute_id = sqlc.arg(dispute_id)::text
  AND operator_notice_sent_at IS NULL
RETURNING operator_notice_sent_at::timestamptz AS claimed_at;

-- name: ClaimCoachPayoutOperatorNotice :one
-- 受け取り口座登録完了の運営者メール。画面側の確認と account.updated の
-- どちらが先に遷移を拾っても、claim できた側だけが1通送る。
UPDATE coach_profiles
SET payout_notice_sent_at = now()
WHERE profile_id = sqlc.arg(profile_id)
  AND payouts_enabled
  AND payout_notice_sent_at IS NULL
RETURNING name, payout_notice_sent_at::timestamptz AS claimed_at;

-- 本体 #1992：送信に失敗したら印を戻して次の tick で送り直す。
-- 印を付けた値と一致するときだけ戻し、その間に別の処理が付け直した印は消さない。
-- 価格申請・支払い完了は NULL に戻す（既存の期限 claim がそのまま拾う）。
-- チャージバック・口座登録完了は「送信失敗・再送待ち」の印（epoch = 1970-01-01）に戻す。
-- NULL に戻すと、送信を試みていない行（口座の状態を直接書き換えた行など）まで
-- 再送の段が拾ってしまうため、失敗した行だけを区別する（migration は足さない）。

-- name: ReleaseCoachPriceOperatorNotice :exec
UPDATE coach_price_applications
SET operator_notice_sent_at = NULL
WHERE id = sqlc.arg(id) AND operator_notice_sent_at = sqlc.arg(claimed_at)::timestamptz;

-- name: ReleaseReviewOperatorNotice :exec
UPDATE review_requests
SET operator_notice_sent_at = NULL
WHERE id = sqlc.arg(id) AND operator_notice_sent_at = sqlc.arg(claimed_at)::timestamptz;

-- name: ReleaseDisputeOperatorNotice :exec
UPDATE fraud_disputes
SET operator_notice_sent_at = 'epoch'::timestamptz
WHERE dispute_id = sqlc.arg(dispute_id)::text AND operator_notice_sent_at = sqlc.arg(claimed_at)::timestamptz;

-- name: ReleaseCoachPayoutOperatorNotice :exec
UPDATE coach_profiles
SET payout_notice_sent_at = 'epoch'::timestamptz
WHERE profile_id = sqlc.arg(profile_id) AND payout_notice_sent_at = sqlc.arg(claimed_at)::timestamptz;

-- name: ClaimDueDisputeOperatorNotices :many
-- webhook 時に送れなかった（再送待ちの印の）チャージバックを、記録から5分たってから送り直す（72時間まで）。
UPDATE fraud_disputes
SET operator_notice_sent_at = now()
WHERE operator_notice_sent_at = 'epoch'::timestamptz
  AND created_at <= now() - interval '5 minutes'
  AND created_at > now() - interval '72 hours'
RETURNING dispute_id, amount_minor, currency, reason, evidence_due_by, created_at,
          operator_notice_sent_at::timestamptz AS claimed_at;

-- name: ClaimDueCoachPayoutOperatorNotices :many
-- 送れなかった口座登録完了の通知を、最後の更新から5分たってから送り直す（72時間まで）。
-- 口座登録完了の時刻は保存していないため、coach_profiles.updated_at を記録の時刻とみなす。
UPDATE coach_profiles
SET payout_notice_sent_at = now()
WHERE payouts_enabled
  AND payout_notice_sent_at = 'epoch'::timestamptz
  AND updated_at <= now() - interval '5 minutes'
  AND updated_at > now() - interval '72 hours'
RETURNING profile_id, name, updated_at, payout_notice_sent_at::timestamptz AS claimed_at;

-- name: AbandonOperatorNoticeRetries :many
-- 記録から72時間たっても送れていない通知は、再送を打ち切る。印を付けて（送信済みと同じ扱い）
-- 二度と拾わないようにし、呼び出し側が種類ごとに ERROR ログを1回出す。
WITH price AS (
    UPDATE coach_price_applications
    SET operator_notice_sent_at = now()
    WHERE status = 'pending' AND source = 'price'
      AND operator_notice_sent_at IS NULL
      AND updated_at <= now() - interval '72 hours'
    RETURNING 'coach_price_application'::text AS kind, id::text AS ref
), review AS (
    -- 支払い完了の通知だけが対象。未払いの申込は打ち切り（ERROR ログ）の対象にもしない。
    UPDATE review_requests r
    SET operator_notice_sent_at = now()
    WHERE r.operator_notice_sent_at IS NULL
      AND r.created_at <= now() - interval '72 hours'
      AND EXISTS (
          SELECT 1 FROM review_payments pay
          WHERE pay.request_id = r.id
            AND pay.status IN ('authorized', 'captured', 'partially_refunded'))
    RETURNING 'review_request'::text AS kind, r.id::text AS ref
), dispute AS (
    UPDATE fraud_disputes
    SET operator_notice_sent_at = now()
    WHERE operator_notice_sent_at = 'epoch'::timestamptz
      AND created_at <= now() - interval '72 hours'
    RETURNING 'dispute'::text AS kind, dispute_id AS ref
), payout AS (
    UPDATE coach_profiles
    SET payout_notice_sent_at = now()
    WHERE payouts_enabled
      AND payout_notice_sent_at = 'epoch'::timestamptz
      AND updated_at <= now() - interval '72 hours'
    RETURNING 'coach_payout'::text AS kind, profile_id::text AS ref
)
SELECT kind, ref FROM price
UNION ALL SELECT kind, ref FROM review
UNION ALL SELECT kind, ref FROM dispute
UNION ALL SELECT kind, ref FROM payout;
