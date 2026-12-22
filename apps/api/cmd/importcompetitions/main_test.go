package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/competitions"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestImportPreservesExistingRowsOnFailure(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("local PostgreSQL required")
	}
	t.Setenv("ALLOW_REMOTE_DB", "0")
	if err := config.RequireLocalDatabase(dsn); err != nil {
		t.Fatal(err)
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	// 他パッケージのmigrationや既存テーブルに依存しない。
	cfg.MaxConns = 1
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, `SET search_path=pg_temp;
 CREATE TEMP TABLE competitions (
 id uuid PRIMARY KEY,name text, starts_on date, ends_on date, location text,
 prefecture text, season_year int, organizer_url text, source_url text, link_label text,
 name_en text DEFAULT '',location_en text DEFAULT '',updated_at timestamptz DEFAULT now(),
 UNIQUE(prefecture,season_year,name,starts_on))`)
		return err
	}
	ctx := t.Context()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	now := time.Now()
	year := competitions.SeasonYear(now)
	_, err = pool.Exec(ctx, `INSERT INTO competitions(id,name,prefecture,season_year)
 VALUES(gen_random_uuid(),'old','00',$1),(gen_random_uuid(),'past','00',$2),(gen_random_uuid(),'local','13',$1)`, year, year-1)
	if err != nil {
		t.Fatal(err)
	}
	check := func(want string) {
		t.Helper()
		var names string
		if err := pool.QueryRow(ctx, "SELECT string_agg(name,',' ORDER BY name) FROM competitions").Scan(&names); err != nil || names != want {
			t.Fatalf("rows=%q err=%v", names, err)
		}
	}
	m := competitions.Meet{Name: "new", NameEn: "Race", StartsOn: now, Prefecture: "00", SeasonYear: year}
	for _, f := range []fetchFunc{
		func(context.Context, time.Time) ([]competitions.Meet, error) {
			return nil, errors.New("page unavailable")
		},
		func(context.Context, time.Time) ([]competitions.Meet, error) { return nil, nil },
		func(context.Context, time.Time) ([]competitions.Meet, error) { return []competitions.Meet{m}, nil }, // 開催地が空。削除もロールバック。
	} {
		if runImport(ctx, pool, now, f, false) == nil {
			t.Fatal("expected failure")
		}
		check("local,old,past")
	}
	m.LocationEn = "Rome"
	if err := runImport(ctx, pool, now, func(context.Context, time.Time) ([]competitions.Meet, error) { return []competitions.Meet{m}, nil }, false); err != nil {
		t.Fatal(err)
	}
	check("local,new")
	if err := runImport(ctx, pool, now, func(context.Context, time.Time) ([]competitions.Meet, error) {
		t.Fatal("weekly refresh not due")
		return nil, nil
	}, false); err != nil {
		t.Fatal(err)
	}
}

// #2195：取得件数が前回から大きく外れた取り込みは、削除・置換の前に止めて前回の行を残す。
func TestImportStopsOnCountAnomaly(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("local PostgreSQL required")
	}
	t.Setenv("ALLOW_REMOTE_DB", "0")
	if err := config.RequireLocalDatabase(dsn); err != nil {
		t.Fatal(err)
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 1
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, `SET search_path=pg_temp;
 CREATE TEMP TABLE competitions (
 id uuid PRIMARY KEY,name text, starts_on date, ends_on date, location text,
 prefecture text, season_year int, organizer_url text, source_url text, link_label text,
 name_en text DEFAULT '',location_en text DEFAULT '',updated_at timestamptz DEFAULT now(),
 UNIQUE(prefecture,season_year,name,starts_on))`)
		return err
	}
	ctx := t.Context()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	now := time.Now()
	year := competitions.SeasonYear(now)
	// 前回は20件。週次更新の期限は過ぎている。
	if _, err := pool.Exec(ctx, `INSERT INTO competitions(id,name,prefecture,season_year,name_en,location_en,updated_at)
 SELECT gen_random_uuid(),'old'||g,'00',$1,'Old','Rome',now()-interval '30 days' FROM generate_series(1,20) g`, year); err != nil {
		t.Fatal(err)
	}
	count := func() int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM competitions WHERE name LIKE 'old%'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	meets := func(n int) fetchFunc {
		return func(context.Context, time.Time) ([]competitions.Meet, error) {
			out := make([]competitions.Meet, n)
			for i := range out {
				out[i] = competitions.Meet{Name: fmt.Sprintf("new%d", i), NameEn: "Race", LocationEn: "Paris", StartsOn: now, Prefecture: "00", SeasonYear: year}
			}
			return out, nil
		}
	}
	for _, n := range []int{9, 61, internationalCountRule.Max + 1} {
		err := runImport(ctx, pool, now, meets(n), false)
		if err == nil || !strings.Contains(err.Error(), "取り込みを止めました") {
			t.Fatalf("fetched=%d err=%v", n, err)
		}
		if got := count(); got != 20 {
			t.Fatalf("fetched=%d: previous rows = %d, want 20", n, got)
		}
	}
	// 運営者が確認して件数変化を許可したときは通る。
	if err := runImport(ctx, pool, now, meets(9), true); err != nil {
		t.Fatal(err)
	}
	if got := count(); got != 0 {
		t.Fatalf("old rows after allowed import = %d", got)
	}
}
