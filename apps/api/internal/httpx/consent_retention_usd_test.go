package httpx_test

// #2157: 退会者の文書同意の保存期間の起点（last_transaction_at）に米国（USD）の取引を含める。
// 同意ログ・成年判定の記録も、最後の USD 取引から5年は文書同意と一緒に残る。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

// usdRetentionUser は6年前に同意・成年判定した米国の利用者を用意する。
func usdRetentionUser(t *testing.T, h http.Handler, admin string) (uuid.UUID, string, time.Time) {
	t.Helper()
	uid, tok := demoRequester(t, h, admin)
	consent := time.Now().UTC().AddDate(-6, 0, 0)
	execSQLArgs(t, `DELETE FROM document_consents WHERE user_id=$1`, uid)
	execSQLArgs(t, `INSERT INTO document_consents(user_id,document,version,consented_at) VALUES($1,'terms','test-2157',$2)`, uid, consent)
	execSQLArgs(t, `INSERT INTO consent_logs(user_id,kind,version,consented_at) VALUES($1,'us_terms','test-2157',$2)`, uid, consent)
	execSQLArgs(t, `INSERT INTO age_assessments(user_id,declared_country,declared_state,threshold_age,result,method,terms_version,assessed_at)
		VALUES($1,'US','CA',18,'adult','self_declared_dob','test',$2)`, uid, consent)
	return uid, tok, consent
}

func insertUSDOrder(t *testing.T, uid uuid.UUID, paid time.Time, isTest bool) string {
	t.Helper()
	orderID := uuid.NewString()
	execSQLArgs(t, `INSERT INTO commerce_orders(order_id,user_id,coach_id,product,state,is_test,paid_at,provision_completed_at)
		VALUES($1,$2,gen_random_uuid(),'standard','terminal',$3,$4,$4)`, orderID, uid, isTest, paid)
	t.Cleanup(func() { execSQLArgs(t, `DELETE FROM commerce_orders WHERE order_id=$1`, orderID) })
	return orderID
}

func lastTransaction(t *testing.T, uid uuid.UUID) *time.Time {
	t.Helper()
	var at *time.Time
	queryRowArgs(t, `SELECT last_transaction_at FROM document_consents WHERE user_id=$1 AND version='test-2157'`, []any{uid}, &at)
	return at
}

func retained(t *testing.T, uid uuid.UUID) (docs, logs, ages int) {
	t.Helper()
	return scalar(t, `SELECT count(*) FROM document_consents WHERE user_id=$1`, uid),
		scalar(t, `SELECT count(*) FROM consent_logs WHERE user_id=$1 AND version='test-2157'`, uid),
		scalar(t, `SELECT count(*) FROM age_assessments WHERE user_id=$1`, uid)
}

func near(a *time.Time, b time.Time) bool {
	return a != nil && a.Sub(b) < time.Second && b.Sub(*a) < time.Second
}

func TestWithdrawKeepsConsentsFromLastUSDTransaction(t *testing.T) {
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"resources": []any{}})
	}))
	defer cloud.Close()
	h := setupConfig(t, func(c *config.Config) {
		c.StorageCleanupSecret = "consent-2157"
		c.CloudName = "demo"
		c.CloudAPIKey = "key"
		c.CloudAPISecret = "secret"
		c.CloudAPIBase = cloud.URL
	})
	admin := adminToken(t, h)
	now := time.Now().UTC().Truncate(time.Microsecond)

	// 1. 同意→USD 購入（支払い済み）→退会: 起点は USD 注文の時刻。テスト注文（より新しい）は起点に入らない。
	uid, tok, _ := usdRetentionUser(t, h, admin)
	paid := now.AddDate(-2, 0, 0)
	insertUSDOrder(t, uid, paid, false)
	insertUSDOrder(t, uid, now.AddDate(0, 0, -1), true)
	withdrawAccount(t, h, tok)
	if at := lastTransaction(t, uid); !near(at, paid) {
		t.Fatalf("last_transaction_at %v, want %v", at, paid)
	}
	// 4. 同意から5年を過ぎても、USD 取引から5年未満なら文書同意・同意ログ・成年判定が残る。
	if rec := cleanupRequest(h, "consent-2157"); rec.Code != http.StatusOK {
		t.Fatalf("cleanup %d %s", rec.Code, rec.Body.String())
	}
	if d, l, a := retained(t, uid); d != 1 || l != 1 || a != 1 {
		t.Fatalf("retained docs=%d logs=%d ages=%d, want 1/1/1", d, l, a)
	}
	// 取引から5年を過ぎたら消える。
	execSQLArgs(t, `UPDATE document_consents SET last_transaction_at=$2 WHERE user_id=$1`, uid, now.AddDate(-5, 0, -1))
	if rec := cleanupRequest(h, "consent-2157"); rec.Code != http.StatusOK {
		t.Fatalf("cleanup %d %s", rec.Code, rec.Body.String())
	}
	if d, l, a := retained(t, uid); d != 0 || l != 0 || a != 0 {
		t.Fatalf("after 5 years docs=%d logs=%d ages=%d, want 0/0/0", d, l, a)
	}

	// 2. USD 注文が後で返金された場合は返金時刻が起点になる。
	uid2, tok2, _ := usdRetentionUser(t, h, admin)
	order := insertUSDOrder(t, uid2, now.AddDate(-3, 0, 0), false)
	refunded := now.AddDate(-1, 0, 0)
	execSQLArgs(t, `INSERT INTO order_records
		(order_id, user_id, coach_id, product, contracted_at, declared_country,
		 declared_state, billing_state, currency, price_minor, coupon_minor,
		 tax_minor, charged_minor, payment_id, status, retain_until)
		VALUES ($1, $2, gen_random_uuid(), 'standard', $3, 'US', 'CA', 'CA', 'USD',
		        5000, 0, 0, 5000, $4, 'paid', now()+interval '7 years')`,
		order, uid2, now.AddDate(-3, 0, 0), "pi_2157_"+order)
	execSQLArgs(t, `INSERT INTO order_record_events
		(order_id, kind, occurred_at, currency, amount_minor, ttm_rate_micros, rate_source, jpy_amount, stripe_object_id)
		VALUES ($1, 'refund', $2, 'USD', 5000, 150000000, 'ttm', 750000, $3)`, order, refunded, "re_2157_"+order)
	t.Cleanup(func() { deleteOrderRecordForTest(t, order) })
	withdrawAccount(t, h, tok2)
	if at := lastTransaction(t, uid2); !near(at, refunded) {
		t.Fatalf("last_transaction_at %v, want refund %v", at, refunded)
	}

	// 3. テスト注文だけなら起点は無い（同意から5年のまま）。
	uid3, tok3, _ := usdRetentionUser(t, h, admin)
	insertUSDOrder(t, uid3, now.AddDate(0, 0, -1), true)
	withdrawAccount(t, h, tok3)
	if at := lastTransaction(t, uid3); at != nil {
		t.Fatalf("test order counted: %v", at)
	}
}
