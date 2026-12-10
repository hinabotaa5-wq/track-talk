package httpx_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestDBConstraints219RoundTrip(t *testing.T) {
	setup(t)
	ctx := context.Background()
	conn := migrationConn(t)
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
	reject := func(sql, constraint string, args ...any) {
		t.Helper()
		savepoint, err := tx.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, err = savepoint.Exec(ctx, sql, args...)
		if rollbackErr := savepoint.Rollback(ctx); rollbackErr != nil {
			t.Fatal(rollbackErr)
		}
		var dbErr *pgconn.PgError
		if !errors.As(err, &dbErr) || dbErr.ConstraintName != constraint {
			t.Fatalf("want violation %s, got %v", constraint, err)
		}
	}

	const up = "000219_db_constraints.up.sql"
	const down = "000219_db_constraints.down.sql"
	exec(migrationSQL(t, down))
	exec(migrationSQL(t, up))
	exec(migrationSQL(t, down))
	exec(migrationSQL(t, up))
	exec(migrationSQL(t, "000229_minor_guardian_consent_kinds.up.sql"))

	// Apply each installed CHECK to a fixture with just the affected column,
	// so the result depends on the migration and not an unrelated column or FK.
	for _, column := range []struct {
		table, name string
		min, max    int
		nullable    bool
	}{
		{"coaching_contracts", "price_yen", 1, 2147483647, false},
		{"coaching_contracts", "support_refund_amount_yen", 1, 2147483647, true},
		{"coaching_contracts", "travel_fee_yen", 0, 100000, false},
		{"coaching_absence_extensions", "price_yen", 1, 2147483647, false},
		{"guardian_notices", "amount_yen", 0, 2147483647, true},
		{"minor_purchase_declarations", "amount_yen", 0, 2147483647, true},
		{"guardian_consent_events", "self_pay_limit_yen", 1, 2147483647, true},
		{"guardian_consent_events", "previous_self_pay_limit_yen", 1, 2147483647, true},
	} {
		constraint := column.table + "_" + column.name + "_check"
		var definition string
		var validated bool
		if err := tx.QueryRow(ctx, `SELECT pg_get_constraintdef(oid), convalidated FROM pg_constraint
			WHERE conrelid = $1::text::regclass AND conname = $2`, column.table, constraint).Scan(&definition, &validated); err != nil || !validated {
			t.Fatalf("%s not validated: %v", constraint, err)
		}
		exec(fmt.Sprintf("CREATE TEMP TABLE check_amount (%s integer, CONSTRAINT %s %s)", column.name, constraint, definition))
		insert := "INSERT INTO check_amount VALUES ($1)"
		exec(insert, column.min)
		exec(insert, column.max)
		if column.nullable {
			exec(insert, nil)
		}
		reject(insert, constraint, -1)
		if column.min > 0 {
			reject(insert, constraint, 0)
		}
		if column.max < 2147483647 {
			reject(insert, constraint, column.max+1)
		}
		exec("DROP TABLE check_amount")
	}

	profile := uuid.New()
	exec(`INSERT INTO profiles(id,nickname) VALUES ($1,'CHECK test')`, profile)
	const notification = `INSERT INTO notification_jobs (id,kind,recipient_id) VALUES (gen_random_uuid(),$1,$2)`
	for _, kind := range []string{"recruitment_post", "practice_application", "practice_accepted", "practice_rate", "post_like", "comment_reply", "comment", "coach_rejected", "coach_identity_end", "review_offer"} {
		exec(notification, kind, profile)
	}
	reject(notification, "notification_jobs_kind_check", "unknown", profile)
	const consent = `INSERT INTO privacy_consents (user_id,kind,version) VALUES ($1,$2,'migration-test')`
	exec(consent, profile, "overseas")
	exec(consent, profile, "overseas-guardian")
	exec(consent, profile, "injury-health")
	reject(consent, "privacy_consents_kind_check", profile, "unknown")

	for _, name := range []string{"coach_prices_application_id_fkey", "coaching_messages_review_submission_id_fkey"} {
		var valid bool
		if err := tx.QueryRow(ctx, `SELECT convalidated AND confdeltype='n' FROM pg_constraint
			WHERE conname=$1 AND connamespace='public'::regnamespace`, name).Scan(&valid); err != nil || !valid {
			t.Fatalf("%s: want validated ON DELETE SET NULL, got %t (%v)", name, valid, err)
		}
	}
}
