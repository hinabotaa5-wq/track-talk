package migrate_test

import (
	"context"
	"errors"
	"net/url"
	"os"
	"testing"
	"time"

	gomigrate "github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// 版286で、公開 API の実行ロール（track_talk_api）が /health・/version の照合（public.schema_migrations の版と dirty）を
// 読めること。版285では本番と同じく permission denied（42501）になること（2026-12-18 デプロイ1回目の障害の再現）。
// 書き込みは付かないこと、down で読み取りが外れること、ロールの無い環境でも up・down が通ること。
func TestAPIReadSchemaMigrations(t *testing.T) {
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
	name := "schema_read_" + uuid.New().String()[:8]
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
			// 同時に走る他パッケージのテストが共有 DB で migration を当てると、作ったロールに権限が付く。
			// 共有 DB 側の付与を外してから消す（そのテストは所有者ロールで動くので影響しない）。
			// 他パッケージが隔離 DB を使っている間はそちらの付与が残るので、その DB が消えるまで少し待って繰り返す。
			// 消せなくても試験の判定には関係しない（後続の試験はロールの有無どちらでも通る）ので、記録だけ残す。
			var dropErr error
			for i := 0; i < 20; i++ {
				if _, err := admin.Exec(ctx, "DROP OWNED BY "+role); err != nil {
					t.Errorf("drop owned: %v", err)
					break
				}
				if _, dropErr = admin.Exec(ctx, "DROP ROLE "+role); dropErr == nil {
					break
				}
				time.Sleep(time.Second)
			}
			if dropErr != nil {
				t.Logf("role %s left in place: %v", role, dropErr)
			}
		}
	}()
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

	// ロール不在：ロールの無い環境でも up・down・up が通る。
	if !roleExisted {
		migrateTo(286)
		migrateTo(285)
		// 本番の実行ロールは BYPASSRLS（RLS を有効にした方針0件の表も読む）。
		if _, err := admin.Exec(ctx, "CREATE ROLE "+role+" BYPASSRLS"); err != nil {
			t.Fatal(err)
		}
		createdRole = true
	} else {
		migrateTo(285)
	}

	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Database = name
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	if _, err := c.Exec(ctx, `GRANT USAGE ON SCHEMA public TO `+role); err != nil {
		t.Fatal(err)
	}
	// readAsAPI は API の /health と同じ文を実行ロールで流す（常にロールバック）。
	readAsAPI := func() (uint, bool, error) {
		t.Helper()
		tx, err := c.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		if _, err := tx.Exec(ctx, "SET LOCAL ROLE "+role); err != nil {
			t.Fatal(err)
		}
		var v uint
		var dirty bool
		err = tx.QueryRow(ctx, "SELECT version,dirty FROM public.schema_migrations").Scan(&v, &dirty)
		return v, dirty, err
	}
	denied := func(err error) bool {
		var pgErr *pgconn.PgError
		return errors.As(err, &pgErr) && pgErr.Code == "42501"
	}

	// 再現：版285では読めない。
	if _, _, err := readAsAPI(); !denied(err) {
		t.Fatalf("285: expected 42501, got %v", err)
	}
	// 解消：版286では版と dirty を読める。
	migrateTo(286)
	v, dirty, err := readAsAPI()
	if err != nil || v != 286 || dirty {
		t.Fatalf("286: version=%d dirty=%v err=%v", v, dirty, err)
	}
	// 書き込みは付かない。
	for _, priv := range []string{"INSERT", "UPDATE", "DELETE", "TRUNCATE"} {
		var ok bool
		if err := c.QueryRow(ctx, `SELECT has_table_privilege($1, 'public.schema_migrations', $2)`, role, priv).Scan(&ok); err != nil || ok {
			t.Fatalf("286: %s granted=%v err=%v", priv, ok, err)
		}
	}
	// down で読み取りが外れ、up で戻る。
	migrateTo(285)
	if _, _, err := readAsAPI(); !denied(err) {
		t.Fatalf("down: expected 42501, got %v", err)
	}
	migrateTo(286)
	if _, _, err := readAsAPI(); err != nil {
		t.Fatalf("up again: %v", err)
	}
}
