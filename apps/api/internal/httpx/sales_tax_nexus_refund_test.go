package httpx

import (
	"testing"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/salestax"
)

// nexusRefundOf は返金エンジン（CM-06）と同じ配分で、返金済み単位の分だけを返す。
func TestNexusRefundOf(t *testing.T) {
	units := func(weights []int64, refunded ...int) []db.ListUSNexusRefundUnitsRow {
		out := make([]db.ListUSNexusRefundUnitsRow, len(weights))
		for i, w := range weights {
			out[i] = db.ListUSNexusRefundUnitsRow{OrderID: "o", UnitIndex: int32(i), Weight: w}
		}
		for _, i := range refunded {
			out[i].Refunded = true
		}
		return out
	}
	cases := []struct {
		name               string
		price, coupon, tax int64
		units              []db.ListUSNexusRefundUnitsRow
		gross, net, taxR   int64
		full               bool
	}{
		{"返金なし", 600, 100, 36, nil, 0, 0, 0, false},
		{"返金済み単位なし", 600, 100, 36, units([]int64{1}), 0, 0, 0, false},
		// 全額返金は P・P-C・T をちょうど差し引く（クーポンは二重に引かない）。
		{"全額返金", 600, 100, 36, units([]int64{1}, 0), 600, 500, 36, true},
		// プレミアム（重み 3:3:1）の1単位だけ返金: G=round(700*3/7)=300、
		// クーポン分 round(70*300/700)=30、税 round(42*300/700)=18。
		{"部分返金", 700, 70, 42, units([]int64{3, 3, 1}, 0), 300, 270, 18, false},
		{"部分返金（総括のみ）", 700, 0, 0, units([]int64{3, 3, 1}, 2), 100, 100, 0, false},
		{"全単位返金", 700, 70, 42, units([]int64{3, 3, 1}, 0, 1, 2), 700, 630, 42, true},
	}
	for _, c := range cases {
		got, err := nexusRefundOf(c.price, c.coupon, c.tax, c.units)
		if err != nil {
			t.Fatal(c.name, err)
		}
		if got.gross != c.gross || got.net != c.net || got.tax != c.taxR || got.full != c.full {
			t.Fatalf("%s: got %+v want gross=%d net=%d tax=%d full=%v", c.name, got, c.gross, c.net, c.taxR, c.full)
		}
		// 二重控除がないこと: 残る net は「残る gross − 残るクーポン」に等しい。
		if c.price > 0 && got.gross > 0 {
			ledgerCoupon := got.gross - got.net
			if (c.price-c.coupon)-got.net != (c.price-got.gross)-(c.coupon-ledgerCoupon) {
				t.Fatalf("%s: coupon deducted twice %+v", c.name, got)
			}
		}
	}
	if _, err := nexusRefundOf(700, 0, 0, units([]int64{0, 1}, 1)); err == nil {
		t.Fatal("zero weight must be rejected")
	}
}

// 州別売上は返金分を差し引いた額で判定する（実クエリで確認）。
func TestSalesTaxNexusNetOfRefunds(t *testing.T) {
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
	// 固定データで監視クエリを実物どおり回す（purchase_state_test と同じ一時表の置き換え）。
	// KY: k1 全額返金（クーポンあり）、k2 プレミアム1単位返金、k3 返金なし。
	// PA: p1 前年末の注文を翌年に全額返金、p2 当年の注文。
	exec(`CREATE TEMP TABLE commerce_orders (order_id text, is_test boolean, paid_at timestamptz);
 INSERT INTO commerce_orders VALUES
  ('k1',false,'2026-02-01 12:00Z'),('k2',false,'2026-02-02 12:00Z'),('k3',false,'2026-02-03 12:00Z'),
  ('p1',false,'2025-12-31 12:00Z'),('p2',false,'2026-02-01 12:00Z'),('t1',true,'2026-02-01 12:00Z');
 CREATE TEMP TABLE commerce_us_checkouts (order_id text, declared_state text, billing_state text,
  price_cents bigint, coupon_cents bigint, tax_cents bigint);
 INSERT INTO commerce_us_checkouts VALUES
  ('k1','KY','KY',600,100,30),('k2','KY','KY',700,0,42),('k3','KY','KY',200,0,12),
  ('p1','PA','PA',1000,0,0),('p2','PA','PA',300,0,0),('t1','KY','KY',5000,0,0);
 CREATE TEMP TABLE order_record_units (order_id text, unit_index integer, weight bigint,
  status text, refunded_at timestamptz);
 INSERT INTO order_record_units VALUES
  ('k1',0,1,'pending',NULL),
  ('k2',0,3,'pending',NULL),('k2',1,3,'pending',NULL),('k2',2,1,'pending',NULL),
  ('k3',0,1,'delivered',NULL),
  ('p1',0,1,'pending',NULL),('p2',0,1,'delivered',NULL),
  ('t1',0,1,'refunded','2026-02-02 12:00Z');
 INSERT INTO sales_tax_threshold_overrides(state,threshold_cents,mode) VALUES ('KY',1000,'amount_only')`)
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	view := func(state string, purchase bool) salesTaxStateView {
		t.Helper()
		ps := ""
		if purchase {
			ps = state
		}
		rows, err := salesTaxViews(ctx, q, now, ps)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range rows {
			if v.State == state {
				return v
			}
		}
		t.Fatal("no view", state)
		return salesTaxStateView{}
	}

	// 3. 返金なしは従来どおり（gross=P 合計、net=P-C 合計、件数3、テスト注文除外）。
	before := view("KY", false)
	if before.GrossSalesCents != 1500 || before.NetSalesCents != 1400 || before.TaxCents != 84 ||
		before.TxCount != 3 || !before.Exceeded || before.AlertLevel != string(salestax.AlertExceeded) {
		t.Fatalf("before refunds: %+v", before)
	}
	if _, err := purchaseStateDecision(view("KY", true)); err == nil {
		t.Fatal("KY must be blocked at gross 1500 >= 1000 before refunds")
	}

	// 1・2. 全額返金は除外、部分返金は返金単位分（G=300）だけ差し引く。
	exec(`UPDATE order_record_units SET status='refunded', refunded_at='2026-02-05 12:00Z'
  WHERE (order_id='k1') OR (order_id='k2' AND unit_index=0)`)
	after := view("KY", false)
	// gross: k2 700-300 + k3 200 = 600。net: k2 (700-0)-300 + k3 200 = 600。
	// 税: k2 42-18 + k3 12 = 36。件数: k1 は販売取消として数えない。
	if after.GrossSalesCents != 600 || after.NetSalesCents != 600 || after.TaxCents != 36 || after.TxCount != 2 {
		t.Fatalf("after refunds: %+v", after)
	}
	if before.GrossSalesCents-after.GrossSalesCents != 900 {
		t.Fatalf("gross-net difference must be the refunded 600+300: %d", before.GrossSalesCents-after.GrossSalesCents)
	}
	// 4. 閾値未満に戻ると販売停止・通知の判定も net 基準になる（60% → 50%通知、停止なし）。
	if after.Exceeded || after.RatioBps != 6000 || after.AlertLevel != string(salestax.Alert50) {
		t.Fatalf("assessment must follow refunds: %+v", after)
	}
	if _, err := purchaseStateDecision(view("KY", true)); err != nil {
		t.Fatalf("KY must reopen below threshold after refunds: %v", err)
	}
	// 80%通知も返金後の額で判定する: k1 だけ返金なら k2 700 + k3 200 = 900 で 80%。
	exec(`UPDATE order_record_units SET status='pending', refunded_at=NULL WHERE order_id='k2'`)
	only80 := view("KY", false)
	if only80.GrossSalesCents != 900 || only80.Exceeded || only80.AlertLevel != string(salestax.Alert80) {
		t.Fatalf("80%% level must use refunded totals: %+v", only80)
	}

	// 6. クーポン付き部分返金でクーポンを二重に引かない:
	// k1 を 1単位→2単位(1:1) にして1単位返金。G=300、クーポン分50、
	// net = (600-100) - (300-50) = 250 = 残る gross 300 − 残るクーポン 50。
	exec(`UPDATE order_record_units SET status='pending', refunded_at=NULL WHERE order_id='k1';
 INSERT INTO order_record_units VALUES ('k1',1,1,'refunded','2026-02-05 12:00Z');
 UPDATE order_record_units SET status='pending', refunded_at=NULL WHERE order_id='k3'`)
	coupon := view("KY", false)
	// gross: k1 300 + k2 700 + k3 200 = 1200。net: k1 250 + k2 700 + k3 200 = 1150。
	if coupon.GrossSalesCents != 1200 || coupon.NetSalesCents != 1150 || coupon.TxCount != 3 {
		t.Fatalf("coupon partial refund: %+v", coupon)
	}

	// 5. 測定期間を跨ぐ返金は注文の期間（支払日）に帰属する。
	// p1（2025-12-31 支払い）を 2026-01-05 に全額返金 → 2025 年分から消え、
	// 2026 年分は p2 の 300 のまま（返金期間で引くと 300-1000 で負になる）。
	paBefore := view("PA", false)
	if paBefore.GrossSalesCents != 1000 || paBefore.WindowLabel != "2025" {
		t.Fatalf("PA before refund: %+v", paBefore)
	}
	exec(`UPDATE order_record_units SET status='refunded', refunded_at='2026-01-05 12:00Z' WHERE order_id='p1'`)
	paAfter := view("PA", false)
	if paAfter.GrossSalesCents != 300 || paAfter.WindowLabel != "2026" || paAfter.TxCount != 1 {
		t.Fatalf("PA after cross-period refund: %+v", paAfter)
	}
	// 購入時の PA 判定は前暦年だけを見るので、前年分は返金で 0 になる。
	if pa := view("PA", true); pa.GrossSalesCents != 0 || pa.TxCount != 0 || pa.Exceeded {
		t.Fatalf("PA purchase view after refund: %+v", pa)
	}
}
