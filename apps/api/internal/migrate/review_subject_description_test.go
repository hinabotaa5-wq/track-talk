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
)

// 「動画の中でどの選手か」の列（migration 000208、本体 #1175）の往復テスト。
// 直前の版（並行 PR の 000207 があればそれ、なければ 000206）まで適用した DB に up を当てると版 208・dirty=false になり、review_requests と review_request_videos に
// subject_description 列と長さの CHECK（NULL または 1〜100字）が付くこと、down で列と CHECK が消え、up の再適用で戻ることを確かめる。
func TestReviewSubjectDescriptionMigration(t *testing.T) {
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

	name := "subject_desc_" + uuid.New().String()[:8]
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
	const columns = `SELECT count(*)::int FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name IN ('review_requests', 'review_request_videos') AND column_name = 'subject_description'`
	const checks = `SELECT count(*)::int FROM pg_constraint
		WHERE conname IN ('review_requests_subject_description_length', 'review_request_videos_subject_description_length')`
	// CHECK の中身（NULL または 1〜100字）を定義文で確かめる。
	checkExpr := func(table string) {
		t.Helper()
		var def string
		if err := conn.QueryRow(ctx, `SELECT pg_get_constraintdef(oid) FROM pg_constraint WHERE conname = $1`, table+"_subject_description_length").Scan(&def); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(def, "subject_description IS NULL") || !strings.Contains(def, "char_length(subject_description) >= 1") || !strings.Contains(def, "char_length(subject_description) <= 100") {
			t.Fatalf("%s: unexpected constraint %s", table, def)
		}
	}

	// 直前の版は migration の並びから求める（000207 は並行 PR が使うため、この PR 単体では 000206 になる）。
	prevSrc, err := iofs.New(migrations.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	prevVersion, err := prevSrc.Prev(208)
	if err != nil {
		t.Fatal(err)
	}
	prev := int64(prevVersion)
	migrateTo(uint(prev))
	if v, dirty := version(); v != prev || dirty {
		t.Fatalf("baseline version %d dirty=%v", v, dirty)
	}
	if count(columns) != 0 || count(checks) != 0 {
		t.Fatal("subject_description exists before 000208")
	}
	for round := 1; round <= 2; round++ {
		migrateTo(208)
		if v, dirty := version(); v != 208 || dirty {
			t.Fatalf("round %d: version %d dirty=%v", round, v, dirty)
		}
		if n := count(columns); n != 2 {
			t.Fatalf("round %d: columns %d", round, n)
		}
		if n := count(checks); n != 2 {
			t.Fatalf("round %d: checks %d", round, n)
		}
		checkExpr("review_requests")
		checkExpr("review_request_videos")
		migrateTo(uint(prev))
		if v, dirty := version(); v != prev || dirty {
			t.Fatalf("round %d down: version %d dirty=%v", round, v, dirty)
		}
		if count(columns) != 0 || count(checks) != 0 {
			t.Fatalf("round %d: down left subject_description", round)
		}
	}
	migrateTo(208)
}
