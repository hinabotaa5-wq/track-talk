package httpx_test

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// 本体 #1453 T5：migration 000222 の up で紹介特典の付与額が 2000 になり、未使用の ¥500 クーポンだけが ¥2,000 になる
// （確保中・使用済み・失効は変えない）。down で付与額は 500 に戻る。どちらも 000196 の search_path 固定を保つ。
func TestReferralCoupon2000MigrationRoundTrip(t *testing.T) {
	_ = setup(t)
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	run := func(direction string) {
		t.Helper()
		source, err := os.ReadFile("../../migrations/000222_referral_coupon_2000." + direction + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		exec(string(source))
	}
	grant := func() (string, []string) {
		t.Helper()
		var src string
		var config []string
		if err := tx.QueryRow(ctx, `SELECT prosrc, coalesce(proconfig, '{}') FROM pg_proc WHERE proname='coaching_grant_referral'`).Scan(&src, &config); err != nil {
			t.Fatal(err)
		}
		return src, config
	}
	amounts := func(ids ...uuid.UUID) []int {
		t.Helper()
		out := make([]int, len(ids))
		for i, id := range ids {
			if err := tx.QueryRow(ctx, `SELECT amount_yen FROM coaching_coupons WHERE id=$1`, id).Scan(&out[i]); err != nil {
				t.Fatal(err)
			}
		}
		return out
	}
	owner := uuid.New()
	exec(`INSERT INTO profiles (id, nickname) VALUES ($1, 'p')`, owner)
	newCoupon := func(amount int, status, extra string) uuid.UUID {
		t.Helper()
		id := uuid.New()
		exec(`INSERT INTO coaching_coupons (id, owner_id, source, amount_yen, expires_at, status, reserved_at, used_at, ended_at)
			VALUES ($1, $2, 'referral', $3, now() + interval '6 months', $4,
			        CASE WHEN $5 = 'reserved' THEN now() END, CASE WHEN $5 = 'used' THEN now() END, CASE WHEN $5 = 'ended' THEN now() END)`,
			id, owner, amount, status, extra)
		return id
	}

	// 適用済み（000222）の状態から down：付与額は 500 に戻り、未使用の ¥2,000 は ¥500 に戻る。
	current := newCoupon(2000, "unused", "")
	run("down")
	if src, config := grant(); !strings.Contains(src, "'referral', 500, now()") || strings.Contains(src, "2000") ||
		!strings.Contains(strings.Join(config, ","), "search_path=public") {
		t.Fatalf("after down: %v %s", config, src)
	}
	if got := amounts(current); got[0] != 500 {
		t.Fatalf("after down unused coupon %v", got)
	}

	// 変更前の状態のクーポン（未使用・確保中・使用済み・失効・取り消し、すべて ¥500）から up。
	unused := newCoupon(500, "unused", "")
	reserved := newCoupon(500, "reserved", "reserved")
	used := newCoupon(500, "used", "used")
	expired := newCoupon(500, "expired", "ended")
	canceled := newCoupon(500, "canceled", "ended")
	run("up")
	if src, config := grant(); !strings.Contains(src, "'referral', 2000, now()") ||
		!strings.Contains(strings.Join(config, ","), "search_path=public") {
		t.Fatalf("after up: %v %s", config, src)
	}
	got := amounts(current, unused, reserved, used, expired, canceled)
	if want := []int{2000, 2000, 500, 500, 500, 500}; !slices.Equal(got, want) {
		t.Fatalf("after up amounts %v, want %v", got, want)
	}
}
