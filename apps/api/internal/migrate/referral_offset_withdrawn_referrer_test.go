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
	"github.com/jackc/pgx/v5/pgconn"
)

// #2154: 版301で referral_offset_apply が owner NULL（退会済みの紹介者）を 0 で受け流し、
// 版300（000295 の定義のまま）では 23502 で失敗すること、down→up でも同じに戻ることを確かめる。
func TestReferralOffsetWithdrawnReferrerMigration(t *testing.T) {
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
	name := "referral_offset_null_" + uuid.New().String()[:8]
	ident := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+ident); err != nil {
		t.Fatalf("create isolated test database: %v", err)
	}
	defer func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE "+ident+" WITH (FORCE)"); err != nil {
			t.Errorf("drop test database: %v", err)
		}
	}()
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
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := c.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%v\n%s", err, sql)
		}
	}
	apply := func(owner any, source string) (int64, error) {
		t.Helper()
		var bal int64
		err := c.QueryRow(ctx, `SELECT referral_offset_apply($1,'JPY',500,'grant_used_canceled',$2)`, owner, source).Scan(&bal)
		return bal, err
	}
	events := func() int {
		t.Helper()
		var n int
		if err := c.QueryRow(ctx, `SELECT count(*) FROM referral_offset_events`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	searchPath := func() bool {
		t.Helper()
		var ok bool
		if err := c.QueryRow(ctx, `SELECT bool_and('search_path=public' = ANY(proconfig)) FROM pg_proc
			WHERE proname IN ('referral_offset_apply','referral_cancel_grant')`).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		return ok
	}
	nullFails := func() {
		t.Helper()
		_, err := apply(nil, "null-"+uuid.NewString())
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23502" {
			t.Fatalf("NULL owner at 300: %v, want 23502", err)
		}
	}
	nullIgnored := func() {
		t.Helper()
		before := events()
		if bal, err := apply(nil, "null-"+uuid.NewString()); err != nil || bal != 0 {
			t.Fatalf("NULL owner at 301: bal=%d err=%v", bal, err)
		}
		if events() != before {
			t.Fatal("NULL owner recorded an offset event")
		}
	}

	migrateTo(300)
	nullFails()
	migrateTo(301)
	nullIgnored()
	if !searchPath() {
		t.Fatal("search_path not kept at 301")
	}
	// 在籍中の owner は従来どおり記録し、同じ source は冪等。
	owner := uuid.New()
	exec(`INSERT INTO profiles(id) VALUES ($1)`, owner)
	for i := 0; i < 2; i++ {
		if bal, err := apply(owner, "same-source"); err != nil || bal != 500 {
			t.Fatalf("owner apply #%d bal=%d err=%v", i, bal, err)
		}
	}
	migrateTo(300)
	nullFails()
	if !searchPath() {
		t.Fatal("search_path not kept after down")
	}
	migrateTo(301)
	nullIgnored()
}
