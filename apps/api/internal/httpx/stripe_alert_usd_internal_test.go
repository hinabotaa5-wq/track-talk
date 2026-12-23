package httpx

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/commerce"
	"github.com/hinata/track-talk/apps/api/internal/stripe"
)

// 本体 #2346: stripe_alert（見覚えのない返金の検知）が、アプリ自身の USD 返金を警告しない。
// 記録のない USD 返金（ダッシュボードからの直接返金）と JPY の従来の挙動は警告のまま。

type usdAlertStripe struct {
	mu sync.Mutex
	// byIntent は GET /v1/refunds?payment_intent= に返す返金（Stripe 上の返金の代わり）。
	byIntent map[string][]map[string]any
	// listed は日次照合の GET /v1/refunds（payment_intent なし）に返す返金。
	listed []map[string]any
}

func (f *usdAlertStripe) add(intent, id string, amount int, status string, created int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.byIntent[intent] = append(f.byIntent[intent], map[string]any{
		"id": id, "amount": amount, "currency": "usd", "status": status, "payment_intent": intent, "created": created,
	})
}

type usdAlertFixture struct {
	s       *Server
	f       *usdAlertStripe
	orderID string
	intent  string
	units   []string
	logs    *bytes.Buffer
}

// newUSDAlertFixture は units 単位の USD 注文（返金承認済み）と取引記録を作り、Stripe を偽物に差し替える。
func newUSDAlertFixture(t *testing.T, units int) *usdAlertFixture {
	t.Helper()
	s := commerceTestServer(t)
	s.ttmRateProvider = couponReturnTTM{}
	ctx := context.Background()
	orderID := "usd-alert-" + uuid.NewString()
	intent := "pi_usd_alert_" + uuid.NewString()
	paid := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	x := &usdAlertFixture{s: s, orderID: orderID, intent: intent, f: &usdAlertStripe{byIntent: map[string][]map[string]any{}}}
	inputs := make([]commerceUnitInput, units)
	for i := range inputs {
		id := orderID + "-u" + string(rune('a'+i))
		x.units = append(x.units, id)
		kind := commerce.UnitGroup
		if units == 1 {
			kind = commerce.UnitSingle
		}
		inputs[i] = commerceUnitInput{UnitID: id, Kind: kind, State: commerce.RefundApproved}
	}
	product := "premium"
	if units == 1 {
		product = "standard"
	}
	if _, err := s.createCommerceOrder(ctx, commerceOrderInput{
		OrderID: orderID, UserID: uuid.New(), CoachID: uuid.New(), Product: product,
		State: commerce.OrderInProgress, IsTest: commerce.No, PaidAt: &paid, Units: inputs,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO order_records
		(order_id, user_id, coach_id, product, contracted_at, declared_country, declared_state,
		 billing_state, currency, price_minor, coupon_minor, tax_minor, charged_minor, coupon_id,
		 payment_id, status, retain_until, discount_kind)
		VALUES ($1,$2,$3,$4,$5,'US','KY','KY','USD',20000,2000,1080,19080,NULL,$6,'paid','2033-12-31','referral_code')`,
		orderID, uuid.New(), uuid.New(), product, paid, intent); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < units; i++ {
		if _, err := s.pool.Exec(ctx, `INSERT INTO order_record_units (order_id, unit_index, weight, allocation_minor, status)
			VALUES ($1,$2,1,1000,'pending')`, orderID, i); err != nil {
			t.Fatal(err)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		x.f.mu.Lock()
		defer x.f.mu.Unlock()
		if r.Method == http.MethodGet && r.URL.Path == "/v1/transfers" {
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{}, "has_more": false})
			return
		}
		if r.Method != http.MethodGet || r.URL.Path != "/v1/refunds" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		data := x.f.listed
		if pi := r.URL.Query().Get("payment_intent"); pi != "" {
			data = x.f.byIntent[pi]
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": append([]map[string]any{}, data...), "has_more": false})
	}))
	t.Cleanup(srv.Close)
	s.stripe = stripe.Client{Secret: "sk_test_usd_alert", APIBase: srv.URL, HTTP: srv.Client()}
	x.logs = &bytes.Buffer{}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(x.logs, nil)))
	t.Cleanup(func() {
		slog.SetDefault(previous)
		ctx := context.Background()
		_, _ = s.pool.Exec(ctx, `DELETE FROM fraud_refund_executions WHERE order_id=$1`, orderID)
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, `SELECT set_config('tracktalk.retention_delete', 'on', true)`); err != nil {
			t.Error(err)
			return
		}
		if _, err := tx.Exec(ctx, `DELETE FROM order_records WHERE order_id=$1`, orderID); err != nil {
			t.Error(err)
			return
		}
		if err := tx.Commit(ctx); err != nil {
			t.Error(err)
		}
	})
	return x
}

// appRefund は、アプリの USD 返金1件（実行台帳→Stripe 返金→確定）を記録する。
// withTTM=false は認識日 TTM が引けず取引記録に返金 ID が残らない場合。
func (x *usdAlertFixture) appRefund(t *testing.T, unit int, cash int64, refundID string, withTTM bool) {
	t.Helper()
	ctx := context.Background()
	if err := admitFraudRefundForTest(ctx, x.s, x.orderID, x.units[unit], cash); err != nil {
		t.Fatalf("admit unit %d: %v", unit, err)
	}
	if !withTTM {
		saved := x.s.ttmRateProvider
		x.s.ttmRateProvider = nil
		defer func() { x.s.ttmRateProvider = saved }()
	}
	plan := usdRefundPlan{
		orderID: x.orderID, unitID: x.units[unit], unitIndex: unit,
		inc: commerce.RefundIncrement{Gross: cash, Cash: cash},
	}
	if _, err := x.s.finalizeUSDUnitRefund(ctx, plan, refundID, time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("finalize unit %d: %v", unit, err)
	}
}

// failedAppRefund は、実行台帳には記録したが Stripe 返金が成立せず確定していない単位（返金待ちのまま）。
func (x *usdAlertFixture) failedAppRefund(t *testing.T, unit int, cash int64) {
	t.Helper()
	if err := admitFraudRefundForTest(context.Background(), x.s, x.orderID, x.units[unit], cash); err != nil {
		t.Fatalf("admit unit %d: %v", unit, err)
	}
}

// admitFraudRefundForTest は、executeUSDUnitRefund が Stripe へ送る前に書く実行台帳の行と同じものを入れる。
func admitFraudRefundForTest(ctx context.Context, s *Server, orderID, unitID string, cash int64) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO fraud_refund_executions (order_id, refund_event_id, cash_minor, currency)
		VALUES ($1, $2, $3, 'USD')`, orderID, usdRefundEventID(unitID), cash)
	return err
}

func (x *usdAlertFixture) notice(id string, amount int) refundNotice {
	return refundNotice{RefundID: id, PaymentIntent: x.intent, Amount: amount, Currency: "usd"}
}

// alerted は、その返金を見覚えのない返金として検知したか（Webhook と同じ alertUnknownRefund を通す）。
func (x *usdAlertFixture) alerted(t *testing.T, n refundNotice) bool {
	t.Helper()
	x.logs.Reset()
	x.s.alertUnknownRefund(context.Background(), n, time.Now())
	out := x.logs.String()
	if strings.Contains(out, "stripe refund check") {
		t.Fatalf("refund check failed: %s", out)
	}
	return strings.Contains(out, `"msg":"unknown stripe refund"`) && strings.Contains(out, n.RefundID)
}

func uniqueRefundID(prefix string) string { return prefix + "_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16] }

// 1. アプリ記録のある USD 全額返金（48時間期限切れ自動返金の確定）→ 警告なし。
// Webhook（refund.created / charge.refunded）の読み取りでも通貨を拾って照合する。
func TestStripeAlertUSDFullRefundKnown(t *testing.T) {
	x := newUSDAlertFixture(t, 1)
	re := uniqueRefundID("re_full")
	x.appRefund(t, 0, 19080, re, true)
	x.f.add(x.intent, re, 19080, "succeeded", 100)
	if x.alerted(t, x.notice(re, 19080)) {
		t.Fatal("app USD full refund alerted")
	}
	for _, ev := range []struct {
		typ string
		obj map[string]any
	}{
		{"refund.created", map[string]any{"id": re, "amount": 19080, "currency": "usd", "payment_intent": x.intent, "status": "succeeded"}},
		{"charge.refunded", map[string]any{"id": "ch_x", "amount": 19080, "amount_refunded": 19080, "currency": "usd", "payment_intent": x.intent,
			"refunds": map[string]any{"data": []map[string]any{{"id": re, "amount": 19080}}}}},
	} {
		raw, _ := json.Marshal(ev.obj)
		var event stripe.Event
		event.ID, event.Type, event.Data.Object = "evt_"+ev.typ, ev.typ, raw
		x.logs.Reset()
		x.s.securitySeen = nil
		x.s.handleStripeMoneyAlert(context.Background(), event)
		if strings.Contains(x.logs.String(), "unknown stripe refund") {
			t.Fatalf("%s: app USD refund alerted: %s", ev.typ, x.logs.String())
		}
	}
}

// 1'. 認識日 TTM が引けず取引記録に返金 ID が無いときも、確定済みの実行台帳で照合して警告しない。
func TestStripeAlertUSDFullRefundKnownWithoutOrderRecordEvent(t *testing.T) {
	x := newUSDAlertFixture(t, 1)
	re := uniqueRefundID("re_nottm")
	x.appRefund(t, 0, 19080, re, false)
	x.f.add(x.intent, re, 19080, "succeeded", 100)
	if x.alerted(t, x.notice(re, 19080)) {
		t.Fatal("app USD refund without order record event alerted")
	}
}

// 2. アプリ記録のある USD 部分返金（単位ごとの返金）→ 警告なし。
func TestStripeAlertUSDPartialRefundKnown(t *testing.T) {
	x := newUSDAlertFixture(t, 3)
	re := uniqueRefundID("re_part")
	x.appRefund(t, 1, 6360, re, true)
	x.f.add(x.intent, re, 6360, "succeeded", 100)
	if x.alerted(t, x.notice(re, 6360)) {
		t.Fatal("app USD partial refund alerted")
	}
}

// 3. 同一注文への USD 返金2回・記録2件 → どちらも警告なし（返金 ID あり・なしの両方）。
func TestStripeAlertUSDTwoRefundsTwoRecords(t *testing.T) {
	for _, withTTM := range []bool{true, false} {
		x := newUSDAlertFixture(t, 2)
		re1, re2 := uniqueRefundID("re_two1"), uniqueRefundID("re_two2")
		x.appRefund(t, 0, 9540, re1, withTTM)
		x.appRefund(t, 1, 9540, re2, withTTM)
		x.f.add(x.intent, re1, 9540, "succeeded", 100)
		x.f.add(x.intent, re2, 9540, "succeeded", 200)
		if x.alerted(t, x.notice(re1, 9540)) || x.alerted(t, x.notice(re2, 9540)) {
			t.Fatalf("withTTM=%v: app USD refunds alerted", withTTM)
		}
	}
}

// 4. 同一注文への USD 返金2回・記録1件 → 記録に合わない1件は警告（1記録で2返金を相殺しない）。
func TestStripeAlertUSDTwoRefundsOneRecord(t *testing.T) {
	// 返金 ID が記録されている場合：記録の ID の返金は警告なし、もう1件は警告。
	x := newUSDAlertFixture(t, 2)
	app, dash := uniqueRefundID("re_app"), uniqueRefundID("re_dash")
	x.appRefund(t, 0, 9540, app, true)
	x.f.add(x.intent, app, 9540, "succeeded", 100)
	x.f.add(x.intent, dash, 9540, "succeeded", 200)
	if x.alerted(t, x.notice(app, 9540)) {
		t.Fatal("recorded app refund alerted")
	}
	if !x.alerted(t, x.notice(dash, 9540)) {
		t.Fatal("second refund with one record must be alerted")
	}
	// 返金 ID が記録されていない場合（TTM なし）：空き枠1つに対して2件目は警告。
	y := newUSDAlertFixture(t, 2)
	app2, dash2 := uniqueRefundID("re_app"), uniqueRefundID("re_dash")
	y.appRefund(t, 0, 9540, app2, false)
	y.f.add(y.intent, app2, 9540, "succeeded", 100)
	y.f.add(y.intent, dash2, 9540, "succeeded", 200)
	if y.alerted(t, y.notice(app2, 9540)) {
		t.Fatal("app refund without recorded ID alerted")
	}
	if !y.alerted(t, y.notice(dash2, 9540)) {
		t.Fatal("second refund beyond one execution must be alerted")
	}
}

// 5. アプリ記録のない USD 返金（ダッシュボード直接返金）→ 警告あり。記録の無い支払いでも同じ。
func TestStripeAlertUSDDashboardRefundAlerted(t *testing.T) {
	x := newUSDAlertFixture(t, 1)
	dash := uniqueRefundID("re_dash")
	x.f.add(x.intent, dash, 5000, "succeeded", 100)
	if !x.alerted(t, x.notice(dash, 5000)) {
		t.Fatal("dashboard USD refund must be alerted")
	}
	other := uniqueRefundID("re_other")
	if !x.alerted(t, refundNotice{RefundID: other, PaymentIntent: "pi_unknown_" + uuid.NewString(), Amount: 5000, Currency: "usd"}) {
		t.Fatal("USD refund on unknown payment must be alerted")
	}
}

// 6. 額・通貨だけが一致し、返金 ID・PaymentIntent が一致しない USD 返金 → 警告あり。
func TestStripeAlertUSDAmountOnlyMatchAlerted(t *testing.T) {
	x := newUSDAlertFixture(t, 1)
	re := uniqueRefundID("re_app")
	x.appRefund(t, 0, 19080, re, true)
	x.f.add(x.intent, re, 19080, "succeeded", 100)
	otherIntent := "pi_other_" + uuid.NewString()
	forged := uniqueRefundID("re_forged")
	x.f.add(otherIntent, forged, 19080, "succeeded", 100)
	if !x.alerted(t, refundNotice{RefundID: forged, PaymentIntent: otherIntent, Amount: 19080, Currency: "usd"}) {
		t.Fatal("amount/currency-only match must be alerted")
	}
	// 同じ支払いでも額が違えば合わない。
	diff := uniqueRefundID("re_diff")
	x.f.add(x.intent, diff, 100, "succeeded", 200)
	if !x.alerted(t, x.notice(diff, 100)) {
		t.Fatal("different amount on same payment must be alerted")
	}
}

// 7・8. JPY は従来どおり：アプリ記録のある返金は警告なし、記録の無い返金（ダッシュボード直接）は警告。
func TestStripeAlertJPYUnchanged(t *testing.T) {
	x := newUSDAlertFixture(t, 1)
	ctx := context.Background()
	jpyKnown := uniqueRefundID("re_jpy")
	opID := uuid.New()
	if _, err := x.s.pool.Exec(ctx, `INSERT INTO captured_payment_refunds
		(id, source, payment_id, payment_intent_id, amount_yen, reason, origin, status, stripe_refund_id)
		VALUES ($1,'review',$2,$3,1500,'test','admin','succeeded',$4)`, opID, uuid.New(), "pi_jpy_"+uuid.NewString(), jpyKnown); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = x.s.pool.Exec(context.Background(), `DELETE FROM captured_payment_refunds WHERE id=$1`, opID) })
	if x.alerted(t, refundNotice{RefundID: jpyKnown, PaymentIntent: "pi_jpy_known", Amount: 1500, Currency: "jpy"}) {
		t.Fatal("app JPY refund alerted")
	}
	jpyDash := uniqueRefundID("re_jpy_dash")
	if !x.alerted(t, refundNotice{RefundID: jpyDash, PaymentIntent: "pi_jpy_dash_" + uuid.NewString(), Amount: 1500, Currency: "jpy"}) {
		t.Fatal("dashboard JPY refund must be alerted")
	}
}

// 9. USD 返金の記録が失敗（実行台帳だけで単位は返金待ちのまま）で、Stripe に返金がある → 警告あり。
func TestStripeAlertUSDFailedRecordDoesNotOffset(t *testing.T) {
	x := newUSDAlertFixture(t, 1)
	x.failedAppRefund(t, 0, 19080)
	dash := uniqueRefundID("re_dash")
	x.f.add(x.intent, dash, 19080, "succeeded", 100)
	if !x.alerted(t, x.notice(dash, 19080)) {
		t.Fatal("refund offset by a failed (unfinalized) record")
	}
}

// 10. 返金0件の通常時 → 日次照合で警告なし・エラーなし。
// あわせて、日次照合でもアプリの USD 返金は警告せず、記録の無い USD 返金は警告する。
func TestStripeAlertUSDDailyReconcile(t *testing.T) {
	x := newUSDAlertFixture(t, 2)
	if err := x.s.reconcileStripeMoney(context.Background()); err != nil {
		t.Fatalf("reconcile with no refunds: %v", err)
	}
	if strings.Contains(x.logs.String(), "unknown stripe refund") {
		t.Fatalf("alert without refunds: %s", x.logs.String())
	}
	app, dash := uniqueRefundID("re_app"), uniqueRefundID("re_dash")
	x.appRefund(t, 0, 9540, app, false)
	x.f.add(x.intent, app, 9540, "succeeded", 100)
	x.f.add(x.intent, dash, 9540, "succeeded", 200)
	x.f.mu.Lock()
	x.f.listed = append([]map[string]any{}, x.f.byIntent[x.intent]...)
	x.f.mu.Unlock()
	x.s.stripeReconciledDay = ""
	x.logs.Reset()
	if err := x.s.reconcileStripeMoney(context.Background()); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	out := x.logs.String()
	if strings.Contains(out, app) {
		t.Fatalf("app USD refund alerted in daily reconcile: %s", out)
	}
	if !strings.Contains(out, `"msg":"unknown stripe refund"`) || !strings.Contains(out, dash) {
		t.Fatalf("dashboard USD refund must stay alerted in daily reconcile: %s", out)
	}
}

// 空き枠の割り当ての判定そのもの（作られた順・失敗の除外・記録済みの除外）。
func TestUSDRefundWithinSlots(t *testing.T) {
	target := refundNotice{RefundID: "re_b", Amount: 500}
	remote := []stripe.Refund{
		{ID: "re_a", Amount: 500, Status: "succeeded", Created: 1},
		{ID: "re_b", Amount: 500, Status: "succeeded", Created: 2},
		{ID: "re_c", Amount: 500, Status: "failed", Created: 0},
		{ID: "re_d", Amount: 700, Status: "succeeded", Created: 0},
	}
	if usdRefundWithinSlots(remote, map[string]bool{}, target, 1) {
		t.Fatal("second refund fit in one slot")
	}
	if !usdRefundWithinSlots(remote, map[string]bool{}, target, 2) {
		t.Fatal("second refund did not fit in two slots")
	}
	if !usdRefundWithinSlots(remote, map[string]bool{"re_a": true}, target, 1) {
		t.Fatal("claimed refund still took a slot")
	}
	if usdRefundWithinSlots(remote, map[string]bool{"re_b": true}, target, 5) {
		t.Fatal("claimed target matched a slot")
	}
	if usdRefundWithinSlots(remote, nil, target, 0) {
		t.Fatal("matched without slots")
	}
	// 一覧にまだ無い返金は最後に作られたものとして数える。
	if usdRefundWithinSlots(remote, map[string]bool{}, refundNotice{RefundID: "re_new", Amount: 500}, 2) ||
		!usdRefundWithinSlots(remote, map[string]bool{}, refundNotice{RefundID: "re_new", Amount: 500}, 3) {
		t.Fatal("unlisted refund ordering")
	}
}
