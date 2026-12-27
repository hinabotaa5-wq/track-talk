package httpx_test

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/internal/httpx"
	"github.com/hinata/track-talk/apps/api/internal/salestax"
	"github.com/hinata/track-talk/apps/api/internal/stripe"
)

const (
	testWebhookSecret        = "whsec_test"
	testConnectWebhookSecret = "whsec_connect_test"
)

// fakeStripe は、Stripe の代わりに支払い画面と返金を受け付けるサーバー。
type fakeStripe struct {
	t             *testing.T
	transferDelay time.Duration
	serverConfig  config.Config
	mu            sync.Mutex
	sessions      []url.Values
	// 支払い画面の作成ごとに届いた Stripe-Version（sessions と同じ並び）。
	sessionVersions []string
	refunds         []url.Values
	// refunds と同じ並びの返金 ID。実 Stripe と同じく全体で一意にする。
	// テストごとに re_1 から振り直すと、共有 DB に残った前テストの
	// usd_reward_events（event_key='refund:re_1'）と衝突し、後続テストの
	// 返金記録が黙って捨てられる（#2531 の CI 失敗）。
	refundIDs []string
	// Dashboard で作られた想定の返金 ID（refundID の範囲外で返す、fake ごとに固定）。
	dashboardRefundID  string
	refundResultStatus string
	// true なら、実際の Stripe と同じく返金の状態を作った時点の値で固定し、冪等キーの再送と一覧でもその状態を返す
	// （差分監査 M-2 の確かめ。既定の false は従来どおり、そのときの refundResultStatus を返す）。
	refundKeepStatus bool
	refundStatuses   map[string]string
	refundCreated    int64
	// 仮押さえの確定・取り消しを受けた PaymentIntent。
	captured []string
	canceled []string
	// Connect: 作ったアカウント、受け取りの準備ができたアカウント、送金。
	accounts  []url.Values
	enabled   map[string]bool
	transfers []url.Values
	// 送金を断らせるときの数。
	failTransfers int
	// 仮押さえの取り消しを一時的に断らせるときの数（#2345、Webhook で取り消せなかった分を tick が拾うことの確かめ）。
	failCancels int
	// 仮押さえの確定（capture）を断らせるときの数（B-3、返却後の capture 失敗の確かめ）。
	failCaptures int
	// 支払い画面（Checkout Session）の作成を断らせるときの数（#2153）。
	failSessions     int
	failAccountReads bool
	// 米国購入の Checkout 用に作った Customer（本体 #2248）。Idempotency-Key ごとに1つだけ作り、同じキーなら同じ ID を返す。
	customers     []url.Values
	customerKeys  map[string]string
	failCustomers int
	customerCalls int
	accountReads  int
	// 返金に答えるまで待つ時間（同時に送ったときの確かめに使う）。
	refundDelay     time.Duration
	refundRequests  int
	onRefundRequest func(method string)
	hideRefunds     bool
	// 返金の Idempotency-Key ごとの中身。Stripe と同じく、同じキーなら前の返金を返し、中身が違えば断る。
	refundKeys map[string]url.Values
	// Idempotency-Key ごとに最初に返した返金 ID（再送では同じ ID を返す）。
	refundKeyIDs map[string]string
	// 支払い画面（Checkout Session）を読んだときに返す中身。入っていなければ支払い中（open）として答える。
	checkoutStates map[string]map[string]any
	// PaymentIntent ごとの決済額。Stripe と同じく、1つの決済への返金の累計がこの額を超える返金は断る（本体 #572）。
	// 入っていないチケットの決済（pi_ticket_…）は6枚つづりの5,000円として扱う（本体 #983）。
	chargeAmounts map[string]int
	// 失敗・取り消しとして答えた返金（refunds の位置）。決済額の判定の累計に入れない。
	failedRefunds map[int]bool
	// 日次照合の返金一覧（payment_intent を付けない GET /v1/refunds）に返す返金。Dashboard だけで作られた返金の代わり（本体 #1097）。
	listedRefunds []map[string]any
	// 日次照合の返金一覧を読んだときの条件（照合の幅の確かめに使う）。
	refundListQueries []url.Values
	// PaymentIntent を読んだときに返す仮押さえの期限（latest_charge の capture_before、Unix 秒）と、
	// 状態の上書き（Stripe 側で仮押さえが失効したことの代わり。本体 B-1）。
	captureBefore map[string]int64
	intentStatus  map[string]string
}

// setIntent は、PaymentIntent を読んだときの状態・仮押さえの期限を決める（本体 B-1）。空・0 なら変えない。
func (f *fakeStripe) setIntent(id, status string, captureBefore int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.captureBefore == nil {
		f.captureBefore = map[string]int64{}
		f.intentStatus = map[string]string{}
	}
	if status != "" {
		f.intentStatus[id] = status
	}
	if captureBefore != 0 {
		f.captureBefore[id] = captureBefore
	}
}

// chargeCap は、その PaymentIntent に返金できる累計の上限（分からなければ 0＝上限を見ない）。
func (f *fakeStripe) chargeCap(intent string) int {
	if v, ok := f.chargeAmounts[intent]; ok {
		return v
	}
	if strings.HasPrefix(intent, "pi_ticket_") {
		return 5000
	}
	return 0
}

// setCheckoutState は、支払い画面を読んだときに返す中身を決める（戻り画面での確認のテストに使う）。
func (f *fakeStripe) setCheckoutState(id string, state map[string]any) {
	state["id"] = id
	fillSessionFields(f.t, state)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.checkoutStates == nil {
		f.checkoutStates = map[string]map[string]any{}
	}
	state["id"] = id
	f.checkoutStates[id] = state
}

func (f *fakeStripe) transferList() []url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]url.Values(nil), f.transfers...)
}

func (f *fakeStripe) enable(account string) {
	f.setEnabled(account, true)
}

func (f *fakeStripe) setEnabled(account string, enabled bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.enabled[account] = enabled
}

func (f *fakeStripe) failNextTransfers(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failTransfers = n
}

func (f *fakeStripe) calls() (captured, canceled []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.captured...), append([]string(nil), f.canceled...)
}

func (f *fakeStripe) lastSession() url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sessions[len(f.sessions)-1]
}

func (f *fakeStripe) refundList() []url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]url.Values(nil), f.refunds...)
}

// refundID は i 番目に作った返金の ID を返す。
// まだ作っていない場合は、Dashboard で作られた返金の ID として一意な値を返す。
func (f *fakeStripe) refundID(i int) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if i < len(f.refundIDs) {
		return f.refundIDs[i]
	}
	if f.dashboardRefundID == "" {
		f.dashboardRefundID = "re_dashboard_" + uuid.NewString()
	}
	return f.dashboardRefundID
}

func setupStripe(t *testing.T) (http.Handler, *fakeStripe) {
	t.Helper()
	return setupStripeConfig(t, nil)
}

func setupStripeConfig(t *testing.T, mutate func(*config.Config)) (http.Handler, *fakeStripe) {
	t.Helper()
	return setupStripeConfigWithSalesTax(t, mutate, nil)
}

func setupStripeConfigWithSalesTax(t *testing.T, mutate func(*config.Config), rates salestax.RateProvider) (http.Handler, *fakeStripe) {
	t.Helper()
	return setupStripeConfigWithProviders(t, mutate, rates, nil)
}

func setupStripeConfigWithProviders(t *testing.T, mutate func(*config.Config), rates salestax.RateProvider, ttm httpx.TTMRateProvider) (http.Handler, *fakeStripe) {
	t.Helper()
	f := &fakeStripe{enabled: map[string]bool{}, t: t}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, _, _ := r.BasicAuth(); user != "sk_test_x" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = r.ParseForm()
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.URL.Path == "/v1/refunds" {
			f.refundRequests++
			if f.onRefundRequest != nil {
				f.onRefundRequest(r.Method)
			}
		}
		refundStatus := "succeeded"
		if f.refundResultStatus != "" {
			refundStatus = f.refundResultStatus
		}
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/payment_intents/"):
			// テストでは、pi_card で始まるものを仮押さえ済み、それ以外を確定済みとして答える。
			// pi_nonjp で始まるものは米国発行、pi_unknown で始まるものは発行国不明として答える（本体 #796）。
			// pi_failread で始まるものは読み取り失敗として答える（継続プランの契約決済の発行国確認の再送の確かめに使う）。
			id := strings.TrimPrefix(r.URL.Path, "/v1/payment_intents/")
			if strings.HasPrefix(id, "pi_failread") {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"type": "invalid_request_error", "message": "cannot read"}})
				return
			}
			status := "succeeded"
			// pi_gone で始まるものは、Stripe 側で既に取り消し・失効した仮押さえとして答える（#2345）。
			if strings.HasPrefix(id, "pi_gone") {
				status = "canceled"
			}
			if strings.HasPrefix(id, "pi_card") || strings.HasPrefix(id, "pi_nonjp") || strings.HasPrefix(id, "pi_unknown") || strings.HasPrefix(id, "pi_gb") {
				status = "requires_capture"
			}
			if v, ok := f.intentStatus[id]; ok {
				status = v
			}
			resp := map[string]any{"id": id, "status": status}
			if v, ok := f.captureBefore[id]; ok && r.URL.Query().Get("expand[]") == "latest_charge" {
				resp["latest_charge"] = map[string]any{"id": "ch_" + id, "payment_method_details": map[string]any{"card": map[string]any{"capture_before": v}}}
			}
			switch {
			case strings.HasPrefix(id, "pi_nonjp"):
				resp["payment_method"] = map[string]any{"id": "pm_test_nonjp", "card": map[string]any{"country": "US"}}
			case strings.HasPrefix(id, "pi_gb"):
				resp["payment_method"] = map[string]any{"id": "pm_test_gb", "card": map[string]any{"country": "GB"}}
			case strings.HasPrefix(id, "pi_unknown"):
				// 発行国不明（payment_method は未展開の ID のまま）。
				resp["payment_method"] = "pm_test_unknown"
			default:
				resp["payment_method"] = map[string]any{"id": "pm_test_jp", "card": map[string]any{"country": "JP"}}
			}
			_ = json.NewEncoder(w).Encode(resp)
		case strings.HasSuffix(r.URL.Path, "/capture"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/payment_intents/"), "/capture")
			if f.failCaptures > 0 {
				f.failCaptures--
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"type": "invalid_request_error", "message": "synthetic capture failure"}})
				return
			}
			f.captured = append(f.captured, id)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "status": "succeeded"})
		case strings.HasSuffix(r.URL.Path, "/cancel"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/payment_intents/"), "/cancel")
			// pi_fail で始まるものは、Stripe が断り続ける仮押さえとして扱う。
			// pi_gone で始まるものは、Stripe 側で既に取り消し済みなので断られる（#2345）。
			if strings.HasPrefix(id, "pi_fail") || strings.HasPrefix(id, "pi_gone") {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"type": "invalid_request_error", "message": "cannot cancel"}})
				return
			}
			if f.failCancels > 0 {
				f.failCancels--
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"type": "invalid_request_error", "message": "synthetic cancel failure"}})
				return
			}
			f.canceled = append(f.canceled, id)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "status": "canceled"})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/checkout/sessions/"):
			id := strings.TrimPrefix(r.URL.Path, "/v1/checkout/sessions/")
			state, ok := f.checkoutStates[id]
			if !ok {
				state = map[string]any{"id": id, "status": "open", "payment_status": "unpaid"}
			}
			_ = json.NewEncoder(w).Encode(state)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/expire") && strings.HasPrefix(r.URL.Path, "/v1/checkout/sessions/"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/checkout/sessions/"), "/expire")
			state := f.checkoutStates[id]
			if state == nil || state["status"] != "open" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			state["status"] = "expired"
			_ = json.NewEncoder(w).Encode(state)
		case r.URL.Path == "/v1/checkout/sessions":
			if f.failSessions > 0 {
				f.failSessions--
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"type": "api_error", "message": "synthetic failure"}})
				return
			}
			f.sessions = append(f.sessions, r.PostForm)
			f.sessionVersions = append(f.sessionVersions, r.Header.Get("Stripe-Version"))
			n := len(f.sessions)
			ref := r.PostForm.Get("client_reference_id")
			id := fmt.Sprintf("cs_test_%d_%s", n, ref)
			session := map[string]any{
				"id": id, "url": fmt.Sprintf("https://checkout.stripe.test/%d", n),
				"expires_at": json.Number(r.PostForm.Get("expires_at")),
			}
			if r.PostForm.Get("metadata[kind]") == "commerce_us" {
				session["status"] = "open"
				session["currency"] = r.PostForm.Get("line_items[0][price_data][currency]")
				session["amount_total"] = json.Number(r.PostForm.Get("line_items[0][price_data][unit_amount]"))
				session["client_reference_id"] = ref
				session["metadata"] = map[string]string{"kind": "commerce_us", "order_id": r.PostForm.Get("metadata[order_id]")}
				if f.checkoutStates == nil {
					f.checkoutStates = map[string]map[string]any{}
				}
				f.checkoutStates[id] = session
			}
			_ = json.NewEncoder(w).Encode(session)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/customers":
			f.customerCalls++
			if f.failCustomers > 0 {
				f.failCustomers--
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"type": "api_error", "message": "synthetic failure"}})
				return
			}
			if f.customerKeys == nil {
				f.customerKeys = map[string]string{}
			}
			key := r.Header.Get("Idempotency-Key")
			id, ok := f.customerKeys[key]
			if !ok || key == "" {
				f.customers = append(f.customers, r.PostForm)
				id = fmt.Sprintf("cus_test_%d", len(f.customers))
				f.customerKeys[key] = id
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": id})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/accounts":
			f.accounts = append(f.accounts, r.PostForm)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "acct_" + r.PostForm.Get("metadata[profile_id]")})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/accounts/"):
			f.accountReads++
			if f.failAccountReads {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			id := strings.TrimPrefix(r.URL.Path, "/v1/accounts/")
			_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "payouts_enabled": f.enabled[id], "details_submitted": f.enabled[id]})
		case r.URL.Path == "/v1/account_links":
			_ = json.NewEncoder(w).Encode(map[string]any{"url": "https://connect.stripe.test/" + r.PostForm.Get("account")})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/transfers":
			var data []map[string]any
			for i, tr := range f.transfers {
				if tr.Get("transfer_group") == r.URL.Query().Get("transfer_group") {
					data = append(data, map[string]any{"id": fmt.Sprintf("tr_%d", i+1), "amount": json.Number(tr.Get("amount"))})
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
		case r.URL.Path == "/v1/transfers":
			time.Sleep(f.transferDelay)
			if f.failTransfers > 0 {
				f.failTransfers--
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"type": "invalid_request_error", "code": "balance_insufficient", "message": "insufficient funds"}})
				return
			}
			f.transfers = append(f.transfers, r.PostForm)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": fmt.Sprintf("tr_%d", len(f.transfers)), "amount": json.Number(r.PostForm.Get("amount"))})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/refunds" && r.URL.Query().Get("payment_intent") == "":
			f.refundListQueries = append(f.refundListQueries, r.URL.Query())
			_ = json.NewEncoder(w).Encode(map[string]any{"data": append([]map[string]any{}, f.listedRefunds...), "has_more": false})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/refunds":
			if f.hideRefunds {
				_, _ = w.Write([]byte(`{"data":[],"has_more":false}`))
				return
			}
			refunds := []map[string]any{}
			for i, form := range f.refunds {
				if form.Get("payment_intent") == r.URL.Query().Get("payment_intent") {
					refundStatus := refundStatus
					if f.refundKeepStatus {
						refundStatus = f.refundStatuses[f.refundIDs[i]]
					}
					if refundStatus == "failed" || refundStatus == "canceled" {
						if f.failedRefunds == nil {
							f.failedRefunds = map[int]bool{}
						}
						f.failedRefunds[i] = true
					}
					refunds = append(refunds, map[string]any{"created": f.refundCreated, "id": f.refundIDs[i], "amount": json.Number(form.Get("amount")), "status": refundStatus, "metadata": map[string]string{"ticket_refund_id": form.Get("metadata[ticket_refund_id]")}})
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": refunds, "has_more": false})
		case r.URL.Path == "/v1/refunds":
			time.Sleep(f.refundDelay)
			if key := r.Header.Get("Idempotency-Key"); key != "" {
				if f.refundKeys == nil {
					f.refundKeys = map[string]url.Values{}
				}
				if prev, ok := f.refundKeys[key]; ok {
					if prev.Encode() != r.PostForm.Encode() {
						w.WriteHeader(http.StatusBadRequest)
						_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"type": "idempotency_error", "message": "Keys for idempotent requests can only be used with the same parameters"}})
						return
					}
					replayStatus := refundStatus
					if f.refundKeepStatus {
						replayStatus = f.refundStatuses[f.refundKeyIDs[key]]
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"id": f.refundKeyIDs[key], "status": replayStatus, "amount": json.Number(r.PostForm.Get("amount"))})
					return
				}
				f.refundKeys[key] = r.PostForm
			}
			if limit := f.chargeCap(r.PostForm.Get("payment_intent")); limit > 0 {
				total, _ := strconv.Atoi(r.PostForm.Get("amount"))
				for i, prev := range f.refunds {
					if !f.failedRefunds[i] && prev.Get("payment_intent") == r.PostForm.Get("payment_intent") {
						n, _ := strconv.Atoi(prev.Get("amount"))
						total += n
					}
				}
				if total > limit {
					// 実際の Stripe と同じく、決済額を超える返金は断る。
					w.WriteHeader(http.StatusBadRequest)
					_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"type": "invalid_request_error", "code": "amount_too_large", "param": "amount",
						"message": fmt.Sprintf("Refund amount (¥%s) is greater than unrefunded amount on charge", r.PostForm.Get("amount"))}})
					return
				}
			}
			f.refunds = append(f.refunds, r.PostForm)
			refundID := "re_" + uuid.NewString()
			f.refundIDs = append(f.refundIDs, refundID)
			if f.refundStatuses == nil {
				f.refundStatuses = map[string]string{}
			}
			f.refundStatuses[refundID] = refundStatus
			if key := r.Header.Get("Idempotency-Key"); key != "" {
				if f.refundKeyIDs == nil {
					f.refundKeyIDs = map[string]string{}
				}
				f.refundKeyIDs[key] = refundID
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": refundID, "status": refundStatus, "amount": json.Number(r.PostForm.Get("amount"))})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	h := setupConfigWithProviders(t, func(cfg *config.Config) {
		cfg.StripeSecretKey = "sk_test_x"
		cfg.StripeWebhookSecret = testWebhookSecret
		cfg.StripeConnectWebhookSecret = testConnectWebhookSecret
		cfg.StripeAPIBase = srv.URL
		cfg.WebBaseURL = "https://web.test"
		cfg.CoachingTickSecret = "tick-secret"
		if mutate != nil {
			mutate(cfg)
		}
		f.serverConfig = *cfg
	}, rates, ttm)
	return h, f
}

// sessionIDFor は、払う人が開いた支払い画面の ID を DB から読む。
func sessionIDFor(t *testing.T, contractID string) string {
	t.Helper()
	var id string
	queryRowArgs(t, `SELECT checkout_session_id FROM coaching_payments WHERE contract_id = $1 ORDER BY created_at DESC LIMIT 1`, []any{contractID}, &id)
	return id
}

func stripeWebhook(t *testing.T, h http.Handler, secret, typ string, object map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	return stripeWebhookAt(t, h, "/webhooks/stripe", secret, typ, object)
}

// fillSessionFields は、完了通知に金額・通貨・参照が欠けているときに、実際の Stripe の通知と同じく
// 支払いの行の値を入れる（完了処理は金額・通貨・参照を照合する）。テストが自分で指定した値は変えない。
func fillSessionFields(t *testing.T, object map[string]any) {
	t.Helper()
	id, _ := object["id"].(string)
	if id == "" {
		return
	}
	raw, _ := json.Marshal(object["metadata"])
	var md map[string]string
	_ = json.Unmarshal(raw, &md)
	var tables []string
	switch md["kind"] {
	case "commerce_us":
		// 実際の Stripe の通知と同じく、Checkout が集めた請求先住所（国・州）を入れる（本体 #1988）。
		// テストが customer_details を指定したときは変えない。
		if _, ok := object["customer_details"]; ok {
			return
		}
		pool, err := pgxpool.New(context.Background(), testDSN(t))
		if err != nil {
			t.Fatal(err)
		}
		defer pool.Close()
		var state string
		if err := pool.QueryRow(context.Background(), `SELECT declared_state FROM commerce_us_checkouts WHERE order_id=$1`, md["order_id"]).Scan(&state); err == nil {
			object["customer_details"] = map[string]any{"address": map[string]any{"country": "US", "state": state}}
		}
		return
	case "review":
		tables = []string{"review_payments"}
	case "personal":
		tables = []string{"coaching_payments"}
	case "":
		tables = []string{"coaching_payments", "review_payments"}
	default:
		return
	}
	var amount int
	var payID string
	pool, err := pgxpool.New(context.Background(), testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	found := false
	for _, table := range tables {
		if err := pool.QueryRow(context.Background(), `SELECT amount_yen, id::text FROM `+table+` WHERE checkout_session_id=$1`, id).Scan(&amount, &payID); err == nil {
			found = true
			break
		}
	}
	if !found {
		return
	}
	if _, ok := object["amount_total"]; !ok {
		object["amount_total"] = amount
	}
	if _, ok := object["currency"]; !ok {
		object["currency"] = "jpy"
	}
	if _, ok := object["client_reference_id"]; !ok {
		object["client_reference_id"] = payID
	}
}

func stripeWebhookAt(t *testing.T, h http.Handler, path, secret, typ string, object map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	fillSessionFields(t, object)
	payload, _ := json.Marshal(map[string]any{"id": "evt_" + fmt.Sprint(time.Now().UnixNano()), "type": typ, "data": map[string]any{"object": object}})
	ts := time.Now().Unix()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(payload)))
	req.Header.Set("Stripe-Signature", fmt.Sprintf("t=%d,v1=%s", ts, hex.EncodeToString(stripe.Sign(payload, secret, ts))))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func paidSession(t *testing.T, h http.Handler, session, intent string, amount int) {
	t.Helper()
	rec := stripeWebhook(t, h, testWebhookSecret, "checkout.session.completed", map[string]any{
		"id": session, "payment_status": "paid", "payment_intent": intent, "amount_total": amount,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("webhook %d %s", rec.Code, rec.Body.String())
	}
}

// adultAccepted は、大人の利用者が申し込み、コーチが承諾して支払い待ちになったところまで進める。
func adultAccepted(t *testing.T, h http.Handler) (tu, tc, id string) {
	t.Helper()
	_, tc, planID := planCoach(t, h, 3)
	_, tu = demoUser(t, h, time.Date(1995, 4, 1, 0, 0, 0, 0, time.UTC))
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/contracts", tu, contractBody(planID))
	if rec.Code != http.StatusCreated {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	id = decodeContract(t, rec.Body.Bytes()).ID
	rec = doJSON(t, h, http.MethodPost, "/v1/coach/contracts/"+id+"/accept", tc, map[string]any{"agree_report": true, "agree_detection": true})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"payment_required":true`) {
		t.Fatalf("accept %d %s", rec.Code, rec.Body.String())
	}
	if ct := decodeContract(t, rec.Body.Bytes()); ct.Status != "accepted" || ct.StartsAt != nil {
		t.Fatalf("accepted %+v", ct)
	}
	return tu, tc, id
}

func checkout(t *testing.T, h http.Handler, tok, id string) string {
	t.Helper()
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/contracts/"+id+"/checkout", tok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("checkout %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		URL string `json:"checkout_url"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out.URL
}

func contractStatus(t *testing.T, id string) string {
	t.Helper()
	var status string
	queryRowArgs(t, `SELECT status FROM coaching_contracts WHERE id = $1`, []any{id}, &status)
	return status
}

func TestCoachingPaymentStartsTheContract(t *testing.T) {
	h, f := setupStripe(t)
	tu, tc, id := adultAccepted(t, h)

	// 払うまでは始まらない。
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/contracts/"+id+"/messages", tc, map[string]any{"body": "よろしくお願いします"}); rec.Code != http.StatusConflict {
		t.Fatalf("send before paying %d", rec.Code)
	}
	_, other := demoUser(t, h, time.Date(1995, 4, 1, 0, 0, 0, 0, time.UTC))
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/contracts/"+id+"/checkout", other, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("other checkout %d", rec.Code)
	}
	// API に PayPay を指定しても、サポートプランの Stripe セッションはカードのみ。
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/contracts/"+id+"/checkout", tu, map[string]any{"payment_method": "paypay"}); rec.Code != http.StatusOK {
		t.Fatalf("checkout %d %s", rec.Code, rec.Body.String())
	}
	if form := f.lastSession(); form.Get("payment_method_types[0]") != "card" || form.Get("payment_method_types[1]") != "" {
		t.Fatalf("support plan must only allow card: %v", form)
	}
	first := checkout(t, h, tu, id)
	if again := checkout(t, h, tu, id); again != first || len(f.sessions) != 1 {
		t.Fatalf("reuse %q %q %d", first, again, len(f.sessions))
	}
	form := f.lastSession()
	if form.Get("line_items[0][price_data][unit_amount]") != "8000" || form.Get("line_items[0][price_data][currency]") != "jpy" ||
		form.Get("mode") != "payment" || form.Get("metadata[contract_id]") != id ||
		form.Get("success_url") != "https://web.test/coaching/personal/"+id+"?paid=1" {
		t.Fatalf("session form %v", form)
	}

	session := sessionIDFor(t, id)
	if rec := stripeWebhook(t, h, "whsec_wrong", "checkout.session.completed", map[string]any{"id": session, "payment_status": "paid", "payment_intent": "pi_1"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad signature %d", rec.Code)
	}
	if contractStatus(t, id) != "accepted" {
		t.Fatal("started by a bad signature")
	}
	paidSession(t, h, session, "pi_1", 8000)
	paidSession(t, h, session, "pi_1", 8000) // 同じ知らせが2回届いても1回だけ。
	rec := doJSON(t, h, http.MethodGet, "/v1/coaching/contracts/"+id, tu, nil)
	if ct := decodeContract(t, rec.Body.Bytes()); ct.Status != "active" || ct.StartsAt == nil {
		t.Fatalf("started %+v", ct)
	}
	if !strings.Contains(rec.Body.String(), `"payment":{"amount_yen":8000,"paid_at":`) || !strings.Contains(rec.Body.String(), `"status":"paid"`) {
		t.Fatalf("payment %s", rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/contracts/"+id+"/checkout", tu, nil); rec.Code != http.StatusConflict {
		t.Fatalf("checkout after paying %d", rec.Code)
	}

	// 二重に払われたら、あとのほうを全額返金する。
	execSQLArgs(t, `INSERT INTO coaching_payments (id, contract_id, payer, amount_yen, checkout_session_id, checkout_url, session_expires_at)
		VALUES (gen_random_uuid(), $1, 'requester', 8000, 'cs_dup', 'https://checkout.stripe.test/dup', now() + interval '1 hour')`, id)
	paidSession(t, h, "cs_dup", "pi_dup", 8000)
	refunds := f.refundList()
	if len(refunds) != 1 || refunds[0].Get("payment_intent") != "pi_dup" || refunds[0].Get("amount") != "8000" {
		t.Fatalf("duplicate refund %v", refunds)
	}
	if contractStatus(t, id) != "active" {
		t.Fatal("duplicate payment changed the contract")
	}

	// 運営が残りの日数分を返金すると、その時点で終わる。30日のうち15日が残っていれば半分。
	execSQLArgs(t, `UPDATE coaching_contracts SET starts_at = now() - interval '15 days', ends_at = now() + interval '15 days' WHERE id = $1`, id)
	ta := adminToken(t, h)
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/contracts/"+id+"/refund", tu, map[string]any{"kind": "full"}); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin refund %d", rec.Code)
	}
	rec = doJSON(t, h, http.MethodPost, "/v1/admin/coaching/contracts/"+id+"/refund", ta, map[string]any{"kind": "remaining"})
	if rec.Code != http.StatusOK {
		t.Fatalf("admin refund %d %s", rec.Code, rec.Body.String())
	}
	refunds = f.refundList()
	if len(refunds) != 2 || refunds[1].Get("payment_intent") != "pi_1" {
		t.Fatalf("admin refund %v", refunds)
	}
	if amount := refunds[1].Get("amount"); amount != "3999" && amount != "4000" {
		t.Fatalf("remaining refund %s", amount)
	}
	if contractStatus(t, id) != "refunded" {
		t.Fatalf("refunded status %s", contractStatus(t, id))
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/contracts/"+id+"/refund", ta, map[string]any{"kind": "full"}); rec.Code != http.StatusConflict {
		t.Fatalf("second refund %d", rec.Code)
	}

	// 返金して閉じたあとも、やりとりは読める。送れない。
	if rec := doJSON(t, h, http.MethodGet, "/v1/coaching/contracts/"+id+"/messages", tu, nil); rec.Code != http.StatusOK {
		t.Fatalf("read after refund %d", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/contracts/"+id+"/messages", tc, map[string]any{"body": "こんにちは"}); rec.Code != http.StatusConflict {
		t.Fatalf("send after refund %d", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodGet, "/v1/admin/coaching/contracts", ta, nil); !strings.Contains(rec.Body.String(), `"payment_status":"partially_refunded"`) {
		t.Fatalf("admin list %s", rec.Body.String())
	}

	// Stripe で返金できたのに記録の前に落ちて(DB は元のまま)、時間がたってから押し直しても、2回目の返金は送らない。
	// 残りの日数分は時間で額が変わるので、額を返金のキーに入れると別の返金になってしまう。
	execSQLArgs(t, `UPDATE coaching_payments SET status = 'paid', refunded_yen = 0, refund_reason = NULL, refunded_at = NULL WHERE payment_intent_id = 'pi_1'`)
	execSQLArgs(t, `UPDATE coaching_contracts SET status = 'active', starts_at = now() - interval '16 days', ends_at = now() + interval '14 days' WHERE id = $1`, id)
	doJSON(t, h, http.MethodPost, "/v1/admin/coaching/contracts/"+id+"/refund", ta, map[string]any{"kind": "remaining"})
	if refunds := f.refundList(); len(refunds) != 2 {
		t.Fatalf("refunded the same payment again %v", refunds)
	}
}

func TestCoachingPaymentRefundsWhenTheCoachIsSilent(t *testing.T) {
	h, f := setupStripe(t)
	tuA, tcA, a := adultAccepted(t, h)
	tuB, _, b := adultAccepted(t, h)
	checkout(t, h, tuA, a)
	checkout(t, h, tuB, b)
	paidSession(t, h, sessionIDFor(t, a), "pi_a", 8000)
	paidSession(t, h, sessionIDFor(t, b), "pi_b", 8000)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/contracts/"+a+"/messages", tcA, map[string]any{"body": "動画を送ってください"}); rec.Code != http.StatusCreated {
		t.Fatalf("coach message %d %s", rec.Code, rec.Body.String())
	}

	// 72時間たつ前は返金しない。
	if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"payments_refunded":0`) {
		t.Fatalf("tick early %d %s", rec.Code, rec.Body.String())
	}
	// 止めていた時間は数えない。100時間前に始まっても、95時間止めていたら(終了日がその分延びる)まだ返金しない。
	execSQLArgs(t, `UPDATE coaching_contracts SET starts_at = starts_at - interval '100 hours', ends_at = ends_at - interval '5 hours' WHERE id = ANY($1::uuid[])`, []string{a, b})
	if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"payments_refunded":0`) {
		t.Fatalf("tick after suspension %d %s", rec.Code, rec.Body.String())
	}
	execSQLArgs(t, `UPDATE coaching_contracts SET ends_at = ends_at - interval '68 hours' WHERE id = ANY($1::uuid[])`, []string{a, b})
	if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"payments_refunded":1`) {
		t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
	}
	refunds := f.refundList()
	if len(refunds) != 1 || refunds[0].Get("payment_intent") != "pi_b" || refunds[0].Get("amount") != "8000" {
		t.Fatalf("silent refund %v", refunds)
	}
	if contractStatus(t, a) != "active" || contractStatus(t, b) != "refunded" {
		t.Fatalf("statuses %s %s", contractStatus(t, a), contractStatus(t, b))
	}
	var reason string
	queryRowArgs(t, `SELECT refund_reason FROM coaching_payments WHERE contract_id = $1`, []any{b}, &reason)
	if reason != "no_coach_reply" {
		t.Fatalf("reason %s", reason)
	}
}

func TestCoachingPaymentByGuardian(t *testing.T) {
	h, f := setupStripe(t)
	tm, gt := guardianMinor(t, h)
	_, id := minorAccepted(t, h, tm)
	gpath := "/v1/guardian/" + gt + "/contracts/" + id

	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/contracts/"+id+"/checkout", tm, nil); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "guardian_pays") {
		t.Fatalf("minor checkout %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, gpath+"/checkout", "", nil); rec.Code != http.StatusConflict {
		t.Fatalf("checkout before consent %d", rec.Code)
	}
	// チケット・指名を合算する新しい上限では、8,000円の契約は既定の3,000円では払えない。
	if rec := doJSON(t, h, http.MethodPost, gpath+"/consent", "", map[string]any{"agree_report": true, "agree_detection": true}); rec.Code != 422 || !strings.Contains(rec.Body.String(), "monthly_limit") {
		t.Fatalf("guardian monthly limit %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPatch, "/v1/guardian/"+gt, "", map[string]any{"monthly_limit_yen": nil, "allow_publish": false}); rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	rec := doJSON(t, h, http.MethodPost, gpath+"/consent", "", map[string]any{"agree_report": true, "agree_detection": true})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"guardian_consented":true`) {
		t.Fatalf("guardian consent %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		URL      string       `json:"checkout_url"`
		Contract contractView `json:"contract"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out.URL == "" || out.Contract.Status != "accepted" {
		t.Fatalf("consent result %+v", out)
	}
	// 保護者のリンクは Stripe に渡さない。
	form := f.lastSession()
	if form.Get("success_url") != "https://web.test/guardian/paid" || strings.Contains(form.Encode(), gt) ||
		form.Get("payment_method_types[0]") != "card" || form.Get("payment_method_types[1]") != "" {
		t.Fatalf("guardian session %v", form)
	}
	// もう一度同意しても、開き直しても、同じ支払い画面。
	rec = doJSON(t, h, http.MethodPost, gpath+"/consent", "", map[string]any{"agree_report": true, "agree_detection": true})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), out.URL) {
		t.Fatalf("consent again %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodPost, gpath+"/checkout", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), out.URL) || len(f.sessions) != 1 {
		t.Fatalf("guardian checkout %d %s", rec.Code, rec.Body.String())
	}
	var payer string
	queryRowArgs(t, `SELECT payer FROM coaching_payments WHERE contract_id = $1`, []any{id}, &payer)
	if payer != "guardian" {
		t.Fatalf("payer %s", payer)
	}
	paidSession(t, h, sessionIDFor(t, id), "pi_g", 8000)
	if contractStatus(t, id) != "active" {
		t.Fatalf("guardian paid %s", contractStatus(t, id))
	}
}

func TestCoachingPaymentAfterTheDeadlineIsRefunded(t *testing.T) {
	h, f := setupStripe(t)
	tu, _, id := adultAccepted(t, h)
	checkout(t, h, tu, id)
	execSQLArgs(t, `UPDATE coaching_contracts SET start_by = now() - interval '1 minute' WHERE id = $1`, id)
	if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK {
		t.Fatalf("tick %d", rec.Code)
	}
	if contractStatus(t, id) != "expired" {
		t.Fatalf("expired %s", contractStatus(t, id))
	}
	paidSession(t, h, sessionIDFor(t, id), "pi_late", 8000)
	refunds := f.refundList()
	if len(refunds) != 1 || refunds[0].Get("payment_intent") != "pi_late" || refunds[0].Get("amount") != "8000" {
		t.Fatalf("late refund %v", refunds)
	}
	if contractStatus(t, id) != "expired" {
		t.Fatal("late payment started the contract")
	}

	// 鍵がなければ Webhook は受け付けず、承諾したらそのまま始まる（デモ版）。
	demo := setup(t)
	if rec := stripeWebhook(t, demo, testWebhookSecret, "checkout.session.completed", map[string]any{"id": "cs_x"}); rec.Code != http.StatusNotFound {
		t.Fatalf("demo webhook %d", rec.Code)
	}
}

// 運営の返金を同時に2回送っても、Stripe に送る返金は1件だけ。
func TestAdminCoachingRefundConcurrentRefundsOnce(t *testing.T) {
	h, f := setupStripe(t)
	tu, _, id := adultAccepted(t, h)
	checkout(t, h, tu, id)
	paidSession(t, h, sessionIDFor(t, id), "pi_once", 8000)
	execSQLArgs(t, `UPDATE coaching_contracts SET starts_at = now() - interval '15 days', ends_at = now() + interval '15 days' WHERE id = $1`, id)
	ta := adminToken(t, h)
	f.mu.Lock()
	f.refundDelay = 200 * time.Millisecond
	f.mu.Unlock()
	var wg sync.WaitGroup
	for _, kind := range []string{"full", "remaining"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			doJSON(t, h, http.MethodPost, "/v1/admin/coaching/contracts/"+id+"/refund", ta, map[string]any{"kind": kind})
		}()
	}
	wg.Wait()
	if refunds := f.refundList(); len(refunds) != 1 {
		t.Fatalf("refunds %v", refunds)
	}
}

// 支払い待ちの申し込みも枠を使うので、定員1のプランは満員になる。コーチ一覧の応答には満員かどうかも
// 上限人数も載せず、満員の判定は申し込み時に plan_full で返る。
func TestCoachListCountsAcceptedContractsAsFull(t *testing.T) {
	h, _ := setupStripe(t)
	_, tc, planID := planCoach(t, h, 1)
	_, tu := demoUser(t, h, time.Date(1995, 4, 1, 0, 0, 0, 0, time.UTC))
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/contracts", tu, contractBody(planID))
	if rec.Code != http.StatusCreated {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	id := decodeContract(t, rec.Body.Bytes()).ID
	if rec := doJSON(t, h, http.MethodPost, "/v1/coach/contracts/"+id+"/accept", tc, map[string]any{"agree_report": true, "agree_detection": true}); rec.Code != http.StatusOK {
		t.Fatalf("accept %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Coaches []struct {
			Plans []map[string]any `json:"plans"`
		} `json:"coaches"`
	}
	_ = json.Unmarshal(doJSON(t, h, http.MethodGet, "/v1/coaches", "", nil).Body.Bytes(), &out)
	for _, c := range out.Coaches {
		for _, p := range c.Plans {
			if p["id"] == planID {
				if _, ok := p["full"]; ok {
					t.Fatal("coach list exposes full")
				}
				if _, ok := p["capacity"]; ok {
					t.Fatal("coach list exposes capacity")
				}
				// 満員の判定は内部で効いていて、2人目の申し込みは plan_full で止まる。
				_, tu2 := demoUser(t, h, time.Date(1990, 1, 1, 0, 0, 0, 0, time.UTC))
				if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/contracts", tu2, contractBody(planID)); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "plan_full") {
					t.Fatalf("apply full %d %s", rec.Code, rec.Body.String())
				}
				return
			}
		}
	}
	t.Fatal("plan not listed")
}

// 返金を記録したあとで指導を閉じられなかったら、返金の記録も戻す。次の tick で返金をやり直し
// (Stripe には同じキーなので2回目の返金は起きない)、返金済みの支払いのまま指導が続くことがない。
func TestCoachingPaymentSilentRefundClosesContractTogether(t *testing.T) {
	h, f := setupStripe(t)
	tu, _, id := adultAccepted(t, h)
	checkout(t, h, tu, id)
	paidSession(t, h, sessionIDFor(t, id), "pi_silent", 8000)
	execSQLArgs(t, `UPDATE coaching_contracts SET starts_at = starts_at - interval '73 hours', ends_at = ends_at - interval '73 hours' WHERE id = $1`, id)
	execSQLArgs(t, `CREATE OR REPLACE FUNCTION test_block_refund_close() RETURNS trigger AS $$
		BEGIN RAISE EXCEPTION 'blocked for test'; END $$ LANGUAGE plpgsql`)
	execSQLArgs(t, `CREATE TRIGGER test_block_refund_close BEFORE UPDATE ON coaching_contracts
		FOR EACH ROW WHEN (NEW.status = 'refunded') EXECUTE FUNCTION test_block_refund_close()`)
	t.Cleanup(func() { execSQLArgs(t, `DROP TRIGGER IF EXISTS test_block_refund_close ON coaching_contracts`) })

	tick(t, h, "tick-secret")
	var status string
	queryRowArgs(t, `SELECT status FROM coaching_payments WHERE contract_id = $1`, []any{id}, &status)
	if status != "paid" || contractStatus(t, id) != "active" {
		t.Fatalf("payment %s contract %s: refund recorded without closing the contract", status, contractStatus(t, id))
	}

	execSQLArgs(t, `DROP TRIGGER test_block_refund_close ON coaching_contracts`)
	tick(t, h, "tick-secret")
	queryRowArgs(t, `SELECT status FROM coaching_payments WHERE contract_id = $1`, []any{id}, &status)
	if status != "refunded" || contractStatus(t, id) != "refunded" {
		t.Fatalf("payment %s contract %s after retry", status, contractStatus(t, id))
	}
	if refunds := f.refundList(); len(refunds) != 1 {
		t.Fatalf("refunds %v", refunds)
	}
}
