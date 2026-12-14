-- name: ListTaxObligations :many
SELECT * FROM tax_obligations ORDER BY due_date, source_key;

-- name: GetTaxObligation :one
SELECT * FROM tax_obligations WHERE id = sqlc.arg(id)::uuid;

-- name: InsertTaxObligation :one
INSERT INTO tax_obligations (
    id, source_key, kind, jurisdiction, due_date, route,
    deposit_required, note, updated_by)
VALUES (sqlc.arg(id)::uuid, sqlc.arg(source_key)::text,
    sqlc.arg(kind)::text, sqlc.arg(jurisdiction)::text,
    sqlc.arg(due_date)::date, sqlc.arg(route)::text,
    sqlc.arg(deposit_required)::boolean, sqlc.arg(note)::text,
    sqlc.narg(updated_by)::uuid)
ON CONFLICT (source_key) DO NOTHING
RETURNING *;

-- name: UpdateTaxObligationStatus :one
UPDATE tax_obligations SET status = sqlc.arg(status)::text,
    completed_at = sqlc.narg(completed_at)::timestamptz,
    updated_by = sqlc.narg(updated_by)::uuid, updated_at = now()
WHERE id = sqlc.arg(id)::uuid
RETURNING *;

-- name: InsertTaxBasisRecord :one
INSERT INTO tax_basis_records (kind, statement, trigger, recorded_by)
VALUES (sqlc.arg(kind)::text, sqlc.arg(statement)::text,
    sqlc.arg(trigger)::text, sqlc.narg(recorded_by)::uuid)
RETURNING *;

-- name: ListTaxBasisRecords :many
SELECT * FROM tax_basis_records ORDER BY recorded_at DESC, id DESC LIMIT 200;

-- name: InsertTaxDepositRecord :one
INSERT INTO tax_deposit_records (
    obligation_id, amount_cents, currency, reference, idempotency_key,
    created_by)
VALUES (sqlc.arg(obligation_id)::uuid, sqlc.arg(amount_cents)::bigint,
    sqlc.arg(currency)::text, sqlc.arg(reference)::text,
    sqlc.arg(idempotency_key)::text, sqlc.narg(created_by)::uuid)
ON CONFLICT (idempotency_key) DO NOTHING
RETURNING *;

-- name: ListTaxDepositRecords :many
SELECT * FROM tax_deposit_records ORDER BY created_at DESC, id DESC LIMIT 200;

-- name: InsertTaxCalendarDeadlineNotification :one
INSERT INTO tax_deadline_notifications (notification_key, kind, due_date)
VALUES (sqlc.arg(notification_key)::text, sqlc.arg(kind)::text,
    sqlc.arg(due_date)::date)
ON CONFLICT (notification_key) DO NOTHING
RETURNING *;
