package httpx_test

import (
	"context"
	"testing"
)

// Issue #1451: migration 000221 revokes the UPDATE privilege that
// production held on signup_proof_consumptions even though migration
// 000217 never granted it. The API only inserts, reads and deletes
// consumption rows, so UPDATE must go while the intended grants stay.
func TestSignupProofMigration221RevokesUpdate(t *testing.T) {
	setup(t)
	ctx := context.Background()
	tx, err := migrationConn(t).Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	exec := func(sql string) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	priv := func(verb string, want bool) {
		t.Helper()
		var got bool
		sql := `SELECT has_table_privilege('track_talk_api', 'public.signup_proof_consumptions', '` + verb + `')`
		if err := tx.QueryRow(ctx, sql).Scan(&got); err != nil || got != want {
			t.Fatalf("%s: got %t, want %t (%v)", verb, got, want, err)
		}
	}

	const up = "000221_signup_proof_revoke_update.up.sql"
	const down = "000221_signup_proof_revoke_update.down.sql"

	exec(`DO $$ BEGIN
		IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname='track_talk_api') THEN
			CREATE ROLE track_talk_api NOLOGIN NOBYPASSRLS;
		END IF;
	END $$;`)

	// Recreate the drifted production state: the three grants migration
	// 000217 intended, plus the extra UPDATE measured in production.
	exec(`GRANT SELECT, INSERT, DELETE, UPDATE ON public.signup_proof_consumptions TO track_talk_api`)
	priv("UPDATE", true)
	priv("SELECT", true)
	priv("INSERT", true)
	priv("DELETE", true)

	exec(migrationSQL(t, up))
	priv("UPDATE", false)
	priv("SELECT", true)
	priv("INSERT", true)
	priv("DELETE", true)

	// REVOKE is a no-op when the privilege is already gone: applying
	// up twice must not error and must keep the other grants.
	exec(migrationSQL(t, up))
	priv("UPDATE", false)
	priv("SELECT", true)
	priv("INSERT", true)
	priv("DELETE", true)

	exec(migrationSQL(t, down))
	priv("UPDATE", true)
	priv("SELECT", true)
	priv("INSERT", true)
	priv("DELETE", true)

	exec(migrationSQL(t, up))
	priv("UPDATE", false)
}
