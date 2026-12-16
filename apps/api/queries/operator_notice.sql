-- 運営者通知メール（価格申請は10分後、申し込みは1時間後）の claim。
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
    RETURNING id, coach_id, plan, price_yen, updated_at
)
SELECT c.id, c.coach_id, c.plan, c.price_yen, c.updated_at,
       cp.name AS coach_name,
       b.currency AS base_currency, b.amount_minor AS base_amount_minor
FROM claimed c
JOIN coach_profiles cp ON cp.profile_id = c.coach_id
LEFT JOIN coach_base_price_applications b ON b.application_id = c.id
ORDER BY c.updated_at;

-- name: ClaimDueReviewOperatorNotices :many
-- 申し込みから1時間たったもの。状態によらず1通送るため status では絞らない。
-- 判定は tick 側で30分ごとに行う。
UPDATE review_requests
SET operator_notice_sent_at = now()
WHERE operator_notice_sent_at IS NULL
  AND created_at <= now() - interval '1 hour'
RETURNING id, plan, status, base_price_yen, coupon_discount_yen,
          requested_coach_name, coach_id, requested_coach_id, created_at;

-- name: ClaimDisputeOperatorNotice :execrows
-- チャージバックの運営者メール。webhook が再送されても1通だけ送る。
UPDATE fraud_disputes
SET operator_notice_sent_at = now()
WHERE dispute_id = sqlc.arg(dispute_id)::text
  AND operator_notice_sent_at IS NULL;

-- name: ClaimCoachPayoutOperatorNotice :one
-- 受け取り口座登録完了の運営者メール。画面側の確認と account.updated の
-- どちらが先に遷移を拾っても、claim できた側だけが1通送る。
UPDATE coach_profiles
SET payout_notice_sent_at = now()
WHERE profile_id = sqlc.arg(profile_id)
  AND payouts_enabled
  AND payout_notice_sent_at IS NULL
RETURNING name;
