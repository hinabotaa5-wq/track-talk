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
-- 申し込みから1時間たったもの。状態によらず1通送るため status では絞らない。
-- 判定は tick 側で30分ごとに行う。
UPDATE review_requests
SET operator_notice_sent_at = now()
WHERE operator_notice_sent_at IS NULL
  AND created_at <= now() - interval '1 hour'
  AND created_at > now() - interval '72 hours'
RETURNING id, plan, status, base_price_yen, coupon_discount_yen,
          requested_coach_name, coach_id, requested_coach_id, created_at,
          operator_notice_sent_at AS claimed_at;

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
-- 価格申請・申し込みは NULL に戻す（既存の期限 claim がそのまま拾う）。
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
    UPDATE review_requests
    SET operator_notice_sent_at = now()
    WHERE operator_notice_sent_at IS NULL
      AND created_at <= now() - interval '72 hours'
    RETURNING 'review_request'::text AS kind, id::text AS ref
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
