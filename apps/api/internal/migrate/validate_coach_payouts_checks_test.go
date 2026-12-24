package migrate_test

import (
	"context"
	"errors"
	"net/url"
	"os"
	"strings"
	"testing"

	gomigrate "github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// #2407：000314 で NOT VALID のまま付けた coach_payouts の2制約を 000320 で検証する。
// 既存行（Stripe・Wise・退会後の manual）がある DB に適用でき、適用後は2制約とも検証済みで効き、
// down で未検証に戻り（定義は 000314 のまま）、再度 up で検証済みになる。
func TestValidateCoachPayoutsChecksMigration(t *testing.T) {
	ctx := context.Background()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://tracktalk:tracktalk@127.0.0.1:55432/tracktalk?sslmode=disable"
	}
	if err := config.RequireLocalDatabase(dsn); err != nil {
		t.Fatal(err)
	}
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	defer admin.Close(ctx)
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	name := "validate_payouts_" + uuid.New().String()[:8]
	ident := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+ident); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE "+ident+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	}()
	u.Path = "/" + name
	conn, err := pgx.Connect(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	src, err := iofs.New(migrations.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	m, err := gomigrate.NewWithSourceInstance("iofs", src, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	migrateTo := func(version uint) {
		t.Helper()
		if err := m.Migrate(version); err != nil {
			t.Fatalf("migrate to %d: %v", version, err)
		}
	}
	defs := func() map[string]string {
		t.Helper()
		rows, err := conn.Query(ctx, `
SELECT conname, pg_get_constraintdef(oid) FROM pg_constraint
WHERE conrelid='coach_payouts'::regclass AND conname IN ('coach_payouts_method_check', 'coach_payouts_paid_check')`)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for rows.Next() {
			var n, d string
			if err := rows.Scan(&n, &d); err != nil {
				t.Fatal(err)
			}
			// pg_get_constraintdef は未検証の制約に " NOT VALID" を付けるので、定義の比較からは外す。
			out[n] = strings.TrimSuffix(d, " NOT VALID")
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	validated := func(version uint, want bool) {
		t.Helper()
		rows, err := conn.Query(ctx, `
SELECT conname, convalidated FROM pg_constraint
WHERE conrelid='coach_payouts'::regclass AND conname IN ('coach_payouts_method_check', 'coach_payouts_paid_check')`)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for rows.Next() {
			var name string
			var v bool
			if err := rows.Scan(&name, &v); err != nil {
				t.Fatal(err)
			}
			n++
			if v != want {
				t.Errorf("version %d: %s convalidated=%t, want %t", version, name, v, want)
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if n != 2 {
			t.Fatalf("version %d: found %d constraints, want 2", version, n)
		}
	}

	migrateTo(319)
	validated(319, false)
	before := defs()
	// 000314 以降にありうる既存行：Stripe の送金済み、Wise の送金済み、退会後の manual 送金済み、送金待ち。
	if _, err := conn.Exec(ctx, `
INSERT INTO coach_payouts (id, coach_id, month, amount_yen, status, stripe_transfer_id, paid_at, method, external_reference) VALUES
 (gen_random_uuid(), NULL, '2026-10-01', 1000, 'paid', 'tr_test_1', now(), 'stripe', NULL),
 (gen_random_uuid(), NULL, '2026-11-01', 2000, 'paid', NULL, now(), 'wise', NULL),
 (gen_random_uuid(), NULL, '2026-12-01', 3000, 'paid', NULL, now(), 'manual', 'bank-transfer-0001'),
 (gen_random_uuid(), NULL, '2026-09-01', 4000, 'pending', NULL, NULL, 'manual', NULL)`); err != nil {
		t.Fatal(err)
	}

	migrateTo(320)
	validated(320, true)
	if got := defs(); got["coach_payouts_method_check"] != before["coach_payouts_method_check"] ||
		got["coach_payouts_paid_check"] != before["coach_payouts_paid_check"] {
		t.Fatalf("constraint definitions changed:\nbefore=%v\nafter=%v", before, got)
	}

	insert := func(method, status string, paidAt bool, ref *string) error {
		t.Helper()
		_, err := conn.Exec(ctx, `
INSERT INTO coach_payouts (id, coach_id, month, amount_yen, status, paid_at, method, external_reference)
VALUES (gen_random_uuid(), NULL, '2027-01-01', 500, $1, CASE WHEN $2 THEN now() END, $3, $4)`, status, paidAt, method, ref)
		return err
	}
	isCheckViolation := func(err error, constraint string) bool {
		var pgErr *pgconn.PgError
		return errors.As(err, &pgErr) && pgErr.Code == "23514" && pgErr.ConstraintName == constraint
	}
	empty, ref := "", "bank-transfer-0002"
	if err := insert("paypal", "pending", false, nil); !isCheckViolation(err, "coach_payouts_method_check") {
		t.Errorf("unknown method: err=%v, want coach_payouts_method_check violation", err)
	}
	if err := insert("manual", "paid", true, nil); !isCheckViolation(err, "coach_payouts_paid_check") {
		t.Errorf("manual paid with NULL reference: err=%v, want coach_payouts_paid_check violation", err)
	}
	if err := insert("manual", "paid", true, &empty); !isCheckViolation(err, "coach_payouts_paid_check") {
		t.Errorf("manual paid with empty reference: err=%v, want coach_payouts_paid_check violation", err)
	}
	if err := insert("manual", "paid", true, &ref); err != nil {
		t.Errorf("manual paid with paid_at and reference: %v", err)
	}

	migrateTo(319)
	validated(319, false)
	if got := defs(); got["coach_payouts_method_check"] != before["coach_payouts_method_check"] ||
		got["coach_payouts_paid_check"] != before["coach_payouts_paid_check"] {
		t.Fatalf("down changed constraint definitions:\nbefore=%v\nafter=%v", before, got)
	}
	migrateTo(320)
	validated(320, true)
	// 000314 の down まで戻しても、000320 の down が付け直した制約を名前で落とせる（manual 行は消してから）。
	if _, err := conn.Exec(ctx, `DELETE FROM coach_payouts WHERE method='manual'`); err != nil {
		t.Fatal(err)
	}
	migrateTo(313)
	migrateTo(320)
	validated(320, true)
}
