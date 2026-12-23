package migrate_test

import (
	"context"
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

// #2344：納品要約の表（000311）は、支払い行がある DB にも適用でき、巻き戻しで表だけが消え、支払い行は残る。
// 支払い行が消えれば要約も消え（単独で残らない）、支払い2種のどちらか一方にだけ付く。
func TestWithdrawDeliverySummariesMigration(t *testing.T) {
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
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	name := "withdraw_summaries_" + uuid.New().String()[:8]
	ident := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+ident); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE "+ident+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	}()
	u.Path = "/" + name
	conn, err := pgx.Connect(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	src, err := iofs.New(migrations.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	m, err := gomigrate.NewWithSourceInstance("iofs", src, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	migrateTo := func(v uint) {
		t.Helper()
		if err := m.Migrate(v); err != nil {
			t.Fatalf("migrate to %d: %v", v, err)
		}
	}
	tableExists := func() bool {
		t.Helper()
		var ok bool
		if err := conn.QueryRow(ctx, `SELECT to_regclass('public.withdraw_delivery_summaries') IS NOT NULL`).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		return ok
	}

	migrateTo(309)
	payment := uuid.New()
	exec(`INSERT INTO review_payments (id, method, amount_yen, checkout_session_id, checkout_url, session_expires_at, payment_intent_id, status, captured_at)
		VALUES ($1, 'card', 5000, 'cs_mig', 'https://checkout.example', now(), 'pi_mig', 'captured', now())`, payment)
	exec(`INSERT INTO order_records (order_id, user_id, coach_id, product, contracted_at, declared_country, currency, price_minor, charged_minor, payment_id, retain_until)
		VALUES ('ord_mig', gen_random_uuid(), gen_random_uuid(), 'standard', now(), 'US', 'USD', 5000, 5000, 'pi_mig_usd', current_date)`)

	migrateTo(311)
	if !tableExists() {
		t.Fatal("311: table missing")
	}
	request := uuid.New()
	exec(`INSERT INTO withdraw_delivery_summaries (review_payment_id, request_id, product, requested_at) VALUES ($1, $2, 'standard', now())`, payment, request)
	exec(`INSERT INTO withdraw_delivery_summaries (order_id, request_id, product, requested_at) VALUES ('ord_mig', $1, 'premium', now())`, request)
	for _, bad := range []string{
		`INSERT INTO withdraw_delivery_summaries (request_id, product, requested_at) VALUES (gen_random_uuid(), 'standard', now())`,
		`INSERT INTO withdraw_delivery_summaries (review_payment_id, order_id, request_id, product, requested_at) VALUES ('` + payment.String() + `', 'ord_mig', gen_random_uuid(), 'standard', now())`,
		`INSERT INTO withdraw_delivery_summaries (review_payment_id, request_id, product, requested_at) VALUES (gen_random_uuid(), gen_random_uuid(), 'standard', now())`,
		`INSERT INTO withdraw_delivery_summaries (review_payment_id, request_id, product, requested_at) VALUES ('` + payment.String() + `', gen_random_uuid(), 'support', now())`,
	} {
		if _, err := conn.Exec(ctx, bad); err == nil {
			t.Fatalf("accepted: %s", bad)
		}
	}
	// 取引記録が保存期間を過ぎて消えると、要約も一緒に消える。
	exec(`DELETE FROM order_records WHERE order_id='ord_mig'`)
	var n int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM withdraw_delivery_summaries`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("summaries after order delete = %d %v", n, err)
	}

	migrateTo(309)
	if tableExists() {
		t.Fatal("309: table remains")
	}
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM review_payments WHERE id=$1`, payment).Scan(&n); err != nil || n != 1 {
		t.Fatalf("payment lost on down: %d %v", n, err)
	}
	migrateTo(311)
	if !tableExists() {
		t.Fatal("311 again: table missing")
	}
}
