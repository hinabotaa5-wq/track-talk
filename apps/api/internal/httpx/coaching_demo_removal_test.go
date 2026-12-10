package httpx_test

import (
	"context"
	"os"
	"testing"
)

// T6（本体 #1546）：migration 000225 の up でデモ招待コードの表と profiles.coaching_demo が消え、
// down で 000050 と同じ形に作り直せて、もう一度 up できる。
func TestDropCoachingDemoCodesMigrationRoundTrip(t *testing.T) {
	_ = setup(t)
	ctx := context.Background()
	pool := coachEmailPool(t)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	run := func(direction string) {
		t.Helper()
		source, err := os.ReadFile("../../migrations/000225_drop_coaching_demo_codes." + direction + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, string(source)); err != nil {
			t.Fatalf("%s: %v", direction, err)
		}
	}
	state := func() (string, string, bool) {
		t.Helper()
		var table, column string
		var rls bool
		if err := tx.QueryRow(ctx, `SELECT
			coalesce((SELECT string_agg(column_name || ':' || data_type || ':' || is_nullable, ',' ORDER BY ordinal_position)
				FROM information_schema.columns WHERE table_schema = 'public' AND table_name = 'coaching_demo_codes'), ''),
			coalesce((SELECT data_type || ':' || is_nullable || ':' || column_default
				FROM information_schema.columns WHERE table_schema = 'public' AND table_name = 'profiles' AND column_name = 'coaching_demo'), ''),
			coalesce((SELECT relrowsecurity FROM pg_class WHERE oid = to_regclass('public.coaching_demo_codes')), false)`).Scan(&table, &column, &rls); err != nil {
			t.Fatal(err)
		}
		return table, column, rls
	}
	if table, column, _ := state(); table != "" || column != "" {
		t.Fatalf("still present %q %q", table, column)
	}
	run("down")
	wantTable := "code:text:NO,created_at:timestamp with time zone:NO,used_by:uuid:YES,used_at:timestamp with time zone:YES"
	if table, column, rls := state(); table != wantTable || column != "boolean:NO:false" || !rls {
		t.Fatalf("after down %q %q rls=%v", table, column, rls)
	}
	run("up")
	if table, column, _ := state(); table != "" || column != "" {
		t.Fatalf("after up %q %q", table, column)
	}
}
