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
)

// 版323で、公開 API の実行ロール（track_talk_api）が inquiries を UPDATE できること（#2460）。
// 版322では本番と同じく表・admin_seen_at 列・responded_at 列とも UPDATE 権限が無く、
// 既読化と応答記録が 42501 で失敗していた。down で外れ、再 up で戻ること、
// ロールの無い環境でも up・down が通ること。
func TestInquiriesUpdateGrantMigration(t *testing.T) {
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
	name := "inquiries_grant_" + uuid.New().String()[:8]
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
		migrateTo(333)
		migrateTo(332)
		migrateTo(333)
		migrateTo(323)
		migrateTo(322)
		// 本番の実行ロールは BYPASSRLS（RLS を有効にした方針0件の表も更新する）。
		if _, err := admin.Exec(ctx, "CREATE ROLE "+role+" BYPASSRLS"); err != nil {
			t.Fatal(err)
		}
		createdRole = true
	} else {
		migrateTo(322)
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
	// 本番では SELECT・INSERT は既に付いており（一覧・件数・投稿が動いている）、
	// 足りないのは UPDATE だけ。その状態を再現する。
	if _, err := c.Exec(ctx, `GRANT USAGE ON SCHEMA public TO `+role); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Exec(ctx, `GRANT SELECT, INSERT ON TABLE public.inquiries TO `+role); err != nil {
		t.Fatal(err)
	}
	canUpdate := func() (table, seen, responded bool) {
		t.Helper()
		err := c.QueryRow(ctx, `SELECT
			has_table_privilege($1, 'public.inquiries', 'UPDATE'),
			has_column_privilege($1, 'public.inquiries', 'admin_seen_at', 'UPDATE'),
			has_column_privilege($1, 'public.inquiries', 'responded_at', 'UPDATE')`, role).Scan(&table, &seen, &responded)
		if err != nil {
			t.Fatal(err)
		}
		return table, seen, responded
	}

	// 再現：版322では UPDATE できない（本番実測と同じ）。
	if table, seen, responded := canUpdate(); table || seen || responded {
		t.Fatalf("322: UPDATE already granted table=%t admin_seen_at=%t responded_at=%t", table, seen, responded)
	}
	// 解消：版323で表・両列とも UPDATE できる。
	migrateTo(323)
	if table, seen, responded := canUpdate(); !table || !seen || !responded {
		t.Fatalf("323: UPDATE missing table=%t admin_seen_at=%t responded_at=%t", table, seen, responded)
	}
	// 実行ロールとして既読化と応答記録の UPDATE が実際に通る（行は戻す）。
	id, user := uuid.New(), uuid.New()
	if _, err := c.Exec(ctx, `INSERT INTO profiles (id) VALUES ($1)`, user); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Exec(ctx, `INSERT INTO inquiries (id, user_id, category, subject, body, source)
		VALUES ($1, $2, 'other', '件名', '本文', 'feedback')`, id, user); err != nil {
		t.Fatal(err)
	}
	tx, err := c.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "SET LOCAL ROLE "+role); err != nil {
		t.Fatal(err)
	}
	tag, err := tx.Exec(ctx, `UPDATE inquiries SET admin_seen_at = now()
		WHERE source = 'feedback' AND admin_seen_at IS NULL AND responded_at IS NULL`)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("323: mark seen as %s: %v rows=%d", role, err, tag.RowsAffected())
	}
	tag, err = tx.Exec(ctx, `UPDATE inquiries SET responded_at = now(), response_body = '返信', responder_id = NULL
		WHERE id = $1`, id)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("323: record response as %s: %v rows=%d", role, err, tag.RowsAffected())
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	// down で外れ、up で戻る。
	migrateTo(322)
	if table, seen, responded := canUpdate(); table || seen || responded {
		t.Fatalf("down: UPDATE still granted table=%t admin_seen_at=%t responded_at=%t", table, seen, responded)
	}
	migrateTo(323)
	if table, seen, responded := canUpdate(); !table || !seen || !responded {
		t.Fatalf("up again: UPDATE missing table=%t admin_seen_at=%t responded_at=%t", table, seen, responded)
	}

	// 同じ実行ロールで既定の権限に頼らず請求を処理できること。
	migrateTo(333)
	if _, err := c.Exec(ctx, `BEGIN;
SET LOCAL ROLE track_talk_api;
INSERT INTO privacy_rights_requests(id,user_id,kind) VALUES(gen_random_uuid(),gen_random_uuid(),'access'),(gen_random_uuid(),gen_random_uuid(),'deletion');
UPDATE privacy_rights_requests SET reminded_deadline=now(), overdue_notified_deadline=now();
UPDATE privacy_rights_requests SET status='denied',denied_at=now() WHERE kind='access';
INSERT INTO privacy_propagation_records(request_id,target,executor,method,completed_at)
SELECT id,'backup','fixture','fixture',now() FROM privacy_rights_requests WHERE kind='deletion';
UPDATE privacy_rights_requests SET status='completed',completed_at=now() WHERE kind='deletion';
SELECT anonymize_privacy_requests(now()+interval '5 years');
ROLLBACK;`); err != nil {
		t.Fatal(err)
	}
}
