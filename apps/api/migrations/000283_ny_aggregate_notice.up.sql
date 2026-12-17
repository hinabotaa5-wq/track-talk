CREATE TABLE ny_aggregate_notice_state (
    coach_id uuid PRIMARY KEY REFERENCES coach_matrix_records(coach_id) ON DELETE CASCADE,
    kind text NOT NULL CHECK (kind IN ('over_600','unverifiable')),
    notified_at timestamptz NOT NULL,
    effective_cents bigint NOT NULL CHECK (effective_cents >= 0)
);
ALTER TABLE ny_aggregate_notice_state ENABLE ROW LEVEL SECURITY;
