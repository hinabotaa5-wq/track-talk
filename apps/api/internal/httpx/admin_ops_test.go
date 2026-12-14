package httpx_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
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
		INSERT INTO commerce_orders (order_id, user_id, coach_id, product, state, is_test)
		VALUES ($1, $2, $3, 'standard', 'in_progress', false)`,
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
