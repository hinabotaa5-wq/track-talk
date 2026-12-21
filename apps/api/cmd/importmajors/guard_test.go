package main

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/hinata/track-talk/apps/api/internal/competitions"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// #2195：開催地の件数が前回から大きく外れたら、外れた年の削除・置換の前に止める。
func TestGuardMajorHostsCount(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is not set")
	}
	t.Setenv("ALLOW_REMOTE_DB", "0")
	if err := config.RequireLocalDatabase(dsn); err != nil {
		t.Fatal(err)
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	// 本物の major_hosts の行に左右されないよう、一時表で前回件数を作る。
	cfg.MaxConns = 1
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, `SET search_path=pg_temp;
 CREATE TEMP TABLE major_hosts(kind text, year int);
 INSERT INTO major_hosts SELECT 'worlds', g FROM generate_series(2091,2094) g;
 INSERT INTO major_hosts SELECT 'olympics', 2092`)
		return err
	}
	ctx := t.Context()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	hosts := func(n int) []competitions.MajorHost { return make([]competitions.MajorHost, n) }
	for _, tc := range []struct {
		kind    string
		fetched int
		allow   bool
		want    string
	}{
		{"worlds", 3, false, ""},     // 1回分終わって減るのは通常
		{"worlds", 2, false, ""},     // 半分ちょうどは通す
		{"worlds", 1, false, "半分未満"}, // 4→1
		{"worlds", 13, false, "3倍"},  // 4→13
		{"worlds", 1, true, ""},      // 運営者が確認して許可
		{"worlds", 21, true, "上限"},   // 上限は許可しても外さない
		{"olympics", 3, false, ""},   // 前回が少ないときは比較しない
		{"olympics", 21, false, "上限"},
	} {
		err := guardMajorHostsCount(ctx, pool, tc.kind, hosts(tc.fetched), tc.allow)
		if tc.want == "" {
			if err != nil {
				t.Fatalf("%s %d: %v", tc.kind, tc.fetched, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "開催地（"+tc.kind+"）") {
			t.Fatalf("%s %d: err=%v want %q", tc.kind, tc.fetched, err, tc.want)
		}
	}
}
