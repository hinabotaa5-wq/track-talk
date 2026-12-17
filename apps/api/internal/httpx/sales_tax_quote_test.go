package httpx_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/internal/salestax"
)

// sales tax 計算の購入経路接続（US配線 A07）の受け入れテスト。
// 確認画面用 P/C/T/A 見積り、閾値未満での販売と登録後の税率取得、
// 未確定4州（WA・CT・AK・CO）それぞれ購入不可で、PA・WV は閾値未満で購入可であることを確認する。

type usTaxQuoteView struct {
	Currency       string `json:"currency"`
	State          string `json:"state"`
	Classification string `json:"classification"`
	PriceCents     int64  `json:"price_cents"`
	CouponCents    int64  `json:"coupon_cents"`
	TaxCents       int64  `json:"tax_cents"`
	TotalCents     int64  `json:"total_cents"`
	RateBps        int64  `json:"rate_bps"`
	CouponID       string `json:"coupon_id"`
	Purchasable    bool   `json:"purchasable"`
}

func usTaxQuoteBody(coach uuid.UUID, plan, state string, useCoupon bool) map[string]any {
	return map[string]any{
		"plan":               plan,
		"requested_coach_id": coach.String(),
		"use_coupon":         useCoupon,
		"billing_address": map[string]any{
			"name": "Test User", "line1": "100 Main St", "city": "City",
			"state": state, "zip": "10001", "country": "US",
		},
	}
}

func postUSTaxQuote(t *testing.T, h http.Handler, tok string, body map[string]any) (int, usTaxQuoteView, string) {
	t.Helper()
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/us-tax-quote", tok, body)
	var view usTaxQuoteView
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
			t.Fatal(err)
		}
		if view.TotalCents != view.PriceCents-view.CouponCents+view.TaxCents {
			t.Fatalf("A != P-C+T: %+v", view)
		}
	}
	return rec.Code, view, rec.Body.String()
}

func TestUSTaxQuoteDeterminedStatesAndCoupon(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripeConfig(t, func(cfg *config.Config) { cfg.USPurchaseEnabled = true })
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	execSQLArgs(t, `INSERT INTO coach_base_prices (coach_id, plan, currency, amount_minor)
		VALUES ($1,'standard','USD',5000),($1,'premium','USD',20000)
		ON CONFLICT (coach_id, plan) DO UPDATE SET currency='USD', amount_minor=EXCLUDED.amount_minor`, coach)
	uid, tu := demoRequester(t, h, admin)
	setTestResidence(t, uid, "US", "CA")
	setTestAdultAssessment(t, uid, "CA")
	seedUSConsents(t, uid)

	// 非課税州 CA: P=$50、C=0、T=0、A=$50。
	code, q, body := postUSTaxQuote(t, h, tu, usTaxQuoteBody(coach, "standard", "CA", false))
	if code != http.StatusOK || q.PriceCents != 5000 || q.CouponCents != 0 || q.TaxCents != 0 || q.TotalCents != 5000 || !q.Purchasable {
		t.Fatalf("CA quote %d %+v %s", code, q, body)
	}
	// プレミアムも同じ計算を通る。
	code, q, body = postUSTaxQuote(t, h, tu, usTaxQuoteBody(coach, "premium", "CA", false))
	if code != http.StatusOK || q.PriceCents != 20000 || q.TotalCents != 20000 {
		t.Fatalf("premium quote %d %+v %s", code, q, body)
	}
	// 売主課税州（HI・NM・AZ）は T=0 固定、無税州・非課税州も T=0。
	for _, state := range []string{"HI", "NM", "AZ", "NY", "FL", "IL", "NJ", "DC", "DE", "MT", "NH", "OR"} {
		code, q, body = postUSTaxQuote(t, h, tu, usTaxQuoteBody(coach, "standard", state, false))
		if code != http.StatusOK || q.TaxCents != 0 || q.TotalCents != 5000 {
			t.Fatalf("%s quote %d %+v %s", state, code, q, body)
		}
	}
	// PA・WV は閾値未満で販売可、税額0。
	for _, state := range []string{"PA", "WV"} {
		code, q, body = postUSTaxQuote(t, h, tu, usTaxQuoteBody(coach, "standard", state, false))
		if code != http.StatusOK || q.TaxCents != 0 || q.TotalCents != 5000 || !q.Purchasable {
			t.Fatalf("%s quote %d %+v %s", state, code, q, body)
		}
	}
	// USD クーポン併用: C は本人の USD 残高からサーバが決め、課税基礎は P-C。
	// 見積りでは残高を動かさない。
	couponID := "a07-us-coupon-" + uuid.NewString()
	execSQLArgs(t, `INSERT INTO commerce_coupons
		(coupon_id, owner_id, currency, face_minor, min_price_minor, expiry_months,
		 balance_minor, status, issued_at, available_at, expires_at)
		VALUES ($2, $1, 'USD', 650, 2000, 6, 650, 'available',
		 now() - interval '1 day', now() - interval '1 day', now() + interval '6 months')`, uid, couponID)
	code, q, body = postUSTaxQuote(t, h, tu, usTaxQuoteBody(coach, "standard", "CA", true))
	if code != http.StatusOK || q.CouponCents != 650 || q.TotalCents != 4350 || q.CouponID != couponID {
		t.Fatalf("coupon quote %d %+v %s", code, q, body)
	}
	var balance int64
	queryRowArgs(t, `SELECT balance_minor FROM commerce_coupons WHERE coupon_id=$1`, []any{couponID}, &balance)
	if balance != 650 {
		t.Fatalf("estimate moved coupon balance to %d", balance)
	}
	for _, state := range []string{"AL", "TX", "GA", "KY", "SD"} {
		code, q, body = postUSTaxQuote(t, h, tu, usTaxQuoteBody(coach, "standard", state, false))
		if code != 200 || q.TaxCents != 0 || !q.Purchasable {
			t.Fatal(state, code, body)
		}
	}
	for _, state := range []string{"KY", "SD"} {
		registerTaxState(t, state)
		code, _, body = postUSTaxQuote(t, h, tu, usTaxQuoteBody(coach, "standard", state, false))
		if code != http.StatusServiceUnavailable || !strings.Contains(body, "sales_tax_rate_unavailable") {
			t.Fatalf("%s quote %d %s, want 503 sales_tax_rate_unavailable", state, code, body)
		}
	}
	// 住所不備は明示エラー。
	bad := usTaxQuoteBody(coach, "standard", "CA", false)
	bad["billing_address"].(map[string]any)["zip"] = "123"
	code, _, body = postUSTaxQuote(t, h, tu, bad)
	if code != http.StatusUnprocessableEntity || !strings.Contains(body, "billing_address_invalid") {
		t.Fatalf("bad address %d %s", code, body)
	}
	// JP 申告者はこの見積りを使わない（JP 経路は不変）。
	setTestResidence(t, uid, "JP", "")
	code, _, body = postUSTaxQuote(t, h, tu, usTaxQuoteBody(coach, "standard", "CA", false))
	if code != http.StatusUnprocessableEntity || !strings.Contains(body, "residence_not_us") {
		t.Fatalf("JP quote %d %s, want 422 residence_not_us", code, body)
	}
}

// 売上税・健康データ保護の停止を見積りと購入入口の両方で確認する。
func TestUSStateSaleBlocksPreventPurchases(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, f := setupStripeConfig(t, func(cfg *config.Config) { cfg.USPurchaseEnabled = true })
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	execSQLArgs(t, `INSERT INTO coach_base_prices (coach_id, plan, currency, amount_minor)
		VALUES ($1,'standard','USD',5000)
		ON CONFLICT (coach_id, plan) DO UPDATE SET currency='USD', amount_minor=5000`, coach)
	var requesterIDs []uuid.UUID

	const taxHold = "sales_tax_state_suspended"
	const healthHold = "health_data_state_suspended"
	for _, tc := range []struct {
		state   string
		reasons []string
	}{
		{"AK", []string{taxHold}},
		{"CO", []string{taxHold}},
		{"CT", []string{taxHold, healthHold}},
		{"NV", []string{healthHold}},
		{"WA", []string{taxHold, healthHold}},
	} {
		t.Run(tc.state, func(t *testing.T) {
			// 書き込みの回数制限（1人30回/分）に当たらないよう、州ごとに別の利用者で確認する。
			uid, tu := demoRequester(t, h, admin)
			requesterIDs = append(requesterIDs, uid)
			seedUSConsents(t, uid)

			// 請求先州だけが停止している場合も拒否する。
			setTestResidence(t, uid, "US", "CA")
			setTestAdultAssessment(t, uid, "CA")
			code, _, body := postUSTaxQuote(t, h, tu, usTaxQuoteBody(coach, "standard", tc.state, false))
			expectStateSaleBlock(t, code, body, tc.reasons)

			// 請求先を別の州に変更しても、申告州の停止は継続する。
			setTestResidence(t, uid, "US", tc.state)
			setTestAdultAssessment(t, uid, tc.state)
			code, _, body = postUSTaxQuote(t, h, tu, usTaxQuoteBody(coach, "premium", "CA", false))
			expectStateSaleBlock(t, code, body, tc.reasons)

			for _, plan := range []string{"standard", "premium"} {
				rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, map[string]any{"plan": plan})
				expectStateSaleBlock(t, rec.Code, rec.Body.String(), tc.reasons)
			}

			rec := doJSON(t, h, http.MethodGet, "/v1/me/residence", tu, nil)
			var got struct {
				Allowed bool     `json:"purchase_allowed"`
				Reason  string   `json:"purchase_reason"`
				Reasons []string `json:"purchase_state_block_reasons"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if rec.Code != http.StatusOK || got.Allowed || got.Reason != tc.reasons[0] || !slices.Equal(got.Reasons, tc.reasons) {
				t.Fatalf("residence %d %s, want purchase blocked with %v", rec.Code, rec.Body, tc.reasons)
			}
			var requests int
			queryRowArgs(t, `SELECT count(*) FROM review_requests WHERE requester_id=$1`, []any{uid}, &requests)
			if requests != 0 {
				t.Fatalf("suspended state created %d requests", requests)
			}
		})
	}
	var requests int
	queryRowArgs(t, `SELECT count(*) FROM review_requests WHERE requester_id = ANY($1)`, []any{requesterIDs}, &requests)
	if requests != 0 || len(f.sessions) != 0 {
		t.Fatalf("suspended states created requests=%d sessions=%d", requests, len(f.sessions))
	}
}

func expectStateSaleBlock(t *testing.T, status int, body string, reasons []string) {
	t.Helper()
	expectPurchaseReject(t, status, body, reasons[0])
	var got struct {
		Error struct {
			Reasons []string `json:"reasons"`
		}
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Error.Reasons, reasons) {
		t.Fatalf("stop reasons %v, want %v", got.Error.Reasons, reasons)
	}
}

func registerTaxState(t *testing.T, state string) {
	t.Helper()
	execSQLArgs(t, `INSERT INTO sales_tax_registrations(state,registered_on,frequency) VALUES ($1,(now() at time zone 'UTC')::date,'monthly')`, state)
	t.Cleanup(func() { execSQLArgs(t, `DELETE FROM sales_tax_registrations WHERE state=$1`, state) })
}

// One paid order reaches both states on gross price, despite the coupon.
func seedNexusSale(t *testing.T, declared, billing string) {
	t.Helper()
	id := uuid.NewString()
	execSQLArgs(t, `INSERT INTO commerce_orders(order_id,user_id,coach_id,product,state,is_test,paid_at)
 VALUES ($1,gen_random_uuid(),gen_random_uuid(),'standard','in_progress',false,now())`, id)
	t.Cleanup(func() { execSQLArgs(t, `DELETE FROM commerce_orders WHERE order_id=$1`, id) })
	execSQLArgs(t, `INSERT INTO commerce_us_checkouts(order_id,request_digest,application,video_public_ids,billing_state,billing_zip,declared_state,price_cents,coupon_cents,tax_cents,total_cents,rate_bps,coupon_id,language,reserved_until,stripe_expires_at)
 VALUES ($1,repeat('a',32)::bytea,'{}',ARRAY['fixture'],$2,'10001',$3,5000,650,0,4350,0,'fixture','en',now(),now())`, id, billing, declared)
	t.Cleanup(func() { execSQLArgs(t, `DELETE FROM commerce_us_checkouts WHERE order_id=$1`, id) })
	for _, state := range []string{declared, billing} {
		execSQLArgs(t, `INSERT INTO sales_tax_threshold_overrides(state,threshold_cents,mode) VALUES ($1,5000,'amount_only')`, state)
		t.Cleanup(func() { execSQLArgs(t, `DELETE FROM sales_tax_threshold_overrides WHERE state=$1`, state) })
	}
}

func TestPurchaseStateEntrances(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, f := setupStripeConfig(t, func(cfg *config.Config) { cfg.USPurchaseEnabled = true })
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	seedUSDCheckoutPrices(t, coach)
	uid, tok := demoRequester(t, h, admin)
	seedUSConsents(t, uid)
	residence := func(state string) { setTestResidence(t, uid, "US", state); setTestAdultAssessment(t, uid, state) }
	residence("CA")
	body := addUSConsentBody(reviewBodyFor(t, h, tok))
	body["method"] = "card"
	attachUSDQuote(t, h, tok, body, coach, "standard", "TX", false)
	check := func(code, reason string) {
		t.Helper()
		residence("CA")
		status, _, raw := postUSTaxQuote(t, h, tok, usTaxQuoteBody(coach, "standard", "TX", true))
		expectPurchaseReject(t, status, raw, code)
		if !strings.Contains(raw, reason) {
			t.Fatal(raw)
		}
		rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tok, body)
		expectPurchaseReject(t, rec.Code, rec.Body.String(), code)
		residence("TX")
		status, _, raw = postUSTaxQuote(t, h, tok, usTaxQuoteBody(coach, "standard", "CA", false))
		expectPurchaseReject(t, status, raw, code)
		rec = doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tok, map[string]any{"plan": "standard"})
		expectPurchaseReject(t, rec.Code, rec.Body.String(), code)
		rec = doJSON(t, h, http.MethodGet, "/v1/me/residence", tok, nil)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"purchase_reason":"`+code+`"`) || !strings.Contains(rec.Body.String(), `"purchase_state_block_reasons":["`+reason+`"]`) {
			t.Fatal(rec.Body)
		}
		if len(f.sessions) != 0 {
			t.Fatal("unexpected Stripe checkout")
		}
	}
	execSQLArgs(t, `INSERT INTO sales_tax_state_holds(state,reasons) VALUES ('TX',ARRAY['manual_review'])`)
	t.Cleanup(func() { execSQLArgs(t, `DELETE FROM sales_tax_state_holds WHERE state='TX'`) })
	check("state_sale_held", "manual_review")
	execSQLArgs(t, `UPDATE sales_tax_state_holds SET active=false WHERE state='TX'`)
	if status, _, raw := postUSTaxQuote(t, h, tok, usTaxQuoteBody(coach, "standard", "TX", false)); status != 200 {
		t.Fatal(raw)
	}
	seedNexusSale(t, "TX", "GA")
	check("sales_tax_registration_required", "sales_tax_registration_required")
}

func TestUSTaxQuoteAllOpenStates(t *testing.T) {
	h, _ := setupStripeConfig(t, func(cfg *config.Config) { cfg.USPurchaseEnabled = true })
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	seedUSDCheckoutPrices(t, coach)
	var tok string
	count := 0
	for _, r := range salestax.AllRules() {
		switch r.Code {
		case "WA", "CT", "NV", "AK", "CO":
			continue
		}
		if count%20 == 0 {
			uid, token := demoRequester(t, h, admin)
			tok = token
			setTestResidence(t, uid, "US", "CA")
			setTestAdultAssessment(t, uid, "CA")
			seedUSConsents(t, uid)
		}
		code, q, raw := postUSTaxQuote(t, h, tok, usTaxQuoteBody(coach, "standard", r.Code, false))
		if code != 200 || !q.Purchasable || q.TaxCents != 0 || q.TotalCents != 5000 {
			t.Fatal(r.Code, code, raw)
		}
		count++
	}
	if count != 46 {
		t.Fatal(count)
	}
}
