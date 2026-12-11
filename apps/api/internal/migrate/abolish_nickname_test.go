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

// 選手ニックネーム廃止（migration 000233、本体 #1577）の往復テスト（T10）。
// 000233 の直前（000231、並行 #1576 の 000232 が入った後はその適用後）の状態で値を持つ行を作り、up で profiles.nickname / nickname_public 列と
// T3 トリガー・関数が消え、coach_profile_translations.name_en に既存の訳が保持されること、
// T1・T2 のトリガー（expire_wise_identity）は残ることを確かめる。
// down では列とトリガー・関数が戻るが、削除された値は戻らない。
func TestAbolishNicknameMigration(t *testing.T) {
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

	name := "abolish_nickname_" + uuid.New().String()[:8]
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
	const profileColumns = `SELECT count(*)::int FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'profiles'
		  AND column_name IN ('nickname', 'nickname_public')`
	const nameEnColumn = `SELECT count(*)::int FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'coach_profile_translations'
		  AND column_name = 'name_en'`
	const nicknameEnColumn = `SELECT count(*)::int FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'coach_profile_translations'
		  AND column_name = 'nickname_en'`
	const t3Trigger = `SELECT count(*)::int FROM pg_trigger
		WHERE NOT tgisinternal AND tgrelid = 'public.profiles'::regclass
		  AND tgname = 'expire_coach_wise_identity'`
	const t3Function = `SELECT count(*)::int FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
		WHERE n.nspname = 'public' AND p.proname = 'expire_coach_wise_identity_on_nickname'`
	const t12Trigger = `SELECT count(*)::int FROM pg_trigger
		WHERE NOT tgisinternal AND tgrelid = 'public.coach_profiles'::regclass
		  AND tgname = 'expire_wise_identity'`

	migrateTo(231)
	if v, dirty := version(); v != 231 || dirty {
		t.Fatalf("baseline version %d dirty=%v", v, dirty)
	}
	coach := uuid.New()
	for _, seed := range []string{
		`INSERT INTO profiles (id, nickname, nickname_public) VALUES ($1, 'そら', true)`,
		`INSERT INTO coach_profiles (profile_id, tier, events, best_record, achievements, years, pledged_at, pledge_version, name)
		 VALUES ($1, 'coach', ARRAY['100m'], '10.00', '実績', 5, now(), 1, '山田太郎')`,
		`INSERT INTO coach_profile_translations (coach_id, source_hash, nickname_en)
		 VALUES ($1, 'hash', 'Taro Yamada')`,
	} {
		if _, err := conn.Exec(ctx, seed, coach); err != nil {
			t.Fatalf("seed before 233: %v", err)
		}
	}
	if count(profileColumns) != 2 || count(nicknameEnColumn) != 1 || count(t3Trigger) != 1 || count(t3Function) != 1 {
		t.Fatal("precondition objects missing before 233")
	}

	migrateTo(233)
	if v, dirty := version(); v != 233 || dirty {
		t.Fatalf("up version %d dirty=%v", v, dirty)
	}
	if count(profileColumns) != 0 || count(nicknameEnColumn) != 0 || count(nameEnColumn) != 1 {
		t.Fatal("columns not abolished/renamed at 233")
	}
	if count(t3Trigger) != 0 || count(t3Function) != 0 {
		t.Fatal("T3 trigger/function remain at 233")
	}
	if count(t12Trigger) != 1 {
		t.Fatal("T1/T2 trigger lost at 233")
	}
	// 既存の訳はリネームで保持される（T7）。
	var nameEn string
	if err := conn.QueryRow(ctx, `SELECT name_en FROM coach_profile_translations WHERE coach_id = $1`, coach).Scan(&nameEn); err != nil || nameEn != "Taro Yamada" {
		t.Fatalf("name_en after up = %q, %v", nameEn, err)
	}
	// プロフィール行自体は残る。
	if count(`SELECT count(*)::int FROM profiles WHERE id = '`+coach.String()+`'`) != 1 {
		t.Fatal("profile row lost at 233")
	}

	migrateTo(231)
	if v, dirty := version(); v != 231 || dirty {
		t.Fatalf("down version %d dirty=%v", v, dirty)
	}
	if count(profileColumns) != 2 || count(nicknameEnColumn) != 1 || count(nameEnColumn) != 0 {
		t.Fatal("columns not restored on down")
	}
	if count(t3Trigger) != 1 || count(t3Function) != 1 {
		t.Fatal("T3 trigger/function not restored on down")
	}
	if n := count(`SELECT count(*)::int FROM pg_proc WHERE proname = 'expire_coach_wise_identity_on_nickname'
		AND has_function_privilege('public', oid, 'EXECUTE')`); n != 0 {
		t.Fatalf("PUBLIC can execute restored function: %d", n)
	}
	// 削除された値は戻らない。
	var nickname *string
	var nicknamePublic bool
	if err := conn.QueryRow(ctx, `SELECT nickname, nickname_public FROM profiles WHERE id = $1`, coach).Scan(&nickname, &nicknamePublic); err != nil {
		t.Fatal(err)
	}
	if nickname != nil || nicknamePublic {
		t.Fatalf("down restored values: nickname=%v public=%v", nickname, nicknamePublic)
	}
	var nicknameEn string
	if err := conn.QueryRow(ctx, `SELECT nickname_en FROM coach_profile_translations WHERE coach_id = $1`, coach).Scan(&nicknameEn); err != nil || nicknameEn != "Taro Yamada" {
		t.Fatalf("nickname_en after down = %q, %v", nicknameEn, err)
	}

	migrateTo(233)
	if v, dirty := version(); v != 233 || dirty {
		t.Fatalf("re-up version %d dirty=%v", v, dirty)
	}
}
