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

// supabasePublicRoles は、ブラウザに配る公開用キー（anon）と、ログイン済みの利用者のトークン
// （authenticated）が、Supabase の Data API（PostgREST・GraphQL）で DB に入るときのロール。
// API はこれらのロールを使わず、専用のロールで接続する。
var supabasePublicRoles = []string{"anon", "authenticated"}

// TestSupabasePublicRolesHaveNoDirectAccess は、公開用キーやログイン済みのトークンで
// Data API から表・ビュー・関数に直接届かないことを、全 migration を当てた DB で機械的に確かめる。
//
// Supabase は public スキーマに作られたものへ、作成したロールの既定の権限として anon・authenticated に
// 全権限を付ける。テストでもその既定の権限を先に入れてから全 migration を当て、そのうえで次を照会する。
// 表やビューが増えても照会が自動で対象にするので、表ごとの一覧を手で直す必要はない。
//
//   - public の表（パーティション表を含む）はすべて RLS が有効
//   - 公開ロールが権限（列単位を含む）を持つ表・ビュー・シーケンスが無い
//   - 公開ロールが実行できる SECURITY DEFINER の関数が無い
//   - 関数に公開ロール宛ての明示の付与が残っていない
//   - 公開ロール（または全員）に向けた RLS の方針（policy）が無い
//   - これから作るものに公開ロールへ権限を付ける既定の権限が残っていない
//
// 本番で migration を流すロールが既定の権限の持ち主であることは、このテストでは確かめられない（本番の設定は見ない）。
func TestSupabasePublicRolesHaveNoDirectAccess(t *testing.T) {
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

	// ロールはクラスタ全体のものなので、無ければ作り、消さない。ほかのパッケージのテストが
	// 同じクラスタで並行して migration を当てている間に消すと、その REVOKE が失敗するため。
	// ログインできないロールで、このテストの DB の外には権限を持たない。
	for _, role := range supabasePublicRoles {
		var exists bool
		if err := admin.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname=$1)`, role).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if !exists {
			if _, err := admin.Exec(ctx, "CREATE ROLE "+pgx.Identifier{role}.Sanitize()+" NOLOGIN NOINHERIT"); err != nil {
				// 並行して作られた場合は、作れなくても存在していればよい。
				if err2 := admin.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname=$1)`, role).Scan(&exists); err2 != nil || !exists {
					t.Fatalf("create role %s: %v", role, err)
				}
			}
		}
	}

	name := "supabase_roles_" + uuid.New().String()[:8]
	ident := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+ident); err != nil {
		t.Fatalf("create isolated test database: %v", err)
	}
	t.Cleanup(func() {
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
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Database = name
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)

	// Supabase の既定（public スキーマの USAGE と、作成したロールの既定の権限）を migration より先に入れる。
	for _, sql := range []string{
		`GRANT USAGE ON SCHEMA public TO anon, authenticated`,
		`ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON TABLES TO anon, authenticated`,
		`ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON SEQUENCES TO anon, authenticated`,
		`ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON FUNCTIONS TO anon, authenticated`,
	} {
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatalf("%v\n%s", err, sql)
		}
	}

	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	src, err := iofs.New(migrations.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	m, err := gomigrate.NewWithSourceInstance("iofs", src, u.String())
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Up(); err != nil && !errors.Is(err, gomigrate.ErrNoChange) {
		m.Close()
		t.Fatalf("migrate up: %v", err)
	}
	m.Close()

	// 照会はどれも「問題のある名前」を返す。空なら合格。
	const userSchemas = `n.nspname NOT IN ('pg_catalog','information_schema') AND n.nspname NOT LIKE 'pg_toast%' AND n.nspname NOT LIKE 'pg_temp%'`
	checks := []struct {
		what string
		sql  string
	}{
		{
			"RLS が無効な public の表",
			`SELECT c.relname FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
			  WHERE n.nspname='public' AND c.relkind IN ('r','p') AND NOT c.relrowsecurity ORDER BY 1`,
		},
		{
			"公開ロールが権限を持つ表・ビュー",
			`SELECT n.nspname||'.'||c.relname||' ('||r.rolname||')' FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
			  CROSS JOIN pg_roles r
			  WHERE r.rolname = ANY($1) AND c.relkind IN ('r','p','v','m','f') AND ` + userSchemas + `
			    AND (has_table_privilege(r.oid, c.oid, 'SELECT,INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER')
			         OR has_any_column_privilege(r.oid, c.oid, 'SELECT,INSERT,UPDATE,REFERENCES'))
			  ORDER BY 1`,
		},
		{
			"公開ロールが権限を持つシーケンス",
			`SELECT n.nspname||'.'||c.relname||' ('||r.rolname||')' FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
			  CROSS JOIN pg_roles r
			  WHERE r.rolname = ANY($1) AND c.relkind='S' AND ` + userSchemas + `
			    AND has_sequence_privilege(r.oid, c.oid, 'USAGE,SELECT,UPDATE')
			  ORDER BY 1`,
		},
		{
			"公開ロールが実行できる SECURITY DEFINER の関数",
			`SELECT n.nspname||'.'||p.proname||'('||pg_get_function_identity_arguments(p.oid)||') ('||r.rolname||')'
			   FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace CROSS JOIN pg_roles r
			  WHERE r.rolname = ANY($1) AND p.prosecdef AND ` + userSchemas + `
			    AND has_function_privilege(r.oid, p.oid, 'EXECUTE')
			  ORDER BY 1`,
		},
		{
			"公開ロール宛ての明示の付与が残る関数",
			`SELECT DISTINCT n.nspname||'.'||p.proname||'('||pg_get_function_identity_arguments(p.oid)||') ('||r.rolname||')'
			   FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace
			   CROSS JOIN LATERAL aclexplode(p.proacl) a JOIN pg_roles r ON r.oid=a.grantee
			  WHERE r.rolname = ANY($1) AND ` + userSchemas + `
			  ORDER BY 1`,
		},
		{
			"公開ロール（または全員）に向けた RLS の方針",
			`SELECT schemaname||'.'||tablename||' '||policyname FROM pg_policies
			  WHERE roles && ($1::name[] || ARRAY['public']::name[]) ORDER BY 1`,
		},
		{
			"公開ロールへ権限を付ける既定の権限",
			`SELECT DISTINCT pg_get_userbyid(d.defaclrole)||' '||d.defaclobjtype::text||' ('||r.rolname||')'
			   FROM pg_default_acl d CROSS JOIN LATERAL aclexplode(d.defaclacl) a JOIN pg_roles r ON r.oid=a.grantee
			  WHERE r.rolname = ANY($1) ORDER BY 1`,
		},
	}
	for _, c := range checks {
		args := []any{}
		if strings.Contains(c.sql, "$1") {
			args = append(args, supabasePublicRoles)
		}
		rows, err := conn.Query(ctx, c.sql, args...)
		if err != nil {
			t.Fatalf("%s: %v", c.what, err)
		}
		bad, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatalf("%s: %v", c.what, err)
		}
		if len(bad) > 0 {
			t.Errorf("%s が %d 件あります（公開用キーやログイン済みのトークンで Data API から直接届きます）。新しい migration で権限を外すか RLS を有効にしてください:\n  %s",
				c.what, len(bad), strings.Join(bad, "\n  "))
		}
	}
}
