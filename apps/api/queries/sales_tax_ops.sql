-- name: ListSalesTaxRegistrations :many
SELECT * FROM sales_tax_registrations ORDER BY state;

-- name: UpsertSalesTaxRegistration :one
INSERT INTO sales_tax_registrations (
    state, registered_on, frequency, due_days_after_period_end,
    trailing_nexus_months, deregistered_on, ein_required, note, updated_by)
VALUES (
    sqlc.arg(state)::text, sqlc.arg(registered_on)::date,
    sqlc.arg(frequency)::text, sqlc.arg(due_days_after_period_end)::integer,
    sqlc.arg(trailing_nexus_months)::integer,
    sqlc.narg(deregistered_on)::date, sqlc.arg(ein_required)::boolean,
    sqlc.arg(note)::text, sqlc.narg(updated_by)::uuid)
ON CONFLICT (state) DO UPDATE SET
    registered_on = EXCLUDED.registered_on, frequency = EXCLUDED.frequency,
    due_days_after_period_end = EXCLUDED.due_days_after_period_end,
    trailing_nexus_months = EXCLUDED.trailing_nexus_months,
    deregistered_on = EXCLUDED.deregistered_on,
    ein_required = EXCLUDED.ein_required, note = EXCLUDED.note,
    updated_by = EXCLUDED.updated_by, updated_at = now()
RETURNING *;

-- name: ListSalesTaxStateHolds :many
SELECT * FROM sales_tax_state_holds ORDER BY state;

-- name: GetSalesTaxStateHold :one
SELECT * FROM sales_tax_state_holds WHERE state = sqlc.arg(state)::text;

-- name: UpsertSalesTaxStateHold :one
INSERT INTO sales_tax_state_holds (state, reasons, active, note, updated_by)
VALUES (sqlc.arg(state)::text, sqlc.arg(reasons)::text[],
    sqlc.arg(active)::boolean, sqlc.arg(note)::text, sqlc.narg(updated_by)::uuid)
ON CONFLICT (state) DO UPDATE SET
    reasons = EXCLUDED.reasons, active = EXCLUDED.active,
    note = EXCLUDED.note, updated_by = EXCLUDED.updated_by, updated_at = now()
RETURNING *;

-- name: ListSalesTaxThresholdOverrides :many
SELECT * FROM sales_tax_threshold_overrides ORDER BY state;

-- name: UpsertSalesTaxThresholdOverride :one
INSERT INTO sales_tax_threshold_overrides (
    state, threshold_cents, tx_threshold, mode, source_note, updated_by)
VALUES (sqlc.arg(state)::text, sqlc.arg(threshold_cents)::bigint,
    sqlc.arg(tx_threshold)::bigint, sqlc.arg(mode)::text,
    sqlc.arg(source_note)::text, sqlc.narg(updated_by)::uuid)
ON CONFLICT (state) DO UPDATE SET
    threshold_cents = EXCLUDED.threshold_cents,
    tx_threshold = EXCLUDED.tx_threshold, mode = EXCLUDED.mode,
    source_note = EXCLUDED.source_note, updated_by = EXCLUDED.updated_by,
    updated_at = now()
RETURNING *;

-- name: ListSalesTaxNexusAlerts :many
SELECT * FROM sales_tax_nexus_alerts ORDER BY state, level;

-- name: InsertSalesTaxNexusAlert :one
INSERT INTO sales_tax_nexus_alerts (state, level, period_key, ratio_bps, sales_cents, tx_count)
VALUES (sqlc.arg(state)::text, sqlc.arg(level)::text, sqlc.arg(period_key)::text,
    sqlc.arg(ratio_bps)::bigint, sqlc.arg(sales_cents)::bigint,
    sqlc.arg(tx_count)::bigint)
ON CONFLICT (state, level, period_key) DO NOTHING
RETURNING *;

-- name: InsertSalesTaxLiabilityEntry :one
INSERT INTO sales_tax_liability_entries (
    state, kind, amount_cents, reference, idempotency_key, created_by)
VALUES (sqlc.arg(state)::text, sqlc.arg(kind)::text,
    sqlc.arg(amount_cents)::bigint, sqlc.arg(reference)::text,
    sqlc.arg(idempotency_key)::text, sqlc.narg(created_by)::uuid)
ON CONFLICT (idempotency_key) DO NOTHING
RETURNING *;

-- name: ListSalesTaxLiabilityEntries :many
SELECT * FROM sales_tax_liability_entries ORDER BY created_at DESC, id DESC
LIMIT 200;

-- name: LockSalesTaxLiability :exec
-- 同じ州の台帳書き込み（残高チェックを含む納付記録）を1本ずつにする。
SELECT pg_advisory_xact_lock(hashtextextended('sales-tax-liability:' || sqlc.arg(state)::text, 0));

-- name: SalesTaxLiabilityBalance :one
SELECT COALESCE(SUM(CASE kind WHEN 'collected' THEN amount_cents
    WHEN 'remitted' THEN -amount_cents ELSE amount_cents END), 0)::bigint
    AS balance_cents
FROM sales_tax_liability_entries WHERE state = sqlc.arg(state)::text;

-- name: InsertTaxDeadlineNotification :one
INSERT INTO tax_deadline_notifications (notification_key, kind, due_date)
VALUES (sqlc.arg(notification_key)::text, sqlc.arg(kind)::text,
    sqlc.arg(due_date)::date)
ON CONFLICT (notification_key) DO NOTHING
RETURNING *;

-- name: ListUSSalesForNexus :many
SELECT c.order_id, c.declared_state, c.billing_state, c.price_cents,
    c.coupon_cents, c.tax_cents, o.paid_at
FROM commerce_us_checkouts c
JOIN commerce_orders o ON o.order_id = c.order_id
WHERE NOT o.is_test AND o.paid_at IS NOT NULL
ORDER BY o.paid_at, c.order_id;

-- name: ListUSNexusRefundUnits :many
-- nexus 集計から返金分を差し引くための単位一覧。返金済み単位が1つでもある
-- 米国注文について全単位（配分の重みが要る）を返す。返金はアプリの単位返金
-- （usd_refund.go が order_record_units を refunded にする）で確定したものだけ。
SELECT u.order_id, u.unit_index, u.weight,
    (u.status = 'refunded')::boolean AS refunded
FROM order_record_units u
JOIN commerce_us_checkouts c ON c.order_id = u.order_id
JOIN commerce_orders o ON o.order_id = u.order_id
WHERE NOT o.is_test AND o.paid_at IS NOT NULL
  AND EXISTS (SELECT 1 FROM order_record_units r
      WHERE r.order_id = u.order_id AND r.status = 'refunded')
ORDER BY u.order_id, u.unit_index;
