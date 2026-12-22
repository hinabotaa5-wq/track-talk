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

func TestIndependentCountryImports(t *testing.T) {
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
 CREATE TEMP TABLE domestic_majors(country text,slug text,year int,name text,category text,venue text,starts_on date,ends_on date,schedule_label text,site_url text,updated_at timestamptz,PRIMARY KEY(country,slug,year));
 INSERT INTO domestic_majors(country,slug,year) VALUES('us','us-old',2027)`)
		return err
	}
	ctx := t.Context()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	now := time.Now()
	source := func(slug string, fail bool) fetchMajors {
		return func(context.Context, time.Time) ([]competitions.DomesticMajor, error) {
			var rows []competitions.DomesticMajor
			if slug != "" {
				rows = append(rows, competitions.DomesticMajor{Slug: slug, Year: 2027, StartsOn: now, EndsOn: now})
			}
			if fail {
				return rows, errors.New("source unavailable")
			}
			return rows, nil
		}
	}
	for _, tc := range []struct {
		jp, us fetchMajors
		fail   bool
		want   string
	}{
		{source("", true), source("us-new", false), true, "us-new,us-old"},
		{source("jp-new", false), source("us-static", true), true, "jp-new,us-new,us-old,us-static"},
		{source("", false), source("us-static", false), true, "jp-new,us-new,us-old,us-static"},
	} {
		if err := run(ctx, pool, now, tc.jp, tc.us, false); (err != nil) != tc.fail {
			t.Fatalf("failure=%t err=%v", tc.fail, err)
		}
		var names string
		if err := pool.QueryRow(ctx, `SELECT string_agg(slug,',' ORDER BY slug) FROM domestic_majors WHERE country=left(slug,2)`).Scan(&names); err != nil || names != tc.want {
			t.Fatal(names, err)
		}
	}
}

func TestDomesticCoverage(t *testing.T) {
	var rows []competitions.DomesticMajor
	for i, m := range competitions.DomesticMeets {
		row := competitions.DomesticMajor{Slug: m.Slug}
		rows = append(rows, row, row)
		n, missing := domesticCoverage(rows)
		if n != i+1 || n+len(missing) != len(competitions.DomesticMeets) {
			t.Fatalf("index %d count %d missing %v", i, n, missing)
		}
	}
}

// #2195：取得件数が前回から大きく外れた国は保存の前に止め、前回の行を書き換えない。ほかの国は通常どおり保存する。
func TestDomesticImportStopsOnCountAnomaly(t *testing.T) {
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
 CREATE TEMP TABLE domestic_majors(country text,slug text,year int,name text,category text,venue text,starts_on date,ends_on date,schedule_label text,site_url text,updated_at timestamptz,PRIMARY KEY(country,slug,year));
 INSERT INTO domestic_majors(country,slug,year,name) SELECT 'us','us-'||g,2027,'old' FROM generate_series(1,12) g;
 INSERT INTO domestic_majors(country,slug,year,name) SELECT 'us','us-'||g,2020,'old' FROM generate_series(1,40) g`)
		return err
	}
	ctx := t.Context()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	now := time.Now()
	us := func(n int) fetchMajors {
		return func(context.Context, time.Time) ([]competitions.DomesticMajor, error) {
			rows := make([]competitions.DomesticMajor, n)
			for i := range rows {
				rows[i] = competitions.DomesticMajor{Slug: fmt.Sprintf("us-%d", i+1), Name: "new", Year: 2027, StartsOn: now, EndsOn: now}
			}
			return rows, nil
		}
	}
	var jp []competitions.DomesticMajor
	for _, m := range competitions.DomesticMeets {
		jp = append(jp, competitions.DomesticMajor{Slug: m.Slug, Name: "new", Year: 2027, StartsOn: now, EndsOn: now})
	}
	japan := func(context.Context, time.Time) ([]competitions.DomesticMajor, error) { return jp, nil }
	newRows := func(country string) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM domestic_majors WHERE country=$1 AND name='new'`, country).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	// 前回（2027年）は12件。37件は3倍超、501件は上限超え。別の年（2020年）の行は前回件数に数えない。
	for _, n := range []int{37, 501} {
		err := run(ctx, pool, now, japan, us(n), false)
		if err == nil || !strings.Contains(err.Error(), "us: ") || !strings.Contains(err.Error(), "取り込みを止めました") {
			t.Fatalf("fetched=%d err=%v", n, err)
		}
		if got := newRows("us"); got != 0 {
			t.Fatalf("fetched=%d: us rows overwritten = %d", n, got)
		}
		if got := newRows("jp"); got != len(jp) {
			t.Fatalf("jp rows = %d, want %d", got, len(jp))
		}
	}
	// 通常の件数は従来どおり保存する。
	if err := run(ctx, pool, now, japan, us(30), false); err != nil {
		t.Fatal(err)
	}
	if got := newRows("us"); got != 30 {
		t.Fatalf("us rows = %d, want 30", got)
	}
}
