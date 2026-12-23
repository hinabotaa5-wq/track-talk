package migrate_test

import (
	"context"
	"net/url"
	"os"
	"testing"

	gomigrate "github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/migrations"
	"github.com/jackc/pgx/v5"
)

// #2334 の適用・巻き戻しで、先行する #2335 の表示停止列を失わないことを確かめる。
func TestGuardianContactAfterHealthHold(t *testing.T) {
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
	name := "guardian_contact_" + uuid.New().String()[:8]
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

	check := func(version uint, wantEmail, wantValidated bool) {
		t.Helper()
		if err := m.Migrate(version); err != nil {
			t.Fatalf("migrate to %d: %v", version, err)
		}
		var hold, email, validated, safety bool
		err := conn.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM pg_attribute WHERE attrelid='review_requests'::regclass AND attname='health_hold_at' AND NOT attisdropped),
       EXISTS (SELECT FROM pg_attribute WHERE attrelid='minor_purchase_declarations'::regclass AND attname='guardian_email' AND NOT attisdropped),
       convalidated, pg_get_constraintdef(oid) LIKE '%child_safety%'
FROM pg_constraint WHERE conrelid='reports'::regclass AND conname='reports_reason_check'`).Scan(&hold, &email, &validated, &safety)
		if err != nil {
			t.Fatal(err)
		}
		if !hold || email != wantEmail || validated != wantValidated || safety != wantEmail {
			t.Fatalf("version %d: hold=%t email=%t validated=%t child_safety=%t", version, hold, email, validated, safety)
		}
	}
	check(307, false, true)
	check(308, true, false)
	check(309, true, true)
	check(307, false, true)
	check(309, true, true)
}
