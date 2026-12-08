package httpx_test

import (
	"context"
	"testing"
)

func TestSignupProofMigration217RoundTripAndRLS(t *testing.T) {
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
	check := func(sql string, want bool) {
		t.Helper()
		var got bool
		if err := tx.QueryRow(ctx, sql).Scan(&got); err != nil || got != want {
			t.Fatalf("%s: got %t, want %t (%v)", sql, got, want, err)
		}
	}

	const up = "000217_signup_proof_consumptions.up.sql"
	const down = "000217_signup_proof_consumptions.down.sql"
	exec(migrationSQL(t, down))
	check(`SELECT to_regclass('public.signup_proof_consumptions') IS NULL`, true)
	exec(`DO $$ BEGIN
		IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname='track_talk_api') THEN
			CREATE ROLE track_talk_api NOLOGIN NOBYPASSRLS;
		END IF;
	END $$;
		CREATE ROLE signup_proof_rls_test NOLOGIN NOBYPASSRLS;
		GRANT track_talk_api TO signup_proof_rls_test;
		GRANT USAGE ON SCHEMA public TO signup_proof_rls_test;`)
	exec(migrationSQL(t, up))
	check(`SELECT relrowsecurity FROM pg_class WHERE oid='public.signup_proof_consumptions'::regclass`, true)
	check(`SELECT to_regclass('public.signup_proof_consumptions_expiry_idx') IS NOT NULL`, true)
	check(`SELECT count(*) = 3 FROM pg_policies
		WHERE schemaname='public' AND tablename='signup_proof_consumptions'
			AND 'track_talk_api' = ANY(roles)`, true)
	exec(`SET LOCAL ROLE signup_proof_rls_test;
		INSERT INTO public.signup_proof_consumptions(jti_sha256,expires_at) VALUES
		(decode(repeat('a0',32),'hex'), statement_timestamp()+interval '1 day'),
		(decode(repeat('b0',32),'hex'), statement_timestamp()-interval '1 day');`)
	check(`WITH deleted AS (DELETE FROM public.signup_proof_consumptions RETURNING jti_sha256)
		SELECT count(*) = 1 AND bool_and(jti_sha256=decode(repeat('b0',32),'hex')) FROM deleted`, true)
	check(`SELECT count(*) = 1 AND bool_and(jti_sha256=decode(repeat('a0',32),'hex'))
		FROM public.signup_proof_consumptions`, true)
	exec("RESET ROLE")
	exec(migrationSQL(t, down))
	check(`SELECT to_regclass('public.signup_proof_consumptions') IS NULL`, true)
	exec(migrationSQL(t, up))
	check(`SELECT count(*) = 3 FROM pg_policies
		WHERE schemaname='public' AND tablename='signup_proof_consumptions'`, true)
}
