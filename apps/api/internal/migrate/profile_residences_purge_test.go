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

// #2349：版310で、退会済み（deleted_accounts にある）UUID の居住国・州の申告だけが消え、
// 現役ユーザーと登録途中（profiles も deleted_accounts もない）の申告は残ること。
// 退会の実行ロール（track_talk_api）が申告を DELETE できること。
// down は何もしない（消した申告は戻らない）こと、up・down・up が往復できること。
func TestProfileResidencesPurgeMigration(t *testing.T) {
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
	const role = "track_talk_api"
	var roleExisted bool
	if err := admin.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname=$1)`, role).Scan(&roleExisted); err != nil {
		t.Fatal(err)
	}
	createdRole := false
	if !roleExisted {
		if _, err := admin.Exec(ctx, "CREATE ROLE "+role+" NOLOGIN"); err != nil {
			t.Fatal(err)
		}
		createdRole = true
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	name := "residence_purge_" + uuid.New().String()[:8]
	ident := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+ident); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE "+ident+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
		if createdRole {
			if _, err := admin.Exec(ctx, "DROP ROLE "+role); err != nil {
				t.Error(err)
			}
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
		if err := m.Migrate(version); err != nil && err != gomigrate.ErrNoChange {
			t.Fatalf("migrate to %d: %v", version, err)
		}
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	has := func(id uuid.UUID) bool {
		t.Helper()
		var ok bool
		if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM profile_residences WHERE user_id=$1)`, id).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		return ok
	}

	migrateTo(309)
	active, activeUS, withdrawn, withdrawnUS, pending := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	exec(`INSERT INTO profiles (id) VALUES ($1), ($2)`, active, activeUS)
	exec(`INSERT INTO deleted_accounts (id) VALUES ($1), ($2)`, withdrawn, withdrawnUS)
	exec(`INSERT INTO profile_residences (user_id, country) VALUES ($1, 'JP'), ($2, 'JP'), ($3, 'JP')`, active, withdrawn, pending)
	exec(`INSERT INTO profile_residences (user_id, country, state) VALUES ($1, 'US', 'CA'), ($2, 'US', 'WA')`, activeUS, withdrawnUS)

	migrateTo(310)
	for _, c := range []struct {
		label string
		id    uuid.UUID
		want  bool
	}{
		{"active JP", active, true},
		{"active US", activeUS, true},
		{"withdrawn JP", withdrawn, false},
		{"withdrawn US", withdrawnUS, false},
		// 登録フックが profiles 作成前に書いた行は、登録途中と区別できないので残す。
		{"registration in progress", pending, true},
	} {
		if got := has(c.id); got != c.want {
			t.Fatalf("310 %s: residence present=%t, want %t", c.label, got, c.want)
		}
	}
	var deleted int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM deleted_accounts WHERE id IN ($1, $2)`, withdrawn, withdrawnUS).Scan(&deleted); err != nil || deleted != 2 {
		t.Fatalf("deleted_accounts must be kept: %d %v", deleted, err)
	}
	var canDelete bool
	if err := conn.QueryRow(ctx, `SELECT has_table_privilege($1, 'profile_residences', 'DELETE')`, role).Scan(&canDelete); err != nil || !canDelete {
		t.Fatalf("310: %s cannot DELETE profile_residences: %v", role, err)
	}

	// down は何もしない。消した申告は戻らず、残した申告も消えない。
	migrateTo(309)
	if has(withdrawn) || has(withdrawnUS) || !has(active) || !has(pending) {
		t.Fatal("309 (down): residences changed by down migration")
	}
	migrateTo(310)
	if has(withdrawn) || !has(active) || !has(activeUS) || !has(pending) {
		t.Fatal("310 (re-up): unexpected residences")
	}
}
