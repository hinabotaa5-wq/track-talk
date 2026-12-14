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

// Issue #1754（A26）: 月次集計・CSV・証拠欠落・照合・保持ガード。
// 他テストと混ざらないよう集計期間は 2020-01 を使う。
func TestAdminAccountingSummaryAndReconcile(t *testing.T) {
	h := setup(t)
	_, tadmin := auditAdmin(t, h)
	user := uuid.New()
	tuser := token(t, user)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tuser, nil); rec.Code != http.StatusOK {
		t.Fatalf("user me %d", rec.Code)
	}
	for _, path := range []string{
		"/v1/admin/accounting/summary?period=2020-01",
		"/v1/admin/accounting/summary/export?period=2020-01",
		"/v1/admin/accounting/evidence-missing?period=2020-01",
		"/v1/admin/accounting/reconciliations",
	} {
		if rec := doJSON(t, h, http.MethodGet, path, tuser, nil); rec.Code != http.StatusForbidden {
			t.Fatalf("non-admin %s = %d", path, rec.Code)
		}
	}
	if rec := doJSON(t, h, http.MethodGet,
		"/v1/admin/accounting/summary?period=2020-13", tadmin, nil); rec.Code == http.StatusOK {
		t.Fatalf("invalid period must fail: %d", rec.Code)
	}

	orderID := "acct-test-order-" + uuid.NewString()
	coach := uuid.New()
	contracted := time.Date(2020, 1, 10, 12, 0, 0, 0, time.FixedZone("JST", 9*60*60))
	execSQLArgs(t, `INSERT INTO order_records
		(order_id, user_id, coach_id, product, contracted_at, declared_country,
		 declared_state, billing_state, currency, price_minor, coupon_minor,
		 tax_minor, charged_minor, coupon_id, payment_id, status, retain_until)
		VALUES ($1, $2, $3, 'standard', $4, 'US', 'CA', 'CA', 'USD',
		        10000, 1000, 720, 9720, 'acct-coupon', $5, 'paid', '2033-01-01')`,
		orderID, user, coach, contracted, "pi_acct_"+uuid.NewString())
	execSQLArgs(t, `INSERT INTO order_record_units
		(order_id, unit_index, weight, allocation_minor, status, recognized_at)
		VALUES ($1, 0, 1, 9000, 'delivered', $2)`, orderID, contracted)
	execSQLArgs(t, `INSERT INTO order_record_events
		(order_id, kind, occurred_at, currency, amount_minor, ttm_rate_micros,
		 rate_source, jpy_amount, stripe_object_id)
		VALUES ($1, 'payment', $2, 'USD', 9720, 150000000, 'ttm', 1458000, $3),
		       ($1, 'delivery', $2, 'USD', 9000, 150000000, 'ttm', 1350000, NULL)`,
		orderID, contracted, "pi_acct_pay_"+orderID)
	t.Cleanup(func() { deleteOrderRecordForTest(t, orderID) })

	// 保持ガード: retain_until 到来前の削除と短縮は DB で止まる。
	pool, err := pgxpool.New(context.Background(), testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(context.Background(),
		`DELETE FROM order_records WHERE order_id=$1`, orderID); err == nil {
		t.Fatal("delete before retain_until must be blocked")
	}
	if _, err := pool.Exec(context.Background(),
		`UPDATE order_records SET retain_until='2020-01-01' WHERE order_id=$1`,
		orderID); err == nil {
		t.Fatal("shortening retain_until must be blocked")
	}
	if _, err := pool.Exec(context.Background(),
		`DELETE FROM order_record_events WHERE order_id=$1`, orderID); err == nil {
		t.Fatal("child delete before retain_until must be blocked")
	}

	rec := doJSON(t, h, http.MethodGet,
		"/v1/admin/accounting/summary?period=2020-01", tadmin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("summary %d %s", rec.Code, rec.Body.String())
	}
	var summary struct {
		Period        string `json:"period"`
		DeferredBasis string `json:"deferred_basis"`
		Currencies    []struct {
			Currency     string `json:"currency"`
			OrderCount   int64  `json:"order_count"`
			ChargedMinor int64  `json:"charged_minor"`
			Deferred     struct {
				IncreaseMinor   int64 `json:"increase_minor"`
				RecognizedMinor int64 `json:"recognized_minor"`
				ClosingMinor    int64 `json:"closing_minor"`
			} `json:"deferred"`
			SalesNetMinor int64 `json:"sales_net_minor"`
		} `json:"currencies"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &summary); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, cs := range summary.Currencies {
		if cs.Currency == "USD" && cs.OrderCount >= 1 {
			found = true
			if cs.Deferred.IncreaseMinor < 9000 || cs.Deferred.RecognizedMinor < 9000 {
				t.Fatalf("deferred = %+v", cs.Deferred)
			}
		}
	}
	if !found || !strings.Contains(summary.DeferredBasis, "P-C") {
		t.Fatalf("summary = %s", rec.Body.String())
	}

	// CSV に個人情報（注文ID・決済ID・ユーザーID）が含まれない。
	rec = doJSON(t, h, http.MethodGet,
		"/v1/admin/accounting/summary/export?period=2020-01", tadmin, nil)
	if rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), "period,section,currency,item") ||
		strings.Contains(rec.Body.String(), orderID) ||
		strings.Contains(rec.Body.String(), "pi_acct_") ||
		strings.Contains(rec.Body.String(), user.String()) {
		t.Fatalf("csv %d %s", rec.Code, rec.Body.String())
	}

	// 証拠欠落: 同意ログとスクリーニングが無い注文が出る。
	rec = doJSON(t, h, http.MethodGet,
		"/v1/admin/accounting/evidence-missing?period=2020-01", tadmin, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), orderID) ||
		!strings.Contains(rec.Body.String(), "consent_log") ||
		!strings.Contains(rec.Body.String(), "undetermined") {
		t.Fatalf("evidence %d %s", rec.Code, rec.Body.String())
	}

	// 照合: 一致1件＋記録漏れ1件。実行記録が残る。
	rec = doJSON(t, h, http.MethodPost,
		"/v1/admin/accounting/reconcile?period=2020-01", tadmin,
		map[string]any{"lines": []map[string]any{
			{"object_id": "pi_acct_pay_" + orderID, "kind": "payment",
				"currency": "USD", "amount_minor": 9720},
			{"object_id": "pi_acct_missing", "kind": "payment",
				"currency": "USD", "amount_minor": 100},
		}})
	if rec.Code != http.StatusOK {
		t.Fatalf("reconcile %d %s", rec.Code, rec.Body.String())
	}
	var recon struct {
		RunID  int64 `json:"run_id"`
		Result struct {
			MatchedCount int `json:"matched_count"`
			Diffs        []struct {
				Category string `json:"category"`
				ObjectID string `json:"object_id"`
			} `json:"diffs"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &recon); err != nil {
		t.Fatal(err)
	}
	if recon.RunID == 0 || recon.Result.MatchedCount != 1 ||
		len(recon.Result.Diffs) != 1 ||
		recon.Result.Diffs[0].Category != "missing_in_ledger" {
		t.Fatalf("recon = %+v", recon)
	}
	rec = doJSON(t, h, http.MethodGet,
		"/v1/admin/accounting/reconciliations", tadmin, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "2020-01") {
		t.Fatalf("runs %d %s", rec.Code, rec.Body.String())
	}

	// 出力・照合操作が admin_actions に残る。
	var actions int
	queryRowArgs(t, `SELECT count(*) FROM admin_actions
		WHERE action LIKE 'accounting.%' AND target_id='2020-01'`,
		nil, &actions)
	if actions < 4 {
		t.Fatalf("accounting admin_actions = %d, want >= 4", actions)
	}
}
