package httpx_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/internal/salestax"
)

type syntheticUSRates struct{}

func (syntheticUSRates) RateBps(_ string, _ salestax.Address, _ int64) (int64, error) {
	return 600, nil
}

func seedUSDCheckoutPrices(t *testing.T, coach uuid.UUID) {
	t.Helper()
	execSQLArgs(t, `INSERT INTO coach_base_prices (coach_id, plan, currency, amount_minor)
		VALUES ($1, 'standard', 'USD', 5000), ($1, 'premium', 'USD', 20000)
		ON CONFLICT (coach_id, plan) DO UPDATE SET currency=EXCLUDED.currency, amount_minor=EXCLUDED.amount_minor`, coach)
	// US配線 A18: 米国販売には判定マトリクスの完了記録が必要。
	// テスト用コーチには完了済み記録を入れる（実コーチの確認結果ではない）。
	execSQLArgs(t, `INSERT INTO coach_matrix_records
		(coach_id, work_country, work_state, work_city, tax_status,
		 abc, irs, flsa, insurance, freelance, contract, final_consent,
		 final_consent_version, final_consent_at)
		VALUES ($1, 'US', 'FL', 'Orlando', 'us_person',
		 'pass', 'pass', 'pass', 'pass', 'pass', 'pass', 'pass', 'test-v1', now())
		ON CONFLICT (coach_id) DO UPDATE SET
		 work_country=EXCLUDED.work_country, work_state=EXCLUDED.work_state,
		 tax_status=EXCLUDED.tax_status, abc='pass', irs='pass', flsa='pass',
		 insurance='pass', freelance='pass', contract='pass',
		 final_consent='pass', final_consent_version='test-v1',
		 final_consent_at=now(), reassessment_pending=false`, coach)
}

func attachUSDQuote(t *testing.T, h http.Handler, tok string, body map[string]any, coach uuid.UUID, plan, state string, coupon bool) usTaxQuoteView {
	t.Helper()
	request := usTaxQuoteBody(coach, plan, state, coupon)
	code, q, raw := postUSTaxQuote(t, h, tok, request)
	if code != http.StatusOK {
		t.Fatalf("US tax quote %d %s", code, raw)
	}
	body["requested_coach_id"] = coach
	body["use_coupon"] = coupon
	body["usd_checkout"] = map[string]any{
		"attempt_id": uuid.NewString(), "billing_address": request["billing_address"],
		"price_cents": q.PriceCents, "coupon_cents": q.CouponCents, "tax_cents": q.TaxCents,
		"total_cents": q.TotalCents, "coupon_id": q.CouponID,
	}
	return q
}

func TestUSDCheckoutUsesConfirmedAmounts(t *testing.T) {
	for _, tc := range []struct {
		plan, state        string
		coupon, percentage bool
		tax, total         int64
		units              int
	}{
		{"standard", "KY", true, false, 261, 4611, 1},
		{"standard", "KY", true, true, 225, 3975, 1},
		{"premium", "WV", false, false, 0, 20000, 5}, // 動画5本＝動画ごとの5ユニット（まとめ無し、本体 #2285）
		{"standard", "PA", false, false, 0, 5000, 1},
	} {
		name := tc.plan + "-" + tc.state
		if tc.percentage {
			name += "-percentage"
		}
		t.Run(name, func(t *testing.T) {
			fakeCoachingCloudinary(t)
			h, f := setupStripeConfigWithSalesTax(t, func(cfg *config.Config) { cfg.USPurchaseEnabled = true }, syntheticUSRates{})
			admin := adminToken(t, h)
			coach, _ := onDutyCoach(t, h, admin)
			seedUSDCheckoutPrices(t, coach)
			uid, tok := demoRequester(t, h, admin)
			if tc.state == "KY" {
				registerTaxState(t, "KY")
			}
			setTestResidence(t, uid, "US", tc.state)
			setTestAdultAssessment(t, uid, tc.state)
			seedUSConsents(t, uid)
			couponID := "checkout-test-" + uuid.NewString()
			if tc.coupon {
				execSQLArgs(t, `INSERT INTO commerce_coupons
					(coupon_id, owner_id, currency, face_minor, min_price_minor, expiry_months, balance_minor,
					 status, issued_at, available_at, expires_at)
					VALUES ($1, $2, 'USD', 650, 2000, 6, 650, 'available', now(), now(), now()+interval '6 months')`, couponID, uid)
				legacyID := couponID
				t.Cleanup(func() { execSQLArgs(t, `DELETE FROM commerce_coupons WHERE coupon_id=$1`, legacyID) })
			}
			if tc.percentage {
				// The fixed coupon expires first, but the percentage coupon gives a larger discount.
				couponID += "-percentage"
				execSQLArgs(t, `INSERT INTO commerce_coupons
					(coupon_id, owner_id, currency, face_minor, min_price_minor, discount_percent, expiry_months,
					 balance_minor, status, issued_at, available_at, expires_at)
					VALUES ($1, $2, 'USD', 0, 0, 25, 6, 0, 'available', now(), now(), now()+interval '7 months')`, couponID, uid)
				t.Cleanup(func() { execSQLArgs(t, `DELETE FROM commerce_coupons WHERE coupon_id=$1`, couponID) })
			}
			var body map[string]any
			if tc.plan == "premium" {
				body = premiumBody(t, h, tok, coach, g("race", 3), g("start", 2))
			} else {
				body = reviewBodyFor(t, h, tok)
				body["body_condition"] = "synthetic condition"
				body["method"] = "card"
			}
			body = addUSConsentBody(body)
			q := attachUSDQuote(t, h, tok, body, coach, tc.plan, tc.state, tc.coupon)
			if q.TaxCents != tc.tax || q.TotalCents != tc.total || (tc.coupon && q.CouponID != couponID) {
				t.Fatalf("quote %+v, want tax=%d total=%d", q, tc.tax, tc.total)
			}
			confirm := func() string {
				t.Helper()
				rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tok, body)
				var result struct {
					ID  string `json:"id"`
					URL string `json:"checkout_url"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || rec.Code != http.StatusCreated || result.ID == "" || result.URL == "" {
					t.Fatalf("checkout %d %s: %v", rec.Code, rec.Body, err)
				}
				return result.ID
			}

			if tc.coupon {
				input := body["usd_checkout"].(map[string]any)
				input["total_cents"] = tc.total - 1
				rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tok, body)
				if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "usd_quote_changed") || len(f.sessions) != 0 {
					t.Fatalf("changed quote %d %s (sessions=%d)", rec.Code, rec.Body, len(f.sessions))
				}
				var status string
				queryRowArgs(t, `SELECT status FROM commerce_coupons WHERE coupon_id=$1`, []any{couponID}, &status)
				if status != "available" {
					t.Fatalf("rejected quote left coupon %s", status)
				}
				input["total_cents"] = tc.total
			}

			if tc.state == "PA" {
				videoID := body["video_public_id"]
				execSQLArgs(t, `INSERT INTO cloudinary_retirements(public_id) VALUES ($1)`, videoID)
				rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tok, body)
				execSQLArgs(t, `DELETE FROM cloudinary_retirements WHERE public_id=$1`, videoID)
				if rec.Code != http.StatusUnprocessableEntity || len(f.sessions) != 0 {
					t.Fatalf("retired video %d %s (sessions=%d)", rec.Code, rec.Body, len(f.sessions))
				}
			}
			orderID := confirm()
			t.Cleanup(func() {
				execSQLArgs(t, `DELETE FROM commerce_us_checkouts WHERE order_id=$1`, orderID)
				execSQLArgs(t, `DELETE FROM commerce_orders WHERE order_id=$1`, orderID)
			})
			if tc.state == "WV" {
				t.Run("blocked retry", func(t *testing.T) {
					seedNexusSale(t, "TX", "WV")
					rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tok, body)
					expectPurchaseReject(t, rec.Code, rec.Body.String(), "sales_tax_registration_required")
				})
			}
			if retry := confirm(); retry != orderID || len(f.sessions) != 1 {
				t.Fatalf("retry order=%s original=%s sessions=%d", retry, orderID, len(f.sessions))
			}
			// 本体 #2248：既存の Session を開き直す再送では Customer を作らない。
			if len(f.customers) != 1 || f.customerCalls != 1 {
				t.Fatalf("customers=%d calls=%d after reopen", len(f.customers), f.customerCalls)
			}
			input := body["usd_checkout"].(map[string]any)
			attemptID := input["attempt_id"]
			input["attempt_id"] = uuid.NewString()
			rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tok, body)
			input["attempt_id"] = attemptID
			if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "video_in_use") || len(f.sessions) != 1 {
				t.Fatalf("new attempt with the same upload %d %s (sessions=%d)", rec.Code, rec.Body, len(f.sessions))
			}
			form := f.sessions[0]
			// 本体 #2091：USD 経路でも商品名は plan どおり（en 表示）。
			wantName := "Standard"
			if tc.plan == "premium" {
				wantName = "Premium"
			}
			for key, want := range map[string]string{
				"line_items[0][price_data][product_data][name]": wantName,
				"line_items[0][price_data][currency]":           "usd", "line_items[0][price_data][unit_amount]": strconv.FormatInt(tc.total, 10),
				"payment_method_types[0]": "card", "automatic_tax[enabled]": "false", "adaptive_pricing[enabled]": "false",
				"payment_method_options[card][request_three_d_secure]": "any", "locale": "en",
				"metadata[kind]": "commerce_us", "client_reference_id": orderID,
				// 本体 #2248：請求先住所は Customer の配送先として事前入力し、請求先は必須のまま。
				"customer": "cus_test_1", "shipping_address_collection[allowed_countries][0]": "US",
				"customer_update[shipping]": "auto", "customer_update[address]": "auto", "billing_address_collection": "required",
			} {
				if got := form.Get(key); got != want {
					t.Errorf("Stripe %s = %q, want %q", key, got, want)
				}
			}
			if form.Has("payment_method_types[1]") || form.Has("payment_intent_data[capture_method]") {
				t.Fatal("unexpected additional payment method or capture override")
			}
			assertUSCheckoutCustomer(t, f.customers[0], orderID, tc.state)
			var price, coupon, tax, total int64
			var application string
			queryRowArgs(t, `SELECT price_cents,coupon_cents,tax_cents,total_cents,application::text
				FROM commerce_us_checkouts WHERE order_id=$1`, []any{orderID}, &price, &coupon, &tax, &total, &application)
			if price != q.PriceCents || coupon != q.CouponCents || tax != q.TaxCents || total != q.TotalCents {
				t.Fatalf("persisted quote (%d,%d,%d,%d) differs from %+v", price, coupon, tax, total, q)
			}
			// Issue #1755: コーチ別合算用の coach_id と、クーポン割引前の基礎額（セント）。
			var orderCoach string
			queryRowArgs(t, `SELECT coach_id::text FROM commerce_orders WHERE order_id=$1`, []any{orderID}, &orderCoach)
			assertCoachMetadata(t, form, orderCoach, strconv.FormatInt(q.PriceCents, 10))
			if strings.Contains(application, "synthetic pain") {
				t.Fatal("unmasked health text was stored")
			}
			var units, yenRows int
			queryRowArgs(t, `SELECT count(*) FROM commerce_units WHERE order_id=$1`, []any{orderID}, &units)
			queryRowArgs(t, `SELECT count(*) FROM review_requests WHERE requester_id=$1`, []any{uid}, &yenRows)
			if units != tc.units || yenRows != 0 {
				t.Fatalf("created %d USD units and %d JPY reviews", units, yenRows)
			}
			if tc.coupon {
				var balance, held int64
				queryRowArgs(t, `SELECT balance_minor, reserved_minor FROM commerce_coupons WHERE coupon_id=$1`, []any{couponID}, &balance, &held)
				if balance != 0 || held != q.CouponCents {
					t.Fatalf("coupon balance=%d held=%d", balance, held)
				}
				execSQLArgs(t, `UPDATE commerce_coupons SET reservation_ends_at=now()-interval '1 second' WHERE coupon_id=$1`, couponID)
				if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK {
					t.Fatalf("coupon expiry tick %d %s", rec.Code, rec.Body)
				}
				var closed bool
				queryRowArgs(t, `SELECT closed_at IS NOT NULL FROM commerce_us_checkouts WHERE order_id=$1`, []any{orderID}, &closed)
				queryRowArgs(t, `SELECT balance_minor, reserved_minor FROM commerce_coupons WHERE coupon_id=$1`, []any{couponID}, &balance, &held)
				wantBalance := q.CouponCents
				if tc.percentage {
					wantBalance = 0
				}
				if !closed || balance != wantBalance || held != 0 {
					t.Fatalf("coupon hold expired: closed=%v balance=%d held=%d", closed, balance, held)
				}
				if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tok, body); rec.Code != http.StatusConflict {
					t.Fatalf("closed session retry %d %s", rec.Code, rec.Body)
				}
			}
			rec = doJSON(t, h, http.MethodGet, "/v1/coaching/us-checkouts/"+orderID, tok, nil)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "total_cents") {
				t.Fatalf("checkout status %d %s", rec.Code, rec.Body)
			}
			_, other := demoRequester(t, h, admin)
			if rec := doJSON(t, h, http.MethodGet, "/v1/coaching/us-checkouts/"+orderID, other, nil); rec.Code != http.StatusNotFound {
				t.Fatalf("other purchaser could get status: %d", rec.Code)
			}
		})
	}
}

func TestUSDCheckoutPaymentReadiness(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, f := setupStripeConfigWithSalesTax(t, func(cfg *config.Config) { cfg.USPurchaseEnabled = true }, syntheticUSRates{})
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	seedUSDCheckoutPrices(t, coach)
	uid, tok := demoRequester(t, h, admin)
	setTestResidence(t, uid, "US", "PA")
	setTestAdultAssessment(t, uid, "PA")
	seedUSConsents(t, uid)
	body := addUSConsentBody(reviewBodyFor(t, h, tok))
	body["body_condition"] = "synthetic condition"
	body["method"] = "card"
	attachUSDQuote(t, h, tok, body, coach, "standard", "PA", false)
	check := func(block bool) {
		t.Helper()
		r := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tok, body)
		if block {
			if r.Code < 400 || !strings.Contains(r.Body.String(), "coach_not_us_sellable") || !strings.Contains(r.Body.String(), "このコーチは現在、米国向けの受付をしていません") {
				t.Fatalf("expected generic refusal: %d %s", r.Code, r.Body)
			}
		} else if r.Code != 201 {
			t.Fatalf("expected checkout: %d %s", r.Code, r.Body)
		}
	}
	missing := func() {
		t.Helper()
		for _, pair := range [][2]string{{"", "us_person"}, {"US", "unconfirmed"}, {"US", "foreign"}} {
			execSQLArgs(t, `UPDATE coach_matrix_records SET work_country=$2,tax_status=$3 WHERE coach_id=$1`, coach, pair[0], pair[1])
			check(true)
		}
	}
	id := seedDueUSDReward(t, coach)
	missing()
	if len(f.sessions) != 0 {
		t.Fatal("created blocked session")
	}
	execSQLArgs(t, `UPDATE coach_matrix_records SET work_country='',tax_status='unconfirmed' WHERE coach_id=$1`, coach)
	execSQLArgs(t, `UPDATE coach_reward_records SET closing_date=closing_date+1 WHERE id=$1`, id)
	check(false)
	execSQLArgs(t, `UPDATE coach_reward_records SET closing_date=closing_date-1,status='partially_cancelled', cancellation_minor=50,offset_minor=20 WHERE id=$1`, id)
	check(false)
	execSQLArgs(t, `UPDATE coach_reward_records SET offset_minor=0,base_currency='JPY' WHERE id=$1`, id)
	check(false)
	execSQLArgs(t, `INSERT INTO coach_remittances (id,coach_id,currency,amount_minor,route,idempotency_key) VALUES ($1,$2,'USD',20,'wise',$3)`, id, coach, id.String())
	execSQLArgs(t, `UPDATE coach_reward_records SET base_currency='USD',remittance_id=id WHERE id=$1`, id)
	check(false)
	execSQLArgs(t, `UPDATE coach_reward_records SET remittance_id=NULL WHERE id=$1`, id)
	missing()
	execSQLArgs(t, `UPDATE coach_matrix_records SET withholding_setup_done=true WHERE coach_id=$1`, coach)
	check(false)
	if len(f.sessions) != 1 {
		t.Fatal("unexpected session count")
	}
}

// assertUSCheckoutCustomer は、確認画面の請求先住所（usTaxQuoteBody）が Customer の住所・配送先に入ったことを確かめる。
func assertUSCheckoutCustomer(t *testing.T, form url.Values, orderID, state string) {
	t.Helper()
	want := map[string]string{"name": "Test User", "shipping[name]": "Test User", "metadata[order_id]": orderID, "metadata[kind]": "commerce_us"}
	for _, prefix := range []string{"address", "shipping[address]"} {
		want[prefix+"[line1]"] = "100 Main St"
		want[prefix+"[city]"] = "City"
		want[prefix+"[state]"] = state
		want[prefix+"[postal_code]"] = "10001"
		want[prefix+"[country]"] = "US"
	}
	for k, v := range want {
		if got := form.Get(k); got != v {
			t.Errorf("Stripe customer %s = %q, want %q", k, got, v)
		}
	}
	if len(form) != len(want) {
		t.Errorf("Stripe customer has unexpected fields: %d, want %d", len(form), len(want))
	}
}

// 本体 #2248：Customer → Session の順に作り、失敗した再送でも Customer を増やさない。
// 注文に記録した州・ZIP と住所が食い違えば、Customer も Session も作らない。
func TestUSDCheckoutCustomerPrefill(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, f := setupStripeConfigWithSalesTax(t, func(cfg *config.Config) { cfg.USPurchaseEnabled = true }, syntheticUSRates{})
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	seedUSDCheckoutPrices(t, coach)
	uid, tok := demoRequester(t, h, admin)
	setTestResidence(t, uid, "US", "PA")
	setTestAdultAssessment(t, uid, "PA")
	seedUSConsents(t, uid)
	body := addUSConsentBody(reviewBodyFor(t, h, tok))
	body["body_condition"] = "synthetic condition"
	body["method"] = "card"
	q := attachUSDQuote(t, h, tok, body, coach, "standard", "PA", false)
	post := func() (int, string) {
		t.Helper()
		rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tok, body)
		return rec.Code, rec.Body.String()
	}
	var orderID string
	t.Cleanup(func() {
		if orderID != "" {
			execSQLArgs(t, `DELETE FROM commerce_us_checkouts WHERE order_id=$1`, orderID)
			execSQLArgs(t, `DELETE FROM commerce_orders WHERE order_id=$1`, orderID)
		}
	})

	// Customer の作成に失敗したら Session を作らない（送り直しの上限を超えて断らせる）。
	f.failCustomers = 10
	if code, raw := post(); code < 500 || len(f.sessions) != 0 || len(f.customers) != 0 {
		t.Fatalf("customer failure %d %s (sessions=%d customers=%d)", code, raw, len(f.sessions), len(f.customers))
	}
	f.failCustomers = 0
	calls := f.customerCalls
	queryRowArgs(t, `SELECT o.order_id::text FROM commerce_orders o JOIN commerce_us_checkouts c USING (order_id) WHERE o.user_id=$1`, []any{uid}, &orderID)

	// 注文の州・ZIP と食い違う住所では、Customer も Session も作らない。
	execSQLArgs(t, `UPDATE commerce_us_checkouts SET billing_zip='99999' WHERE order_id=$1`, orderID)
	if code, raw := post(); code != http.StatusConflict || !strings.Contains(raw, "usd_quote_changed") || f.customerCalls != calls || len(f.sessions) != 0 {
		t.Fatalf("mismatched address %d %s (customer calls=%d sessions=%d)", code, raw, f.customerCalls, len(f.sessions))
	}
	execSQLArgs(t, `UPDATE commerce_us_checkouts SET billing_zip='10001' WHERE order_id=$1`, orderID)

	// Customer の作成後に Session の作成が失敗した再送では、同じ冪等キーで同じ Customer を使う。
	f.failSessions = 10
	if code, raw := post(); code < 500 || len(f.customers) != 1 || len(f.sessions) != 0 {
		t.Fatalf("session failure %d %s (customers=%d sessions=%d)", code, raw, len(f.customers), len(f.sessions))
	}
	f.failSessions = 0
	calls = f.customerCalls
	if code, raw := post(); code != http.StatusCreated || len(f.customers) != 1 || f.customerCalls != calls+1 || len(f.sessions) != 1 {
		t.Fatalf("retry %d %s (customers=%d calls=%d sessions=%d)", code, raw, len(f.customers), f.customerCalls, len(f.sessions))
	}
	if got := f.sessions[0].Get("customer"); got != "cus_test_1" {
		t.Fatalf("session customer %q", got)
	}
	if got := f.sessions[0].Get("line_items[0][price_data][unit_amount]"); got != strconv.FormatInt(q.TotalCents, 10) {
		t.Fatalf("session amount %s, want %d", got, q.TotalCents)
	}
	assertUSCheckoutCustomer(t, f.customers[0], orderID, "PA")
	// 開き直しでは Customer を作らない。
	if code, raw := post(); code != http.StatusCreated || f.customerCalls != calls+1 || len(f.sessions) != 1 {
		t.Fatalf("reopen %d %s (calls=%d sessions=%d)", code, raw, f.customerCalls, len(f.sessions))
	}
	// 住所の値は自前の DB に残さない（州と ZIP だけ）。
	var leaked int
	queryRowArgs(t, `SELECT count(*) FROM commerce_us_checkouts WHERE order_id=$1 AND (application::text LIKE '%100 Main St%' OR application::text LIKE '%Test User%')`, []any{orderID}, &leaked)
	if leaked != 0 {
		t.Fatal("billing address stored in the application")
	}
}

func seedDueUSDReward(t *testing.T, coach uuid.UUID) uuid.UUID {
	t.Helper()
	id := uuid.New()
	today := time.Now()
	execSQLArgs(t, `INSERT INTO coach_reward_records
	(id,coach_id,order_id,unit_id,unit_kind,base_currency,base_amount_minor,rate_bps,reward_amount_minor,route,closing_date,pay_earliest,pay_latest,completed_at,idempotency_key)
	VALUES ($1,$2,$3,'one','single','USD',100,7000,70,'wise',$4,$4,$4,now(),$3)`, id, coach, id.String(), today)
	return id
}
