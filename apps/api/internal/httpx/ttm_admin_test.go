package httpx_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// Issue #1754 §5-2: TTM 手動取込・一覧・CSV出力・未記録イベント再記録。
// 休日は直近公表日値を使い、適用公表日がイベントに残ること、
// 異なる値の再取込は上書きせず止まること、非管理者は触れないこと。
func TestAdminTTMImportAndBackfill(t *testing.T) {
	h := setup(t)
	_, tadmin := auditAdmin(t, h)
	user := uuid.New()
	tuser := token(t, user)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tuser, nil); rec.Code != http.StatusOK {
		t.Fatalf("user me %d", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodGet, "/v1/admin/ttm-rates", tuser, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin list = %d", rec.Code)
	}

	// 計上日は取込公表日の3日後（休日想定）。直近公表日値が適用される。
	published := time.Now().In(time.FixedZone("JST", 9*60*60)).AddDate(0, 0, -3)
	contracted := published.AddDate(0, 0, 3)
	orderID := "ttm-test-order-" + uuid.NewString()
	coach := uuid.New()
	execSQLArgs(t, `INSERT INTO order_records
		(order_id, user_id, coach_id, product, contracted_at, declared_country,
		 declared_state, currency, price_minor, charged_minor, payment_id,
		 checkout_id, status, retain_until)
		VALUES ($1, $2, $3, 'standard', $4, 'US', 'CA', 'USD', 5000, 5000,
		        $5, 'cs_ttm_test', 'paid', '2033-01-01')`,
		orderID, user, coach, contracted, "pi_ttm_"+uuid.NewString())
	execSQLArgs(t, `INSERT INTO order_record_units
		(order_id, unit_index, weight, allocation_minor, status, recognized_at)
		VALUES ($1, 0, 1, 5000, 'delivered', $2)`, orderID, contracted)
	t.Cleanup(func() {
		execSQLArgs(t, `DELETE FROM order_records WHERE order_id=$1`, orderID)
		execSQLArgs(t, `DELETE FROM ttm_rates WHERE currency='USD' AND published_on=$1::date`,
			published.Format("2006-01-02"))
	})

	csvBody := "currency,published_on,rate\nUSD," + published.Format("2006-01-02") + ",150.25\n"
	importCSV := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/v1/admin/ttm-rates/import",
			strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tadmin)
		req.Header.Set("Content-Type", "text/csv")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := importCSV(csvBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("import %d %s", rec.Code, rec.Body.String())
	}
	// 同値の再取込は冪等、異なる値は上書きせず 409。
	if rec := importCSV(csvBody); rec.Code != http.StatusOK {
		t.Fatalf("reimport same %d %s", rec.Code, rec.Body.String())
	}
	conflict := "currency,published_on,rate\nUSD," + published.Format("2006-01-02") + ",151\n"
	if rec := importCSV(conflict); rec.Code != http.StatusConflict {
		t.Fatalf("reimport conflict = %d %s", rec.Code, rec.Body.String())
	}

	// 再記録: payment + delivery が TTM 換算と公表日つきで残る。
	rec = doJSON(t, h, http.MethodPost, "/v1/admin/ttm-rates/backfill", tadmin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("backfill %d %s", rec.Code, rec.Body.String())
	}
	var backfill struct {
		Recorded     int `json:"recorded"`
		StillMissing int `json:"still_missing"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &backfill); err != nil {
		t.Fatal(err)
	}
	if backfill.Recorded < 2 {
		t.Fatalf("backfill = %+v", backfill)
	}
	var jpy int64
	var publishedOn time.Time
	queryRowArgs(t, `SELECT jpy_amount, ttm_published_on FROM order_record_events
		WHERE order_id=$1 AND kind='payment'`, []any{orderID}, &jpy, &publishedOn)
	// $50.00 × 150.25 = 7512.5 → 7513（四捨五入）。
	if jpy != 7513 {
		t.Fatalf("jpy_amount = %d, want 7513", jpy)
	}
	if publishedOn.Format("2006-01-02") != published.Format("2006-01-02") {
		t.Fatalf("ttm_published_on = %s, want %s",
			publishedOn.Format("2006-01-02"), published.Format("2006-01-02"))
	}
	// 再実行しても二重記録にならない。
	rec = doJSON(t, h, http.MethodPost, "/v1/admin/ttm-rates/backfill", tadmin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("backfill again %d %s", rec.Code, rec.Body.String())
	}
	var events int
	queryRowArgs(t, `SELECT count(*) FROM order_record_events WHERE order_id=$1`,
		[]any{orderID}, &events)
	if events != 2 {
		t.Fatalf("events = %d, want 2", events)
	}

	// 一覧と CSV 出力に個人情報（payment_id 等）が含まれない。
	rec = doJSON(t, h, http.MethodGet, "/v1/admin/ttm-rates", tadmin, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "150.25") {
		t.Fatalf("list %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodGet, "/v1/admin/ttm-rates/export", tadmin, nil)
	if rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), "currency,published_on,rate,source") ||
		strings.Contains(rec.Body.String(), "pi_ttm_") {
		t.Fatalf("export %d %s", rec.Code, rec.Body.String())
	}
}
