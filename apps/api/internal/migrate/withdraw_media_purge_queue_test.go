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

// 本体 #1422：版220で、cloudinary_retirements に削除待ちの2列が加わり、公開 API の実行ロール（track_talk_api）が
// 退会の積み込み（INSERT … ON CONFLICT DO UPDATE）と削除後の外し（UPDATE）を実行できること。
// UPDATE は削除待ちの2列だけで、retired_at は変えられないこと。種類と配信形式の組み合わせは決まったものだけ。
// ロールの無い環境でも up・down・up が通ること。
func TestWithdrawMediaPurgeQueueMigration(t *testing.T) {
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
	name := "purge_queue_" + uuid.New().String()[:8]
	ident := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+ident); err != nil {
		t.Fatalf("create isolated test database: %v", err)
	}
	const role = "track_talk_api"
	var roleExisted bool
	if err := admin.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname=$1)`, role).Scan(&roleExisted); err != nil {
		t.Fatal(err)
	}
	createdRole := false
	defer func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE "+ident+" WITH (FORCE)"); err != nil {
			t.Errorf("drop test database: %v", err)
		}
		if createdRole {
			if _, err := admin.Exec(ctx, "DROP ROLE "+role); err != nil {
				t.Errorf("drop role: %v", err)
			}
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
	migrateTo := func(version uint) {
		t.Helper()
		src, err := iofs.New(migrations.FS, ".")
		if err != nil {
			t.Fatal(err)
		}
		m, err := gomigrate.NewWithSourceInstance("iofs", src, parsedURL.String())
		if err != nil {
			t.Fatal(err)
		}
		defer m.Close()
		if err := m.Migrate(version); err != nil && !errors.Is(err, gomigrate.ErrNoChange) {
			t.Fatalf("migrate to %d: %v", version, err)
		}
	}

	// ロールの無い環境でも up・down が通る。
	if !roleExisted {
		migrateTo(220)
		migrateTo(218)
	} else {
		migrateTo(218)
	}
	if !roleExisted {
		if _, err := admin.Exec(ctx, "CREATE ROLE "+role+" BYPASSRLS"); err != nil {
			t.Fatal(err)
		}
		createdRole = true
	}
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	if _, err := c.Exec(ctx, `GRANT USAGE ON SCHEMA public TO `+role); err != nil {
		t.Fatal(err)
	}
	migrateTo(220)

	api, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer api.Close(ctx)
	if _, err := api.Exec(ctx, "SET ROLE "+role); err != nil {
		t.Fatal(err)
	}
	queued := "track-talk/" + uuid.NewString()
	// 退会の積み込み（同じ ID が回収済みでも削除待ちにし直す）。
	for i := 0; i < 2; i++ {
		if _, err := api.Exec(ctx, `INSERT INTO cloudinary_retirements(public_id, purge_resource, purge_delivery) VALUES($1,'image','upload')
ON CONFLICT (public_id) DO UPDATE SET purge_resource=EXCLUDED.purge_resource, purge_delivery=EXCLUDED.purge_delivery`, queued); err != nil {
			t.Fatalf("queue %d: %v", i, err)
		}
	}
	// 削除後の外し。
	if _, err := api.Exec(ctx, `UPDATE cloudinary_retirements SET purge_resource=NULL, purge_delivery=NULL WHERE public_id=$1`, queued); err != nil {
		t.Fatalf("clear: %v", err)
	}
	var pending bool
	if err := c.QueryRow(ctx, `SELECT purge_resource IS NOT NULL FROM cloudinary_retirements WHERE public_id=$1`, queued).Scan(&pending); err != nil || pending {
		t.Fatalf("pending=%v err=%v", pending, err)
	}
	// 回収した日時は実行ロールから変えられない。
	var pgErr *pgconn.PgError
	if _, err := api.Exec(ctx, `UPDATE cloudinary_retirements SET retired_at=now() WHERE public_id=$1`, queued); !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Fatalf("retired_at update was not denied: %v", err)
	}
	// 種類と配信形式は決まった組み合わせだけ。
	for _, bad := range [][2]any{{"image", "authenticated"}, {"video", nil}, {"raw", "upload"}} {
		if _, err := c.Exec(ctx, `INSERT INTO cloudinary_retirements(public_id, purge_resource, purge_delivery) VALUES($1,$2,$3)`, "track-talk/"+uuid.NewString(), bad[0], bad[1]); !errors.As(err, &pgErr) || pgErr.Code != "23514" {
			t.Fatalf("%v accepted: %v", bad, err)
		}
	}
	if _, err := c.Exec(ctx, `INSERT INTO cloudinary_retirements(public_id, purge_resource, purge_delivery) VALUES($1,'video','authenticated')`, "track-talk-coaching/"+uuid.NewString()); err != nil {
		t.Fatalf("coaching video: %v", err)
	}

	// down で列が消え、もう一度 up できる。
	migrateTo(218)
	var cols int
	if err := c.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_name='cloudinary_retirements' AND column_name LIKE 'purge_%'`).Scan(&cols); err != nil || cols != 0 {
		t.Fatalf("columns after down %d err=%v", cols, err)
	}
	migrateTo(220)
}
