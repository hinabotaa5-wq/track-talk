package migrate_test

import (
	"context"
	"errors"
	"net/url"
	"os"
	"testing"
	"time"

	gomigrate "github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/migrations"
	"github.com/jackc/pgx/v5"
)

// 版324で、送金前の海外報酬（route='wise'）の pay_latest が「完了月の翌月15日と完了から30日目の早い方」に
// 早まること（#2486）。送金済み・取消し済み・国内の行と、もともと早い行は変わらない。down で元の基準に戻る。
func TestOverseasRewardPayLatestMigration(t *testing.T) {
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
	name := "reward_pay_latest_" + uuid.New().String()[:8]
	ident := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+ident); err != nil {
		t.Fatalf("create isolated test database: %v", err)
	}
	defer func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE "+ident+" WITH (FORCE)"); err != nil {
			t.Errorf("drop test database: %v", err)
		}
	}()
	parsedURL, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	parsedURL.Path = "/" + name
	migrationURL := parsedURL.String()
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
	migrateTo(323)
	conn, err := pgx.Connect(ctx, migrationURL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)

	date := func(s string) time.Time {
		d, err := time.Parse("2006-01-02", s)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	// 完了日・旧基準（完了＋30日）の行を作る。
	insert := func(key, route, status string, completed string, remitted bool) {
		t.Helper()
		c := date(completed)
		var remittance any
		if remitted {
			id := uuid.New()
			if _, err := conn.Exec(ctx, `INSERT INTO coach_remittances(id, coach_id, currency, amount_minor, route, idempotency_key)
				VALUES ($1,$2,'USD',7000,'wise',$3)`, id, uuid.New(), id.String()); err != nil {
				t.Fatal(err)
			}
			remittance = id
		}
		if _, err := conn.Exec(ctx, `INSERT INTO coach_reward_records(id, coach_id, order_id, unit_id, unit_kind, base_currency,
			base_amount_minor, rate_bps, reward_amount_minor, cancellation_minor, status, route, closing_date, pay_earliest, pay_latest,
			completed_at, remittance_id, idempotency_key)
			VALUES ($1,$2,$3,'u1','single','USD',10000,7000,7000,$4,$5,$6,$7,$8,$9,$10,$11,$3)`,
			uuid.New(), uuid.New(), key, map[string]int{"cancelled": 7000}[status], status, route,
			c, c.AddDate(0, 0, 15), c.AddDate(0, 0, 30), c, remittance); err != nil {
			t.Fatalf("insert %s: %v", key, err)
		}
	}
	insert("late", "wise", "accrued", "2026-12-20", false)                     // 翌月15日（1/15）が早い → 1/15
	insert("late-partial", "wise", "partially_cancelled", "2027-01-31", false) // 2/15
	insert("early", "wise", "accrued", "2026-12-10", false)                    // 30日目（1/9）が早い → 不変
	insert("paid", "wise", "paid", "2026-12-20", true)                         // 送金済み → 不変
	insert("remitting", "wise", "accrued", "2026-12-20", true)                 // 送金に紐づいた → 不変
	insert("cancelled", "wise", "cancelled", "2026-12-20", false)              // 取消し済み → 不変
	insert("domestic", "domestic_stripe", "accrued", "2026-12-20", false)

	payLatest := func(key string) string {
		t.Helper()
		var d time.Time
		if err := conn.QueryRow(ctx, `SELECT pay_latest FROM coach_reward_records WHERE order_id=$1`, key).Scan(&d); err != nil {
			t.Fatal(err)
		}
		return d.Format("2006-01-02")
	}
	before := map[string]string{}
	for _, k := range []string{"late", "late-partial", "early", "paid", "remitting", "cancelled", "domestic"} {
		before[k] = payLatest(k)
	}

	migrateTo(324)
	want := map[string]string{
		"late": "2027-01-15", "late-partial": "2027-02-15", "early": "2027-01-09",
		"paid": "2027-01-19", "remitting": "2027-01-19", "cancelled": "2027-01-19", "domestic": "2027-01-19",
	}
	for k, w := range want {
		if got := payLatest(k); got != w {
			t.Errorf("after 324 %s pay_latest=%s, want %s", k, got, w)
		}
	}

	migrateTo(323)
	for k, w := range before {
		if got := payLatest(k); got != w {
			t.Errorf("after down %s pay_latest=%s, want %s", k, got, w)
		}
	}
}
