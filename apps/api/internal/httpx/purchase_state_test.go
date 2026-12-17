package httpx

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/salestax"
	"github.com/jackc/pgx/v5"
)

func TestPurchaseStateNexus(t *testing.T) {
	s := commerceTestServer(t)
	ctx := t.Context()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	q := db.New(tx)
	exec := func(sql string) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	// Isolate a fixed calendar and exercise the real monitoring queries.
	exec(`CREATE TEMP TABLE commerce_orders AS SELECT i::text order_id,false is_test,
 CASE WHEN i=1 THEN '2025-12-31 12:00Z' ELSE '2026-02-01 12:00Z' END::timestamptz paid_at FROM generate_series(1,201) i;
 CREATE TEMP TABLE commerce_us_checkouts AS SELECT order_id,
 CASE WHEN order_id='1' THEN 'PA' ELSE 'AR' END declared_state,'KY' billing_state,
 CASE WHEN order_id='1' THEN 10000001 ELSE 100 END::bigint price_cents,25::bigint coupon_cents,0::bigint tax_cents FROM commerce_orders;
 INSERT INTO sales_tax_threshold_overrides(state,threshold_cents,mode) VALUES ('KY',10000001,'amount_only');
 INSERT INTO sales_tax_registrations(state,registered_on,frequency) VALUES ('KY','2026-04-01','monthly'),('PA','2026-04-01','monthly')`)
	now := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	view := func(state string) salesTaxStateView {
		t.Helper()
		rows, err := salesTaxViews(ctx, q, now, state)
		if err != nil || len(rows) != 1 {
			t.Fatal(rows, err)
		}
		return rows[0]
	}
	check := func(state string, blocked, collect bool) {
		t.Helper()
		v := view(state)
		got, err := purchaseStateDecision(v)
		if got != collect || (err != nil) != blocked {
			t.Fatal(v, got, err)
		}
		if blocked && err.(*stateSaleBlock).Code != "sales_tax_registration_required" {
			t.Fatal(err)
		}
	}
	now = now.Add(-time.Second)
	check("PA", false, false)
	check("KY", true, false)
	now = now.Add(time.Second)
	check("PA", true, false)
	check("KY", false, true)
	check("AR", true, false)
	if _, _, hit := assessNexusLevel(100, 200, string(salestax.NexusAmountAndTx), 100, 199); hit {
		t.Fatal("table AND mode requires both thresholds")
	}
	rows, err := salesTaxViews(ctx, q, now, "")
	if err != nil || len(rows) != 51 {
		t.Fatal(err)
	}
	for _, v := range rows {
		if v.State == "KY" || v.State == "AR" {
			p := view(v.State)
			if !v.Exceeded || v.Exceeded != p.Exceeded || v.TxCount != p.TxCount || v.GrossSalesCents != p.GrossSalesCents || v.NetSalesCents >= v.GrossSalesCents {
				t.Fatal(v, p)
			}
		}
	}
	exec(`UPDATE sales_tax_registrations SET deregistered_on='2026-04-01' WHERE state='KY';
 UPDATE sales_tax_threshold_overrides SET mode='amount_and_tx',tx_threshold=2 WHERE state='KY'`)
	check("KY", false, false)
	exec(`UPDATE sales_tax_threshold_overrides SET tx_threshold=1 WHERE state='KY'`)
	check("KY", true, false)
	exec(`UPDATE commerce_us_checkouts SET price_cents=10000000 WHERE order_id='1'`)
	check("PA", false, false)
	exec(`UPDATE commerce_us_checkouts SET price_cents=10000001 WHERE order_id='1';
 UPDATE commerce_orders SET paid_at='2026-01-01 12:00Z' WHERE order_id='1'`)
	check("PA", false, false)
	for _, class := range []salestax.Classification{salestax.ClassBuyerTaxable, salestax.ClassNonTaxable, salestax.ClassSellerTax, salestax.ClassNoSalesTax} {
		v := salesTaxStateView{Registered: true, Exceeded: true, Classification: string(class)}
		if collect, err := purchaseStateDecision(v); err != nil || collect != (class == salestax.ClassBuyerTaxable) {
			t.Fatal(class, err)
		}
	}
	for _, table := range []string{"sales_tax_state_holds", "sales_tax_registrations", "sales_tax_threshold_overrides", "commerce_us_checkouts"} {
		fault := errors.New(table)
		broken := db.New(failingTaxQuery{tx, table, fault})
		if _, err := purchaseState(ctx, broken, "TX"); !errors.Is(err, fault) {
			t.Fatal(table, err)
		}
	}
}

type failingTaxQuery struct {
	db.DBTX
	table string
	err   error
}

func (f failingTaxQuery) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	if strings.Contains(sql, f.table) {
		return nil, f.err
	}
	return f.DBTX.Query(ctx, sql, args...)
}
