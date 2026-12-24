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

// #2406：000321 は退会済みの報酬・送金がある DB に適用でき、既存行の金額・status・payout_id を変えず、
// 帰属キーは NULL（帰属未特定）のまま残す。down で列とトリガーだけが外れ、行は残る。
func TestWithdrawnCoachPayoutAttributionMigration(t *testing.T) {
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
	name := "withdrawn_attribution_" + uuid.New().String()[:8]
	ident := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+ident); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE IF EXISTS "+ident+" WITH (FORCE)"); err != nil {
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
	hasColumn := func(table string) bool {
		t.Helper()
		var ok bool
		if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_attribute WHERE attrelid=$1::regclass AND attname='former_coach_id' AND NOT attisdropped)`, table).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		return ok
	}
	type snapshot struct {
		earnings, payouts string
	}
	rows := func() snapshot {
		t.Helper()
		var s snapshot
		if err := conn.QueryRow(ctx, `SELECT
			(SELECT string_agg(id::text || ':' || amount_yen || ':' || COALESCE(payout_id::text, '-'), ',' ORDER BY id) FROM coach_earnings),
			(SELECT string_agg(id::text || ':' || amount_yen || ':' || status || ':' || method, ',' ORDER BY id) FROM coach_payouts)`).Scan(&s.earnings, &s.payouts); err != nil {
			t.Fatal(err)
		}
		return s
	}

	// 退会の手順は公開 API の実行ロールで帰属列を書くので、版321で UPDATE 権限が保証されること。
	const role = "track_talk_api"
	var roleExisted bool
	if err := admin.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname=$1)`, role).Scan(&roleExisted); err != nil {
		t.Fatal(err)
	}
	if !roleExisted {
		if _, err := admin.Exec(ctx, "CREATE ROLE "+role+" BYPASSRLS"); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if _, err := admin.Exec(ctx, "DROP DATABASE IF EXISTS "+ident+" WITH (FORCE)"); err != nil {
				t.Error(err)
			}
			if _, err := admin.Exec(ctx, "DROP ROLE "+role); err != nil {
				t.Error(err)
			}
		}()
	}

	migrateTo(320)
	payout := uuid.New()
	if _, err := conn.Exec(ctx, `INSERT INTO coach_payouts (id,coach_id,month,amount_yen,status,failure) VALUES ($1,NULL,'2026-12-01',500,'failed','gone')`, payout); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO coach_earnings (id,coach_id,source,gross_yen,share_percent,amount_yen,confirmed_at,payout_id) VALUES
		(gen_random_uuid(),NULL,'refund_compensation',2000,100,2000,now(),NULL),
		(gen_random_uuid(),NULL,'refund_compensation',500,100,500,now(),$1)`, payout); err != nil {
		t.Fatal(err)
	}
	before := rows()

	migrateTo(321)
	if !hasColumn("coach_earnings") || !hasColumn("coach_payouts") {
		t.Fatal("former_coach_id missing after up")
	}
	if got := rows(); got != before {
		t.Fatalf("up changed rows:\nbefore=%+v\nafter=%+v", before, got)
	}
	for _, table := range []string{"coach_earnings", "coach_payouts"} {
		var can bool
		if err := conn.QueryRow(ctx, `SELECT has_table_privilege($1, $2, 'UPDATE')`, role, table).Scan(&can); err != nil {
			t.Fatal(err)
		}
		if !can {
			t.Fatalf("%s cannot UPDATE %s after 321", role, table)
		}
	}
	var attributed int
	if err := conn.QueryRow(ctx, `SELECT (SELECT count(*) FROM coach_earnings WHERE former_coach_id IS NOT NULL) + (SELECT count(*) FROM coach_payouts WHERE former_coach_id IS NOT NULL)`).Scan(&attributed); err != nil {
		t.Fatal(err)
	}
	if attributed != 0 {
		t.Fatalf("existing rows were attributed automatically: %d", attributed)
	}
	// 帰属キーは後から埋められる（将来の割り当て操作のため）。
	if _, err := conn.Exec(ctx, `UPDATE coach_payouts SET former_coach_id=gen_random_uuid(), former_coach_name='名前', former_coach_country='JP' WHERE id=$1`, payout); err != nil {
		t.Fatal(err)
	}

	migrateTo(320)
	if hasColumn("coach_earnings") || hasColumn("coach_payouts") {
		t.Fatal("former_coach_id remains after down")
	}
	var triggers int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM pg_trigger WHERE tgname LIKE '%remember_former_coach'`).Scan(&triggers); err != nil {
		t.Fatal(err)
	}
	if triggers != 0 {
		t.Fatalf("triggers remain after down: %d", triggers)
	}
	if got := rows(); got != before {
		t.Fatalf("down changed rows:\nbefore=%+v\nafter=%+v", before, got)
	}
	migrateTo(321)
}
