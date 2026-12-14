-- name: ListCoachesForMatrix :many
SELECT profile_id, name, status FROM coach_profiles ORDER BY name, profile_id;

-- name: ListCoachMatrixRecords :many
SELECT * FROM coach_matrix_records ORDER BY coach_id;

-- name: GetCoachMatrix :one
SELECT * FROM coach_matrix_records WHERE coach_id = sqlc.arg(coach_id)::uuid;

-- name: LockCoachProfileForMatrix :one
SELECT profile_id FROM coach_profiles
WHERE profile_id = sqlc.arg(coach_id)::uuid FOR UPDATE;

-- name: UpsertCoachMatrix :one
INSERT INTO coach_matrix_records (
    coach_id, work_country, work_state, work_city, residence_country,
    tax_status, withholding_setup_done, abc, irs, flsa, insurance,
    freelance, contract, final_consent, final_consent_version,
    final_consent_at, ny_payment_aggregate_cents, ny_written_contract_done,
    reassessment_pending, events, updated_by)
VALUES (
    sqlc.arg(coach_id)::uuid, sqlc.arg(work_country)::text,
    sqlc.arg(work_state)::text, sqlc.arg(work_city)::text,
    sqlc.arg(residence_country)::text, sqlc.arg(tax_status)::text,
    sqlc.arg(withholding_setup_done)::boolean, sqlc.arg(abc)::text,
    sqlc.arg(irs)::text, sqlc.arg(flsa)::text, sqlc.arg(insurance)::text,
    sqlc.arg(freelance)::text, sqlc.arg(contract)::text,
    sqlc.arg(final_consent)::text, sqlc.arg(final_consent_version)::text,
    sqlc.narg(final_consent_at)::timestamptz,
    sqlc.arg(ny_payment_aggregate_cents)::bigint,
    sqlc.arg(ny_written_contract_done)::boolean,
    sqlc.arg(reassessment_pending)::boolean, sqlc.arg(events)::jsonb,
    sqlc.narg(updated_by)::uuid)
ON CONFLICT (coach_id) DO UPDATE SET
    work_country = EXCLUDED.work_country,
    work_state = EXCLUDED.work_state,
    work_city = EXCLUDED.work_city,
    residence_country = EXCLUDED.residence_country,
    tax_status = EXCLUDED.tax_status,
    withholding_setup_done = EXCLUDED.withholding_setup_done,
    abc = EXCLUDED.abc, irs = EXCLUDED.irs, flsa = EXCLUDED.flsa,
    insurance = EXCLUDED.insurance, freelance = EXCLUDED.freelance,
    contract = EXCLUDED.contract, final_consent = EXCLUDED.final_consent,
    final_consent_version = EXCLUDED.final_consent_version,
    final_consent_at = EXCLUDED.final_consent_at,
    ny_payment_aggregate_cents = EXCLUDED.ny_payment_aggregate_cents,
    ny_written_contract_done = EXCLUDED.ny_written_contract_done,
    reassessment_pending = EXCLUDED.reassessment_pending,
    events = EXCLUDED.events, updated_by = EXCLUDED.updated_by,
    updated_at = now()
RETURNING *;
