package httpx_test

import (
	"context"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// 本体 #1576 T4：migration 000232 の up で coach_profiles.proof_image_public_id が全件 NULL になる。
// down は何もせず（NULL 化は戻せない）、down の後に up を再適用できる。列自体は残る。
func TestClearCoachProofImageMigrationRoundTrip(t *testing.T) {
	_ = setup(t)
	ctx := context.Background()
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
			t.Fatalf("%s: %v", sql, err)
		}
	}
	run := func(direction string) {
		t.Helper()
		source, err := os.ReadFile("../../migrations/000232_clear_coach_proof_image." + direction + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		exec(string(source))
	}
	proofImage := func(id uuid.UUID) *string {
		t.Helper()
		var got *string
		if err := tx.QueryRow(ctx, `SELECT proof_image_public_id FROM coach_profiles WHERE profile_id=$1`, id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}

	withImage, withoutImage := uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{withImage, withoutImage} {
		exec(`INSERT INTO profiles (id, nickname) VALUES ($1, 'p')`, id)
	}
	exec(`INSERT INTO coach_profiles (profile_id, tier, events, best_record, achievements, years, status, reviewed_at, proof_image_public_id)
		VALUES ($1, 'coach', ARRAY['100m'], '-', '-', 1, 'approved', now(), 'track-talk/proof-1')`, withImage)
	exec(`INSERT INTO coach_profiles (profile_id, tier, events, best_record, achievements, years, status, reviewed_at, proof_image_public_id)
		VALUES ($1, 'coach', ARRAY['100m'], '-', '-', 1, 'approved', now(), NULL)`, withoutImage)

	run("up")
	if got := proofImage(withImage); got != nil {
		t.Fatalf("after up proof_image_public_id=%q, want NULL", *got)
	}
	if got := proofImage(withoutImage); got != nil {
		t.Fatalf("after up proof_image_public_id=%q, want NULL", *got)
	}

	// down は何もしない。値を入れ直してから down しても消えず、up の再適用で再び NULL になる。
	exec(`UPDATE coach_profiles SET proof_image_public_id='track-talk/proof-2' WHERE profile_id=$1`, withImage)
	run("down")
	if got := proofImage(withImage); got == nil || *got != "track-talk/proof-2" {
		t.Fatalf("after down proof_image_public_id=%v, want track-talk/proof-2", got)
	}
	run("up")
	if got := proofImage(withImage); got != nil {
		t.Fatalf("after re-up proof_image_public_id=%q, want NULL", *got)
	}
}
