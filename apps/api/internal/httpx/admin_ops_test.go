package httpx_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/migrations"
	"github.com/jackc/pgx/v5/pgxpool"
)

// A16 (CM-11): 監視・検索/出力の機微除去・Tier1停止/再開と監査記録。
func TestAdminOpsMonitoringStopResume(t *testing.T) {
	h := setup(t)
	_, tadmin := auditAdmin(t, h)
	user := uuid.New()
	tuser := token(t, user)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tuser, nil); rec.Code != http.StatusOK {
		t.Fatalf("user me %d", rec.Code)
	}

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	coach := uuid.New()
	orderID := "ops-test-order-" + uuid.NewString()
	if _, err := pool.Exec(ctx, `
		INSERT INTO order_records
			(order_id, user_id, coach_id, product, contracted_at, declared_country,
			 declared_state, currency, price_minor, charged_minor, payment_id,
			 checkout_id, status, retain_until)
		VALUES ($1, $2, $3, 'standard', now(), 'US', 'CA', 'USD', 5000, 5000,
		        'pi_secret_value', 'cs_secret_value', 'contracted', '2033-01-01')`,
		orderID, user, coach); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO commerce_orders (order_id, user_id, coach_id, product, state, is_test, paid_at)
		VALUES ($1, $2, $3, 'standard', 'in_progress', false, now())`,
		orderID, user, coach); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO commerce_units (unit_id, order_id, kind, state, refund_state, updated_at)
		VALUES ($1, $2, 'single', 'refund_approved_awaiting_execution',
		        'approved_awaiting_execution', $3)`,
		orderID+":single", orderID, time.Now().Add(-15*24*time.Hour)); err != nil {
		t.Fatal(err)
	}

	// 非管理者は監視・検索・停止のいずれもできない。
	for _, path := range []string{"/v1/admin/ops/monitoring", "/v1/admin/ops/orders"} {
		if rec := doJSON(t, h, http.MethodGet, path, tuser, nil); rec.Code != http.StatusForbidden {
			t.Fatalf("non-admin GET %s = %d", path, rec.Code)
		}
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/ops/sales-stop", tuser,
		map[string]any{"reason": "x"}); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin stop = %d", rec.Code)
	}

	// 監視: 進行中注文・返金待ち・14日警告・停止状態。
	rec := doJSON(t, h, http.MethodGet, "/v1/admin/ops/monitoring", tadmin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("monitoring %d %s", rec.Code, rec.Body.String())
	}
	var monitoring struct {
		OpenOrders     int `json:"open_orders"`
		PendingRefunds int `json:"pending_refunds"`
		Warnings       []struct {
			Kind string `json:"kind"`
		} `json:"warnings"`
		SalesGate struct {
			Stopped bool `json:"stopped"`
		} `json:"sales_gate"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &monitoring); err != nil {
		t.Fatal(err)
	}
	if monitoring.OpenOrders < 1 || monitoring.PendingRefunds < 1 ||
		len(monitoring.Warnings) == 0 || monitoring.SalesGate.Stopped {
		t.Fatalf("monitoring = %+v", monitoring)
	}

	// 検索・詳細・出力に機微情報が出ない。
	rec = doJSON(t, h, http.MethodGet, "/v1/admin/ops/orders?q="+orderID, tadmin, nil)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "pi_secret_value") ||
		strings.Contains(rec.Body.String(), "cs_secret_value") {
		t.Fatalf("search %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodGet, "/v1/admin/ops/orders/export", tadmin, nil)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "pi_secret_value") ||
		!strings.Contains(rec.Body.String(), orderID) {
		t.Fatalf("export %d %s", rec.Code, rec.Body.String())
	}

	// 理由なし停止は不可。理由つき停止は新規販売のみ止める。
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/ops/sales-stop", tadmin,
		map[string]any{"reason": ""}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("stop without reason = %d", rec.Code)
	}
	rec = doJSON(t, h, http.MethodPost, "/v1/admin/ops/sales-stop", tadmin,
		map[string]any{"reason": "incident drill"})
	if rec.Code != http.StatusOK {
		t.Fatalf("stop %d %s", rec.Code, rec.Body.String())
	}
	var stopped struct {
		SalesGate struct {
			Stopped            bool `json:"stopped"`
			CanStartNewSale    bool `json:"can_start_new_sale"`
			CanFulfillExisting bool `json:"can_fulfill_existing"`
			CanRefund          bool `json:"can_refund"`
		} `json:"sales_gate"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &stopped); err != nil {
		t.Fatal(err)
	}
	if !stopped.SalesGate.Stopped || stopped.SalesGate.CanStartNewSale ||
		!stopped.SalesGate.CanFulfillExisting || !stopped.SalesGate.CanRefund {
		t.Fatalf("stopped gate = %+v", stopped.SalesGate)
	}

	// チェックリスト不足では再開できない。全項目で再開できる。
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/ops/sales-resume", tadmin,
		map[string]any{"checklist": []string{"cause_resolved"}}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("resume incomplete = %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodPost, "/v1/admin/ops/sales-resume", tadmin,
		map[string]any{"checklist": []string{
			"cause_resolved", "refunds_reviewed", "fulfillment_reviewed",
			"coaches_notified", "monitoring_checked",
		}})
	if rec.Code != http.StatusOK {
		t.Fatalf("resume %d %s", rec.Code, rec.Body.String())
	}

	var recorded bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM admin_actions WHERE action='ops.sales_resume' AND (after_state->'monitoring'->>'warning_count')::int>0 AND after_state->'monitoring' ? 'pending_refunds_breakdown')`).Scan(&recorded); err != nil || !recorded {
		t.Fatal("監視記録", err)
	}
	// 停止・再開・出力が admin_actions に残る。
	actions := adminActionsFor(t, "sales")
	found := map[string]bool{}
	for _, action := range actions {
		found[action.Action] = true
	}
	if !found["ops.sales_stop"] || !found["ops.sales_resume"] {
		t.Fatalf("sales actions = %+v", actions)
	}
}

// 実際の集計クエリをトランザクション内の小さな表で検証する。
func TestAdminOpsPaymentPriority(t *testing.T) {
	setup(t)
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	exec := func(sql string) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range strings.Fields("commerce_orders commerce_units commerce_unit_transitions coaching_contracts coaching_payments coaching_messages coaching_consultations coaching_consultation_refunds review_requests review_payments captured_payment_refunds inquiries coach_profiles") {
		exec("CREATE TEMP TABLE " + name + " AS SELECT * FROM public." + name + " WITH NO DATA")
	}
	exec(`
ALTER TABLE coaching_consultations ADD PRIMARY KEY (id);
INSERT INTO coaching_contracts(id,fulfillment_version,fulfillment_state,status) SELECT gen_random_uuid(),v,'refund_pending','refunded' FROM generate_series(1,2) v;
INSERT INTO coaching_payments(id,contract_id,status,paid_at,must_refund)
SELECT gen_random_uuid(),id,'paid',now()-d*interval '1 day',d=1 FROM coaching_contracts CROSS JOIN generate_series(1,3) d;
-- 最新の非must支払いは二重払い述語にも一致するが、同じpayment_idは契約精算を正とする。別IDのmustは残す。
INSERT INTO coaching_contracts(id,fulfillment_version,fulfillment_state,status) VALUES(gen_random_uuid(),0,'open','expired');
INSERT INTO coaching_payments(id,contract_id,status,paid_at,must_refund) SELECT gen_random_uuid(),id,'paid',now()-interval '1 day',true FROM coaching_contracts WHERE fulfillment_version=0;
INSERT INTO review_payments(id,status,authorized_at,payer_id) SELECT gen_random_uuid(),'captured',now()-interval '20 days',gen_random_uuid() FROM generate_series(1,3);
-- 同一review payment_idは解放候補より返金記録を優先。
UPDATE review_payments SET amount_yen=2000;
INSERT INTO captured_payment_refunds(id,source,payment_id,status,created_at,amount_yen)
 SELECT gen_random_uuid(),'review',id,'pending',now()-n*interval '1 day'-interval '12 days',1000*n
 FROM (SELECT id,row_number() over() AS n FROM review_payments) x WHERE n<=2;
INSERT INTO review_requests(id,status) VALUES(gen_random_uuid(),'expired');
INSERT INTO review_payments(id,status,request_id,authorized_at)
 SELECT gen_random_uuid(),'authorized',id,now()-interval '2 days' FROM review_requests WHERE status='expired';
INSERT INTO coaching_consultations(id,payment_state,funding,updated_at) VALUES(gen_random_uuid(),'refund_pending','cash',now());
INSERT INTO coaching_consultation_refunds(id,consultation_id,status,created_at) SELECT gen_random_uuid(),id,'failed',now()-d*interval '1 day' FROM coaching_consultations CROSS JOIN generate_series(1,5) d;
-- 同じ consultation_id は追加質問を正とし、再作成前の古い起点を維持。
INSERT INTO captured_payment_refunds(id,source,payment_id,status,created_at)
 SELECT gen_random_uuid(),'consultation',id,'pending',now()-interval '1 day' FROM coaching_consultations;
INSERT INTO commerce_orders(order_id,is_test,paid_at,state) VALUES('usd',false,now(),'in_progress'),('test',true,now(),'in_progress');
INSERT INTO commerce_units(unit_id,order_id,state,updated_at) SELECT i::text,'usd','canceled_before_start',now() FROM generate_series(1,501) i;
INSERT INTO commerce_units(unit_id,order_id,state,updated_at) VALUES('other','usd','unfulfilled_awaiting_refund',now()),('skip','test','canceled_before_start',now());
INSERT INTO commerce_unit_transitions(unit_id,to_state,occurred_at) SELECT 'other','unfulfilled_awaiting_refund',now()-d*interval '1 day' FROM generate_series(15,16) d;
INSERT INTO inquiries(source,created_at,responded_at) VALUES('feedback',now(),null),('contact',now()-interval '3 days',null),('product_request',now(),null),('contact',now(),now());
INSERT INTO review_requests(id,status,coach_id) SELECT gen_random_uuid(),s,gen_random_uuid() FROM unnest(ARRAY['queued','offered','in_review','awaiting_payment']) s;
INSERT INTO review_payments(id,status,request_id,authorized_at)
 SELECT gen_random_uuid(),'authorized',id,now()-d*interval '1 day' FROM review_requests CROSS JOIN generate_series(1,2) d WHERE status='in_review';
INSERT INTO coach_profiles(profile_id,is_test) SELECT coach_id,true FROM review_requests WHERE status='offered';
INSERT INTO commerce_orders(order_id,is_test) SELECT id::text,false FROM review_requests WHERE status='queued';
-- 契約件数: v0はactive/suspendedだけ、v1/v2はfulfillment_state=openかつactive/suspended/endedだけを数える。
INSERT INTO coaching_contracts(id,fulfillment_version,fulfillment_state,status)
SELECT gen_random_uuid(),0,'open',s FROM unnest(ARRAY['active','suspended','ended','refunded','applied','accepted','declined','guardian_declined','cancelled']) s;
INSERT INTO coaching_contracts(id,fulfillment_version,fulfillment_state,status)
SELECT gen_random_uuid(),v,'open','active' FROM generate_series(1,2) v;
INSERT INTO coaching_contracts(id,fulfillment_version,fulfillment_state,status)
SELECT gen_random_uuid(),v,'open',s FROM generate_series(1,2) v CROSS JOIN unnest(ARRAY['suspended','ended','applied','accepted','declined','guardian_declined','expired','cancelled','refunded']) s;
INSERT INTO coaching_contracts(id,fulfillment_version,fulfillment_state,status)
SELECT gen_random_uuid(),v,'settled','ended' FROM generate_series(1,2) v;
`)
	q := db.New(tx)
	c, err := q.OpsCounts(ctx)
	if err != nil || c.Us != 1 || c.JpyReview != 1 || c.Contracts != 8 || c.Awaiting != 2 || c.Oldest != 3 {
		t.Fatal(c, err)
	}
	for _, failed := range []bool{false, true} {
		if failed {
			exec("UPDATE coaching_contracts SET fulfillment_state='refund_failed' WHERE fulfillment_version>0 AND fulfillment_state='refund_pending'")
		}
		rows, err := q.OpsRefunds(ctx)
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]struct {
			count  int64
			manual bool
			oldest int32
			alerts int
		}{
			"support":      {2, failed, 0, 2},
			"plan":         {3, false, 1, 0},
			"review":       {2, false, 14, 1},
			"release":      {3, false, 20, 1},
			"us":           {502, false, 16, 1},
			"consultation": {1, true, 5, 0},
		}
		for _, r := range rows {
			w, ok := want[r.Category]
			var alerts []any
			if !ok || json.Unmarshal(r.Alerts, &alerts) != nil || r.Total != w.count || r.Manual != w.manual || r.Oldest != w.oldest || len(alerts) != w.alerts || r.UnknownStart != (r.Category == "support") {
				t.Fatalf("区分 %s: %+v, want %+v", r.Category, r, w)
			}
			delete(want, r.Category)
		}
		if len(want) > 0 {
			t.Fatal(want)
		}
	}
}

func TestAdminOpsRefundClockMigration(t *testing.T) {
	for _, person := range []bool{false, true} {
		_, _, contract := settlementFixture(t, person, "")
		id := uuid.MustParse(contract)
		ctx := context.Background()
		pool, err := pgxpool.New(ctx, testDSN(t))
		if err != nil {
			t.Fatal(err)
		}
		defer pool.Close()
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		exec := func(sql string) {
			t.Helper()
			if _, err := tx.Exec(ctx, sql); err != nil {
				t.Fatal(err)
			}
		}
		exec("CREATE TEMP TABLE coaching_contracts AS SELECT * FROM public.coaching_contracts")
		for _, dir := range []string{"down", "up", "down", "up"} {
			sql, err := migrations.FS.ReadFile("000334_support_refund_since." + dir + ".sql")
			if err != nil {
				t.Fatal(err)
			}
			exec(string(sql))
		}
		q := db.New(tx)
		ct, err := q.GetCoachingContract(ctx, id)
		if err != nil || ct.SupportRefundPendingSince != nil {
			t.Fatal("既存行", err)
		}
		amount, reason, attempt := int32(1000), "support_unprovided", uuid.New()
		prepare := func() db.CoachingContract {
			t.Helper()
			v, err := q.PrepareSupportRefund(ctx, db.PrepareSupportRefundParams{ID: id, SupportRefundAmountYen: &amount, SupportRefundAttemptID: &attempt, SupportRefundReason: &reason})
			if err != nil || v.SupportRefundPendingSince == nil {
				t.Fatal("初回起点", err)
			}
			return v
		}
		prepare()
		exec("UPDATE coaching_contracts SET support_refund_pending_since=now()-interval '15 days',updated_at=now()")
		if err := q.FailSupportRefund(ctx, id); err != nil {
			t.Fatal(err)
		}
		if time.Since(*prepare().SupportRefundPendingSince) < 14*24*time.Hour {
			t.Fatal("再試行で起点が変化")
		}
		if person {
			err = q.MarkInPersonSettled(ctx, id)
		} else {
			err = q.MarkSupportSettled(ctx, id)
		}
		if err != nil {
			t.Fatal(err)
		}
		ct, err = q.GetCoachingContract(ctx, id)
		if err != nil || ct.SupportRefundPendingSince != nil {
			t.Fatal("精算後", err)
		}
		tx.Rollback(ctx)
	}
}
