package main

import (
	"context"
	"errors"
	"os"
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
		if err := run(ctx, pool, now, tc.jp, tc.us); (err != nil) != tc.fail {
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
