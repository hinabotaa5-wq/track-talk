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
	"github.com/jackc/pgx/v5/pgconn"
)

// #2160: 版298では紹介コード割引（割引額あり・クーポンなし）の取引記録が制約で拒否され、
// 版299で discount_kind='referral_code' のときだけ受け付けること、版300で検証済みになること、
// down で旧制約（NOT VALID）に戻り新しい行には旧制約が効くことを確かめる。
func TestOrderRecordReferralDiscountMigration(t *testing.T) {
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
	name := "order_record_refdisc_" + uuid.New().String()[:8]
	ident := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+ident); err != nil {
		t.Fatalf("create isolated test database: %v", err)
	}
	defer func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE "+ident+" WITH (FORCE)"); err != nil {
			t.Errorf("drop test database: %v", err)
		}
	}()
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
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	// kind が nil のときは discount_kind 列に触れない（版298には列が無い）。
	insert := func(orderID string, couponID any, kind any) error {
		t.Helper()
		cols, vals := "", ""
		args := []any{orderID, uuid.New(), uuid.New(), couponID, "pi_" + orderID}
		if kind != nil {
			cols, vals = ", discount_kind", ", $6"
			args = append(args, kind)
		}
		_, err := c.Exec(ctx, `INSERT INTO order_records
			(order_id, user_id, coach_id, product, contracted_at, declared_country, declared_state,
			 currency, price_minor, coupon_minor, tax_minor, charged_minor, coupon_id, payment_id,
			 status, retain_until`+cols+`)
			VALUES ($1, $2, $3, 'standard', now(), 'US', 'KY', 'USD', 5000, 1000, 240, 4240, $4, $5,
			        'paid', '2033-12-31'`+vals+`)`, args...)
		return err
	}
	wantCheckViolation := func(err error, what string) {
		t.Helper()
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != "23514" {
			t.Fatalf("%s: want check violation, got %v", what, err)
		}
	}
	validated := func() bool {
		t.Helper()
		var ok bool
		if err := c.QueryRow(ctx, `SELECT convalidated FROM pg_constraint
			WHERE conrelid = 'order_records'::regclass AND conname = 'order_records_coupon_source_check'`).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		return ok
	}

	migrateTo(298)
	wantCheckViolation(insert("v298-ref", nil, nil), "298 referral discount without coupon")
	if err := insert("v298-coupon", "cpn-1", nil); err != nil {
		t.Fatalf("298 coupon order: %v", err)
	}

	migrateTo(299)
	if err := insert("v299-ref", nil, "referral_code"); err != nil {
		t.Fatalf("299 referral discount: %v", err)
	}
	wantCheckViolation(insert("v299-none", nil, nil), "299 discount without coupon or referral code")
	wantCheckViolation(insert("v299-kindcoupon", nil, "coupon"), "299 coupon kind without coupon id")
	wantCheckViolation(insert("v299-badkind", "cpn-2", "other"), "299 unknown discount kind")
	if err := insert("v299-coupon", "cpn-3", "coupon"); err != nil {
		t.Fatalf("299 coupon order: %v", err)
	}
	if validated() {
		t.Fatal("299 constraint must be added NOT VALID")
	}

	migrateTo(300)
	if !validated() {
		t.Fatal("300 must validate the constraint")
	}

	// down: 既存の紹介コード割引の行があっても戻せ、新しい行には旧制約が効く。
	migrateTo(298)
	wantCheckViolation(insert("down-ref", nil, nil), "down referral discount without coupon")
	var n int
	if err := c.QueryRow(ctx, `SELECT count(*) FROM order_records WHERE order_id='v299-ref'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("existing referral row after down: n=%d err=%v", n, err)
	}
	migrateTo(300)
	if err := insert("reup-ref", nil, "referral_code"); err != nil {
		t.Fatalf("re-up referral discount: %v", err)
	}
}
