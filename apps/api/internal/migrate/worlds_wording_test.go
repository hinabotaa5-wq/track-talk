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

// 「世界選手権」「世界陸上選手権」を「世界陸上」に揃える migration（000215、本体 #1388）のテスト。
// T1：対象の行だけが置き換わり、対象外の表記・使用済みの招待コード・updated_at は変わらない。
// T2：up → down → up がエラーなく通る（down は戻さない no-op）。
func TestWorldsWordingMigration(t *testing.T) {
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

	name := "worlds_wording_" + uuid.New().String()[:8]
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
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	text := func(sql string, args ...any) string {
		t.Helper()
		var s string
		if err := conn.QueryRow(ctx, sql, args...).Scan(&s); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return s
	}

	src, err := iofs.New(migrations.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	prevVersion, err := src.Prev(215)
	if err != nil {
		t.Fatal(err)
	}
	migrateTo(prevVersion)
	if v, dirty := version(); v != int64(prevVersion) || dirty {
		t.Fatalf("baseline version %d dirty=%v", v, dirty)
	}

	// 置き換える行と、置き換えない行を用意する。
	type coachRow struct {
		id                                 uuid.UUID
		achievements, bestRecord, hitokoto string
		wantAch, wantBest, wantHit         string
	}
	coaches := []coachRow{
		{uuid.New(), "2019年世界選手権 400mR 出場", "100m 10.10（世界陸上選手権 予選）", "世界選手権を目指す人へ",
			"2019年世界陸上 400mR 出場", "100m 10.10（世界陸上 予選）", "世界陸上を目指す人へ"},
		{uuid.New(), "日本選手権 優勝、世界リレー 出場", "NCAA全米大学選手権 2位", "世界陸上（東京）に出場",
			"日本選手権 優勝、世界リレー 出場", "NCAA全米大学選手権 2位", "世界陸上（東京）に出場"},
	}
	for i, c := range coaches {
		exec(`INSERT INTO profiles(id,nickname) VALUES($1,$2)`, c.id, "コーチ"+string(rune('A'+i)))
		exec(`INSERT INTO coach_profiles(profile_id,tier,events,best_record,achievements,years,hitokoto,status,updated_at)
			VALUES($1,'coach',ARRAY['100m'],$2,$3,5,$4,'pending','2026-01-02T03:04:05Z')`, c.id, c.bestRecord, c.achievements, c.hitokoto)
	}
	usedBy := coaches[0].id
	exec(`INSERT INTO coach_invite_codes(code,name,events,best_record,achievements,hitokoto,photo_public_id)
		VALUES('UNUSED01','未使用',ARRAY['100m'],'世界陸上選手権 決勝','世界選手権 代表','世界選手権へ','track-talk/a')`)
	exec(`INSERT INTO coach_invite_codes(code,name,events,best_record,achievements,hitokoto,photo_public_id)
		VALUES('UNUSED02','対象外',ARRAY['100m'],'日本選手権 3位','Pac-12選手権 優勝','世界リレー','track-talk/b')`)
	exec(`INSERT INTO coach_invite_codes(code,name,events,best_record,achievements,hitokoto,photo_public_id,used_by,used_at)
		VALUES('USEDCODE','使用済み',ARRAY['100m'],'世界陸上選手権 決勝','世界選手権 代表','世界選手権へ','track-talk/c',$1,now())`, usedBy)
	// competitions は対象外（description 列は無い）。name に置換元を含む行も変わらない。
	exec(`INSERT INTO competitions(id,name,starts_on,location,prefecture,season_year,organizer_url,source_url)
		VALUES(gen_random_uuid(),'世界選手権テスト大会','2026-08-01','東京','00',2026,'https://example.com','https://example.com')`)
	compBefore := text(`SELECT coalesce(string_agg(name, '|' ORDER BY id), '') FROM competitions`)

	for round := 1; round <= 2; round++ {
		migrateTo(215)
		if v, dirty := version(); v != 215 || dirty {
			t.Fatalf("round %d: up version %d dirty=%v", round, v, dirty)
		}
		for _, c := range coaches {
			var ach, best, hit, updated string
			if err := conn.QueryRow(ctx, `SELECT achievements, best_record, hitokoto, to_char(updated_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS') FROM coach_profiles WHERE profile_id=$1`, c.id).Scan(&ach, &best, &hit, &updated); err != nil {
				t.Fatal(err)
			}
			if ach != c.wantAch || best != c.wantBest || hit != c.wantHit {
				t.Fatalf("round %d coach %s: %q / %q / %q", round, c.id, ach, best, hit)
			}
			if updated != "2026-01-02T03:04:05" {
				t.Fatalf("round %d: updated_at changed to %s", round, updated)
			}
		}
		for code, want := range map[string]string{
			"UNUSED01": "世界陸上 決勝|世界陸上 代表|世界陸上へ",
			"UNUSED02": "日本選手権 3位|Pac-12選手権 優勝|世界リレー",
			"USEDCODE": "世界陸上選手権 決勝|世界選手権 代表|世界選手権へ",
		} {
			if got := text(`SELECT best_record||'|'||achievements||'|'||hitokoto FROM coach_invite_codes WHERE code=$1`, code); got != want {
				t.Fatalf("round %d invite %s: %q want %q", round, code, got, want)
			}
		}
		if got := text(`SELECT coalesce(string_agg(name, '|' ORDER BY id), '') FROM competitions`); got != compBefore {
			t.Fatalf("round %d: competitions changed", round)
		}
		// down は戻さない（no-op）。エラーなく前の版に戻れる。
		migrateTo(prevVersion)
		if v, dirty := version(); v != int64(prevVersion) || dirty {
			t.Fatalf("round %d: down version %d dirty=%v", round, v, dirty)
		}
		if got := text(`SELECT achievements FROM coach_profiles WHERE profile_id=$1`, coaches[0].id); got != coaches[0].wantAch {
			t.Fatalf("round %d: down changed data %q", round, got)
		}
	}
	_ = count
}
