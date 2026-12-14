-- A23 (US-11/CM-00): launch gate persistence. No rows are seeded:
-- an empty checklist and a missing state row are unknown values and
-- US sales stay closed (fail-closed). Gate satisfaction is never
-- fabricated here; B items are recorded only when actually checked
-- with evidence.
CREATE TABLE launch_gate_checks (
    gate_id text PRIMARY KEY,
    status text NOT NULL CHECK (status IN ('pending', 'pass', 'fail', 'accepted')),
    evidence text NOT NULL DEFAULT '',
    checked_by text NOT NULL,
    checked_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (status NOT IN ('pass', 'accepted') OR evidence <> '')
);
ALTER TABLE launch_gate_checks ENABLE ROW LEVEL SECURITY;

CREATE TABLE launch_gate_state (
    id integer PRIMARY KEY CHECK (id = 1),
    tier1_stopped boolean NOT NULL,
    reason text NOT NULL DEFAULT '',
    updated_by text NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE launch_gate_state ENABLE ROW LEVEL SECURITY;
