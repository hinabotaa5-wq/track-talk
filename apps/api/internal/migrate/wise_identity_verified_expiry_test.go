package migrate_test

import (
	"context"
	"errors"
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

// Wise 本人確認の印の失効トリガー（migration 000206、本体 #1161）の往復テスト。
// 000204 まで適用した DB に up を当てると版 206・dirty=false になり、トリガー2つと関数2つができること、
// down で作成物だけが消え（列 wise_identity_verified_at は残る）、up の再適用で戻ることを確かめる。
// 本件は DDL のみで実行ロール（track_talk_api）に依存しない。ロールが無い環境でも通ることは、
// ロールの無いクラスタ（CI・ローカルの既定）でこのテストが通ることで確かめる。
func TestWiseIdentityVerifiedExpiryMigration(t *testing.T) {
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
	var roleExists bool
	if err := admin.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname='track_talk_api')`).Scan(&roleExists); err != nil {
		t.Fatal(err)
	}
	t.Logf("track_talk_api role exists: %v", roleExists)

	name := "wise_expiry_" + uuid.New().String()[:8]
	ident := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+ident); err != nil {
		t.Fatalf("create isolated test database: %v", err)
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Database = name
	parsedURL, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	parsedURL.Path = "/" + name
	migrationURL := parsedURL.String()
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		conn.Close(ctx)
		drop, err := pgx.Connect(ctx, dsn)
		if err != nil {
			t.Errorf("drop test database connect: %v", err)
			return
		}
		defer drop.Close(ctx)
		if _, err := drop.Exec(ctx, "DROP DATABASE IF EXISTS "+ident+" WITH (FORCE)"); err != nil {
			t.Errorf("drop test database: %v", err)
		}
	})
	migrateTo := func(version uint) {
		t.Helper()
		src, err := iofs.New(migrations.FS, ".")
		if err != nil {
			t.Fatal(err)
		}
		m, err := gomigrate.NewWithSourceInstance("iofs", src, migrationURL)
		if err != nil {
			t.Fatal(err)
		}
		defer m.Close()
		if err := m.Migrate(version); err != nil && !errors.Is(err, gomigrate.ErrNoChange) {
			t.Fatalf("migrate to %d: %v", version, err)
		}
	}
	version := func() (int64, bool) {
		t.Helper()
		var v int64
		var dirty bool
		if err := conn.QueryRow(ctx, `SELECT version, dirty FROM schema_migrations`).Scan(&v, &dirty); err != nil {
			t.Fatal(err)
		}
		return v, dirty
	}
	count := func(sql string) int {
		t.Helper()
		var n int
		if err := conn.QueryRow(ctx, sql).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	const triggers = `SELECT count(*)::int FROM pg_trigger
		WHERE NOT tgisinternal AND (
			(tgrelid = 'public.coach_profiles'::regclass AND tgname = 'expire_wise_identity') OR
			(tgrelid = 'public.profiles'::regclass AND tgname = 'expire_coach_wise_identity'))`
	const functions = `SELECT count(*)::int FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
		WHERE n.nspname = 'public' AND p.proname IN ('expire_coach_wise_identity', 'expire_coach_wise_identity_on_nickname')`
	const column = `SELECT count(*)::int FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'coach_profiles' AND column_name = 'wise_identity_verified_at'`
	// 他の作成物が down で消えていないことを見るため、トリガー・関数の総数を控えておく。
	const allTriggers = `SELECT count(*)::int FROM pg_trigger WHERE NOT tgisinternal`
	const allFunctions = `SELECT count(*)::int FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace WHERE n.nspname NOT IN ('pg_catalog', 'information_schema')`

	migrateTo(204)
	if v, dirty := version(); v != 204 || dirty {
		t.Fatalf("baseline version %d dirty=%v", v, dirty)
	}
	baseTriggers, baseFunctions := count(allTriggers), count(allFunctions)
	if count(triggers) != 0 || count(functions) != 0 {
		t.Fatal("expiry objects exist before 000206")
	}

	for round := 1; round <= 2; round++ {
		migrateTo(206)
		if v, dirty := version(); v != 206 || dirty {
			t.Fatalf("round %d: version %d dirty=%v", round, v, dirty)
		}
		if n := count(triggers); n != 2 {
			t.Fatalf("round %d: triggers %d", round, n)
		}
		if n := count(functions); n != 2 {
			t.Fatalf("round %d: functions %d", round, n)
		}
		if count(allTriggers) != baseTriggers+2 || count(allFunctions) != baseFunctions+2 {
			t.Fatalf("round %d: unexpected objects added", round)
		}
		// 関数は PUBLIC から実行できない（トリガー経由でだけ動く）。
		if n := count(`SELECT count(*)::int FROM pg_proc WHERE proname IN ('expire_coach_wise_identity', 'expire_coach_wise_identity_on_nickname')
			AND has_function_privilege('public', oid, 'EXECUTE')`); n != 0 {
			t.Fatalf("round %d: PUBLIC can execute %d functions", round, n)
		}

		migrateTo(204)
		if v, dirty := version(); v != 204 || dirty {
			t.Fatalf("round %d down: version %d dirty=%v", round, v, dirty)
		}
		if count(triggers) != 0 || count(functions) != 0 {
			t.Fatalf("round %d: down left expiry objects", round)
		}
		if count(allTriggers) != baseTriggers || count(allFunctions) != baseFunctions {
			t.Fatalf("round %d: down removed other objects", round)
		}
		if count(column) != 1 {
			t.Fatalf("round %d: down dropped wise_identity_verified_at", round)
		}
	}
	migrateTo(206)
}
