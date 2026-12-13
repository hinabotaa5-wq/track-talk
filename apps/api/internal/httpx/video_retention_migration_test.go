package httpx_test

import (
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func TestVideoRetentionMigrationBackfillAndNoOpDown(t *testing.T) {
	setup(t)
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	run := func(direction string) {
		t.Helper()
		sql, err := os.ReadFile("../../migrations/000245_video_retention_policy." + direction + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		exec(string(sql))
	}

	owner, returned, expired, active, missing := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	exec("DELETE FROM video_retention_migration")
	exec("INSERT INTO profiles (id) VALUES ($1)", owner)
	exec(`INSERT INTO review_requests
(id, requester_id, tier, event, focus, status, due_at, video_public_id, returned_at, retention_policy)
VALUES
($1, $5, 'coach', '100m', ARRAY['start'], 'returned', now(), $6, now() - interval '10 days', 'legacy'),
($2, $5, 'coach', '100m', ARRAY['start'], 'expired', now(), $7, NULL, 'legacy'),
($3, $5, 'coach', '100m', ARRAY['start'], 'in_review', now(), $8, NULL, 'legacy'),
($4, $5, 'coach', '100m', ARRAY['start'], 'returned', now(), $9, NULL, 'legacy')`,
		returned, expired, active, missing, owner, coachingVideoID(), coachingVideoID(), coachingVideoID(), coachingVideoID())
	run("up")
	var applied, anchor, oldUntil, selection time.Time
	if err := tx.QueryRow(ctx, `SELECT m.applied_at, r.retention_anchor_at, r.video_retention_until, r.retention_selection_deadline
FROM review_requests r CROSS JOIN video_retention_migration m WHERE r.id = $1`, returned).
		Scan(&applied, &anchor, &oldUntil, &selection); err != nil {
		t.Fatal(err)
	}
	if oldUntil.Sub(anchor) != 7*24*time.Hour || selection.Sub(applied) != 30*24*time.Hour {
		t.Fatalf("legacy anchor %s old %s selection %s migration %s", anchor, oldUntil, selection, applied)
	}
	var stillActive, missingFallback bool
	if err := tx.QueryRow(ctx, `SELECT
 (SELECT retention_anchor_at IS NULL AND video_retention_until IS NULL FROM review_requests WHERE id = $1),
 (SELECT retention_anchor_at = $3 AND video_retention_until = $3 + interval '720 hours' FROM review_requests WHERE id = $2)`,
		active, missing, applied).Scan(&stillActive, &missingFallback); err != nil {
		t.Fatal(err)
	}
	if !stillActive || !missingFallback {
		t.Fatalf("active preserved = %t, missing dates fallback = %t", stillActive, missingFallback)
	}

	exec(`INSERT INTO video_retention_consents (root_type, root_id, user_id, version, selected_days, selection_deadline)
VALUES ('review',$1,$2,'test',180,$3)`, returned, owner, selection)
	exec(`INSERT INTO video_deletion_evidence (root_type, root_id, asset_id, owner_role, requested_at, outcome)
VALUES ('review',$1,'example','player',now(),'deleted')`, returned)
	run("down")
	run("up")
	var consentRows, evidenceRows int
	var unchanged time.Time
	if err := tx.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM video_retention_consents WHERE root_id = $1),
 (SELECT count(*) FROM video_deletion_evidence WHERE root_id = $1),
 (SELECT retention_selection_deadline FROM review_requests WHERE id = $1)`, returned).
		Scan(&consentRows, &evidenceRows, &unchanged); err != nil {
		t.Fatal(err)
	}
	if consentRows != 1 || evidenceRows != 1 || !unchanged.Equal(selection) {
		t.Fatalf("round trip: %d consents, %d evidence, deadline %s", consentRows, evidenceRows, unchanged)
	}
}
