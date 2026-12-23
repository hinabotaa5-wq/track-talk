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

// 実行プロンプト E：版312で、日次の storage cleanup の実行ロール（track_talk_api）が
// coach_email_login_codes と video_scan_states の行を DELETE できること（RLS のポリシー込み）。
// 版312は行を消さないこと、up・down・up が往復できること。
func TestResidualDataCleanupGrantsMigration(t *testing.T) {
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
	name := "residual_cleanup_" + uuid.New().String()[:8]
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
	can := func(table string) bool {
		t.Helper()
		var ok bool
		if err := conn.QueryRow(ctx, `SELECT has_table_privilege($1, $2, 'DELETE')`, role, table).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		return ok
	}
	policy := func() bool {
		t.Helper()
		var ok bool
		if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_policies WHERE tablename = 'coach_email_login_codes'
			AND policyname = 'coach_email_login_codes_api_delete' AND cmd = 'DELETE')`).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		return ok
	}
	count := func(table string) int {
		t.Helper()
		var n int
		if err := conn.QueryRow(ctx, `SELECT count(*) FROM `+table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	migrateTo(310)
	codeID, user := uuid.New(), uuid.New()
	exec(`INSERT INTO coach_email_login_codes (id, user_id, session_id, code_digest, expires_at)
		VALUES ($1, $2, 's', decode(repeat('ab', 32), 'hex'), now() - interval '30 days')`, codeID, user)
	exec(`INSERT INTO video_scan_states (public_id, owner_id, status) VALUES ('track-talk-coaching/x', $1, 'clean')`, user)
	if can("coach_email_login_codes") || policy() {
		t.Fatal("310: DELETE already granted on coach_email_login_codes")
	}

	migrateTo(312)
	if !can("coach_email_login_codes") || !can("video_scan_states") || !policy() {
		t.Fatalf("312: DELETE codes=%t scans=%t policy=%t", can("coach_email_login_codes"), can("video_scan_states"), policy())
	}
	// migration 自体は行を消さない。
	if count("coach_email_login_codes") != 1 || count("video_scan_states") != 1 {
		t.Fatal("312: migration removed rows")
	}
	// 実行ロールとして RLS 越しに消せる。
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "SET LOCAL ROLE "+role); err != nil {
		t.Fatal(err)
	}
	tag, err := tx.Exec(ctx, `DELETE FROM coach_email_login_codes WHERE id = $1`, codeID)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("312: delete as %s: %v rows=%d", role, err, tag.RowsAffected())
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}

	// down（ここでは版310まで戻す）はポリシーだけを外す（権限は 000310 と同じく外さない）。行は変わらない。
	migrateTo(310)
	if policy() || count("coach_email_login_codes") != 1 || count("video_scan_states") != 1 {
		t.Fatal("310 (down): unexpected state")
	}
	migrateTo(312)
	if !policy() || !can("coach_email_login_codes") || !can("video_scan_states") {
		t.Fatal("312 (re-up): grants missing")
	}
}
