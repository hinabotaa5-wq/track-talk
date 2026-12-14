-- name: ListLaunchGateChecks :many
SELECT * FROM launch_gate_checks ORDER BY gate_id;

-- name: UpsertLaunchGateCheck :one
INSERT INTO launch_gate_checks (gate_id, status, evidence, checked_by, checked_at)
VALUES (sqlc.arg(gate_id)::text, sqlc.arg(status)::text,
        sqlc.arg(evidence)::text, sqlc.arg(checked_by)::text, now())
ON CONFLICT (gate_id) DO UPDATE
SET status = EXCLUDED.status, evidence = EXCLUDED.evidence,
    checked_by = EXCLUDED.checked_by, checked_at = now(), updated_at = now()
RETURNING *;

-- name: GetLaunchGateState :one
SELECT * FROM launch_gate_state WHERE id = 1;

-- name: UpsertLaunchGateState :one
INSERT INTO launch_gate_state (id, tier1_stopped, reason, updated_by)
VALUES (1, sqlc.arg(tier1_stopped)::boolean, sqlc.arg(reason)::text,
        sqlc.arg(updated_by)::text)
ON CONFLICT (id) DO UPDATE
SET tier1_stopped = EXCLUDED.tier1_stopped, reason = EXCLUDED.reason,
    updated_by = EXCLUDED.updated_by, updated_at = now()
RETURNING *;
