-- A13 (CM-07): 合意通貨報酬の永続化・送金アダプタ・税務記録の土台。

-- name: GetCoachRewardByUnit :one
SELECT * FROM coach_reward_records
WHERE order_id = sqlc.arg(order_id)::text AND unit_id = sqlc.arg(unit_id)::text;

-- name: InsertCoachRewardRecord :one
INSERT INTO coach_reward_records (
    id, coach_id, order_id, unit_id, unit_kind, base_currency, base_amount_minor,
    rate_bps, reward_amount_minor, route, closing_date, pay_earliest, pay_latest,
    carried_over, completed_at, idempotency_key)
VALUES (
    sqlc.arg(id)::uuid, sqlc.arg(coach_id)::uuid, sqlc.arg(order_id)::text,
    sqlc.arg(unit_id)::text, sqlc.arg(unit_kind)::text, sqlc.arg(base_currency)::text,
    sqlc.arg(base_amount_minor)::bigint, sqlc.arg(rate_bps)::bigint,
    sqlc.arg(reward_amount_minor)::bigint, sqlc.arg(route)::text,
    sqlc.arg(closing_date)::date, sqlc.arg(pay_earliest)::date, sqlc.arg(pay_latest)::date,
    sqlc.arg(carried_over)::boolean, sqlc.arg(completed_at)::timestamptz,
    sqlc.arg(idempotency_key)::text)
RETURNING *;

-- name: ListCoachRewardRecords :many
SELECT * FROM coach_reward_records
WHERE coach_id = sqlc.arg(coach_id)::uuid
ORDER BY completed_at DESC, created_at DESC
LIMIT 200;

-- name: ListAllCoachRewardRecords :many
SELECT * FROM coach_reward_records
ORDER BY completed_at DESC, created_at DESC
LIMIT 200;

-- name: GetCoachRewardRecord :one
SELECT * FROM coach_reward_records WHERE id = sqlc.arg(id)::uuid FOR UPDATE;

-- name: UpdateCoachRewardCancellation :one
UPDATE coach_reward_records
SET cancellation_minor = sqlc.arg(cancellation_minor)::bigint,
    offset_minor = sqlc.arg(offset_minor)::bigint,
    status = sqlc.arg(status)::text,
    updated_at = now()
WHERE id = sqlc.arg(id)::uuid
RETURNING *;

-- name: CoachRewardUnpaidDomestic :one
-- 国内繰り越し判定用: 未払い (accrued / partially_cancelled) の JPY 残高と
-- 繰り越し済み未払いがあるかどうか。残高は相殺 (offset_minor) 込みの実額で、
-- 送金束ね (adminCreateCoachRemittance) が純額 0 以下の行を対象外にするのに合わせ、
-- 行ごとに 0 で下限を切る（相殺超過分で他の行の未払いを減らさない）。
SELECT
    COALESCE(sum(GREATEST(reward_amount_minor - cancellation_minor - offset_minor, 0)), 0)::bigint AS unpaid_minor,
    COALESCE(bool_or(carried_over), false)::boolean AS already_carried_over
FROM coach_reward_records
WHERE coach_id = sqlc.arg(coach_id)::uuid
  AND base_currency = 'JPY'
  AND status IN ('accrued', 'partially_cancelled');

-- name: ListPayableCoachRewards :many
-- 締め日が到来した未払い報酬 (送金対象の候補)。送金可否の最終判定は
-- 本人確認・税務身分を含めてアプリケーション側で行う。
SELECT * FROM coach_reward_records
WHERE coach_id = sqlc.arg(coach_id)::uuid
  AND base_currency = sqlc.arg(base_currency)::text
  AND status IN ('accrued', 'partially_cancelled')
  AND remittance_id IS NULL
  AND closing_date <= sqlc.arg(closing_on_or_before)::date
ORDER BY closing_date ASC, completed_at ASC
FOR UPDATE;

-- name: InsertCoachRemittance :one
INSERT INTO coach_remittances (
    id, coach_id, currency, amount_minor, route, idempotency_key)
VALUES (
    sqlc.arg(id)::uuid, sqlc.arg(coach_id)::uuid, sqlc.arg(currency)::text,
    sqlc.arg(amount_minor)::bigint, sqlc.arg(route)::text,
    sqlc.arg(idempotency_key)::text)
RETURNING *;

-- name: GetCoachRemittanceByKey :one
SELECT * FROM coach_remittances WHERE idempotency_key = sqlc.arg(idempotency_key)::text;

-- name: GetCoachRemittance :one
SELECT * FROM coach_remittances WHERE id = sqlc.arg(id)::uuid FOR UPDATE;

-- name: ListCoachRemittances :many
SELECT * FROM coach_remittances
WHERE coach_id = sqlc.arg(coach_id)::uuid
ORDER BY created_at DESC
LIMIT 100;

-- name: LinkCoachRewardsToRemittance :execrows
UPDATE coach_reward_records
SET remittance_id = sqlc.arg(remittance_id)::uuid, updated_at = now()
WHERE id = ANY(sqlc.arg(ids)::uuid[]) AND remittance_id IS NULL;

-- name: MarkCoachRemittanceSent :one
UPDATE coach_remittances
SET status = 'sent', attempts = attempts + 1, failure_reason = NULL,
    external_reference = sqlc.narg(external_reference)::text,
    sent_at = sqlc.arg(sent_at)::timestamptz, updated_at = now()
WHERE id = sqlc.arg(id)::uuid AND status IN ('pending', 'failed')
RETURNING *;

-- name: MarkCoachRemittanceFailed :one
UPDATE coach_remittances
SET status = 'failed', attempts = attempts + 1,
    failure_reason = sqlc.arg(failure_reason)::text, updated_at = now()
WHERE id = sqlc.arg(id)::uuid AND status IN ('pending', 'failed')
RETURNING *;

-- name: MarkCoachRewardsPaid :execrows
UPDATE coach_reward_records
SET status = 'paid', updated_at = now()
WHERE remittance_id = sqlc.arg(remittance_id)::uuid
  AND status IN ('accrued', 'partially_cancelled');

-- name: GetCoachTaxRecord :one
SELECT * FROM coach_tax_records WHERE coach_id = sqlc.arg(coach_id)::uuid;

-- name: UpsertCoachTaxRecord :one
INSERT INTO coach_tax_records (
    coach_id, work_country, work_state, work_city, tax_status,
    identity_verified_at, confirmed_at, updated_by)
VALUES (
    sqlc.arg(coach_id)::uuid, sqlc.arg(work_country)::text, sqlc.arg(work_state)::text,
    sqlc.arg(work_city)::text, sqlc.arg(tax_status)::text,
    sqlc.narg(identity_verified_at)::timestamptz, sqlc.narg(confirmed_at)::timestamptz,
    sqlc.narg(updated_by)::uuid)
ON CONFLICT (coach_id) DO UPDATE SET
    work_country = EXCLUDED.work_country,
    work_state = EXCLUDED.work_state,
    work_city = EXCLUDED.work_city,
    tax_status = EXCLUDED.tax_status,
    identity_verified_at = EXCLUDED.identity_verified_at,
    confirmed_at = EXCLUDED.confirmed_at,
    updated_by = EXCLUDED.updated_by,
    updated_at = now()
RETURNING *;

-- name: GetCoachPremiumRewardTerms :one
SELECT * FROM coach_premium_reward_terms WHERE coach_id = sqlc.arg(coach_id)::uuid;

-- name: UpsertCoachPremiumRewardTerms :one
INSERT INTO coach_premium_reward_terms (
    coach_id, rate_bps, unit_allocation_fixed, expiry_fixed, refund_fixed,
    quality_cancel_fixed, confirmed_at, updated_by)
VALUES (
    sqlc.arg(coach_id)::uuid, sqlc.arg(rate_bps)::bigint,
    sqlc.arg(unit_allocation_fixed)::boolean, sqlc.arg(expiry_fixed)::boolean,
    sqlc.arg(refund_fixed)::boolean, sqlc.arg(quality_cancel_fixed)::boolean,
    sqlc.narg(confirmed_at)::timestamptz, sqlc.narg(updated_by)::uuid)
ON CONFLICT (coach_id) DO UPDATE SET
    rate_bps = EXCLUDED.rate_bps,
    unit_allocation_fixed = EXCLUDED.unit_allocation_fixed,
    expiry_fixed = EXCLUDED.expiry_fixed,
    refund_fixed = EXCLUDED.refund_fixed,
    quality_cancel_fixed = EXCLUDED.quality_cancel_fixed,
    confirmed_at = EXCLUDED.confirmed_at,
    updated_by = EXCLUDED.updated_by,
    updated_at = now()
RETURNING *;

-- name: OrderRecordRewardEventTotal :one
-- A10 取引記録 (order_record_events) の coach_reward 合計。明細との突合用。
SELECT COALESCE(sum(amount_minor), 0)::bigint AS total_minor,
       count(*)::bigint AS event_count
FROM order_record_events
WHERE order_id = sqlc.arg(order_id)::text AND kind = 'coach_reward';

-- name: HasPayableUSDCoachReward :one
-- Checkout は送金候補をロックせず、純額が正のものだけを見る。
SELECT EXISTS (
  SELECT 1 FROM coach_reward_records
  WHERE coach_id = sqlc.arg(coach_id)::uuid
    AND base_currency = 'USD'
    AND status IN ('accrued', 'partially_cancelled')
    AND remittance_id IS NULL
    AND closing_date <= sqlc.arg(closing_on_or_before)::date
    AND reward_amount_minor - cancellation_minor - offset_minor > 0
);

-- name: HasUnpaidCoachRewardForWithdraw :one
-- 退会の未送金チェック用（本体 #2347）。円は coach_earnings / coach_payouts で見るので、
-- ここでは合意通貨（JPY 以外）の未送金報酬と、通貨を問わず未完了の送金を見る。
-- 未送金報酬は送金候補（ListPayableCoachRewards・adminCreateCoachRemittance）と同じく純額が正のものだけ。
-- 純額0の行は送金に含まれないので、数えると退会が永久に止まる。
SELECT (
  EXISTS (
    SELECT 1 FROM coach_reward_records
    WHERE coach_id = sqlc.arg(coach_id)::uuid
      AND base_currency <> 'JPY'
      AND status IN ('accrued', 'partially_cancelled')
      AND remittance_id IS NULL
      AND reward_amount_minor - cancellation_minor - offset_minor > 0
  ) OR EXISTS (
    SELECT 1 FROM coach_remittances
    WHERE coach_id = sqlc.arg(coach_id)::uuid
      AND status IN ('pending', 'failed')
  )
)::boolean AS unpaid;
