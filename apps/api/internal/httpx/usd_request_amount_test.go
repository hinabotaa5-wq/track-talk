package httpx_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

// #2487：米国（ドル払い）の依頼では、依頼者の画面に円の金額と「支払いなし」を出さず、ドルの請求額
// （税込みの総額・割引）と支払い状態を出す。コーチの画面には円価格×70%の報酬を出さず、ドル建ての
// 報酬記録があればその額、無ければ空（円の見込み額を出さない）。円の依頼は従来どおり。
func TestUSDRequestAmountsOnRequesterAndCoachViews(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripeConfigWithProviders(t, func(cfg *config.Config) { cfg.USPurchaseEnabled = true; cfg.CoachingEnabled = true }, syntheticUSRates{}, syntheticTTM{})
	admin := adminToken(t, h)
	coach, coachSession := onDutyCoach(t, h, admin)
	seedUSDCheckoutPrices(t, coach)
	uid, tok := demoRequester(t, h, admin)
	registerTaxState(t, "KY")
	setTestResidence(t, uid, "US", "KY")
	setTestAdultAssessment(t, uid, "KY")
	seedUSConsents(t, uid)
	couponID := "usd-amount-" + uuid.NewString()
	execSQLArgs(t, `INSERT INTO commerce_coupons
		(coupon_id, owner_id, currency, face_minor, min_price_minor, expiry_months, balance_minor,
		 status, issued_at, available_at, expires_at)
		VALUES ($1, $2, 'USD', 650, 2000, 6, 650, 'available', now(), now(), now()+interval '6 months')`, couponID, uid)
	t.Cleanup(func() { execSQLArgs(t, `DELETE FROM commerce_coupons WHERE coupon_id=$1`, couponID) })
	body := reviewBodyFor(t, h, tok)
	body["method"] = "card"
	body = addUSConsentBody(body)
	q := attachUSDQuote(t, h, tok, body, coach, "standard", "KY", true)
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tok, body)
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || rec.Code != http.StatusCreated {
		t.Fatalf("checkout %d %s: %v", rec.Code, rec.Body, err)
	}
	orderID := created.ID
	t.Cleanup(func() {
		execSQLArgs(t, `DELETE FROM coach_reward_records WHERE order_id=$1`, orderID)
		execSQLArgs(t, `DELETE FROM review_requests WHERE id=$1`, orderID)
		execSQLArgs(t, `DELETE FROM commerce_us_checkouts WHERE order_id=$1`, orderID)
		execSQLArgs(t, `DELETE FROM commerce_orders WHERE order_id=$1`, orderID)
	})
	var sessionID string
	queryRowArgs(t, `SELECT checkout_id FROM commerce_us_checkouts WHERE order_id=$1`, []any{orderID}, &sessionID)
	if rec := stripeWebhook(t, h, testWebhookSecret, "checkout.session.completed", map[string]any{
		"id": sessionID, "payment_status": "paid", "payment_intent": "pi_usd_amount_" + uuid.NewString(),
		"amount_total": q.TotalCents, "currency": "usd", "client_reference_id": orderID, "livemode": false,
		"metadata": map[string]string{"kind": "commerce_us", "order_id": orderID},
	}); rec.Code != http.StatusOK {
		t.Fatalf("webhook %d %s", rec.Code, rec.Body)
	}

	type usdPayment struct {
		Currency      string  `json:"currency"`
		PriceCents    int64   `json:"price_cents"`
		DiscountCents int64   `json:"discount_cents"`
		DiscountKind  *string `json:"discount_kind"`
		TaxCents      int64   `json:"tax_cents"`
		TotalCents    int64   `json:"total_cents"`
		Status        string  `json:"status"`
	}
	requester := func() (map[string]json.RawMessage, *usdPayment) {
		t.Helper()
		rec := doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+orderID, tok, nil)
		var raw map[string]json.RawMessage
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &raw) != nil {
			t.Fatalf("requester view %d %s", rec.Code, rec.Body)
		}
		var p *usdPayment
		if err := json.Unmarshal(raw["usd_payment"], &p); err != nil {
			t.Fatal(err)
		}
		return raw, p
	}
	raw, p := requester()
	if p == nil || p.Currency != "USD" || p.TotalCents != q.TotalCents || p.PriceCents != q.PriceCents ||
		p.DiscountCents != q.CouponCents || p.TaxCents != q.TaxCents || p.Status != "paid" ||
		p.DiscountKind == nil || *p.DiscountKind != "coupon" {
		t.Fatalf("usd_payment %+v (quote %+v)", p, q)
	}
	for _, k := range []string{"base_price_yen", "total_price_yen", "cash_price_yen", "coupon_discount_yen", "payment"} {
		if string(raw[k]) != "null" {
			t.Fatalf("requester %s = %s, want null for a USD request", k, raw[k])
		}
	}

	type coachItem struct {
		ID             string          `json:"id"`
		CoachRewardYen *int            `json:"coach_reward_yen"`
		CoachReward    json.RawMessage `json:"coach_reward"`
		USDOrder       bool            `json:"usd_order"`
	}
	coachViews := func() (coachItem, coachItem) {
		t.Helper()
		rec := doJSON(t, h, http.MethodGet, "/v1/coach/requests?scope=reviewing", coachSession, nil)
		var list struct {
			Reviewing []coachItem `json:"reviewing"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &list) != nil {
			t.Fatalf("coach list %d %s", rec.Code, rec.Body)
		}
		var item coachItem
		for _, it := range list.Reviewing {
			if it.ID == orderID {
				item = it
			}
		}
		if item.ID == "" {
			t.Fatalf("usd request not in coach list: %s", rec.Body)
		}
		rec = doJSON(t, h, http.MethodGet, "/v1/coach/requests/"+orderID, coachSession, nil)
		var detail coachItem
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &detail) != nil {
			t.Fatalf("coach detail %d %s", rec.Code, rec.Body)
		}
		return item, detail
	}
	// スタンダードの報酬記録はまだ無い：円の見込み額も、ドルの額も出さない。
	for _, it := range func() []coachItem { a, b := coachViews(); return []coachItem{a, b} }() {
		if it.CoachRewardYen != nil || string(it.CoachReward) != "null" || !it.USDOrder {
			t.Fatalf("coach view without reward record %+v (%s)", it, it.CoachReward)
		}
	}

	// ドル建ての報酬記録があれば、その額（取消し分を引いた額）をドルで出す。
	rewardID := uuid.New()
	execSQLArgs(t, `INSERT INTO coach_reward_records(id, coach_id, order_id, unit_id, unit_kind, base_currency, base_amount_minor,
		rate_bps, reward_amount_minor, cancellation_minor, status, route, closing_date, pay_earliest, pay_latest, completed_at, idempotency_key)
		VALUES ($1,$2,$3,'u1','single','USD',8000,7000,5600,600,'partially_cancelled','wise',current_date,current_date,current_date,now(),$4)`,
		rewardID, coach, orderID, rewardID.String())
	for _, it := range func() []coachItem { a, b := coachViews(); return []coachItem{a, b} }() {
		var reward struct {
			Currency    string `json:"currency"`
			AmountMinor int64  `json:"amount_minor"`
		}
		if it.CoachRewardYen != nil || json.Unmarshal(it.CoachReward, &reward) != nil || reward.Currency != "USD" || reward.AmountMinor != 5000 {
			t.Fatalf("coach view with reward record %+v (%s)", it, it.CoachReward)
		}
	}

	// 返金の状態が依頼者の画面に出る。
	execSQLArgs(t, `UPDATE commerce_units SET state='unfulfilled_awaiting_refund' WHERE order_id=$1`, orderID)
	if _, p = requester(); p == nil || p.Status != "refund_pending" {
		t.Fatalf("refund pending status %+v", p)
	}
	execSQLArgs(t, `UPDATE commerce_units SET state='refunded' WHERE order_id=$1`, orderID)
	if _, p = requester(); p == nil || p.Status != "refunded" {
		t.Fatalf("refunded status %+v", p)
	}

	// 円の依頼は従来どおり：依頼者は円の金額と支払い、コーチは円の報酬。usd_payment は null。
	jpyID, jpyTok := demoRequester(t, h, admin)
	_ = jpyID
	jpyBody := reviewBodyFor(t, h, jpyTok)
	jpyBody["method"], jpyBody["requested_coach_id"] = "card", coach
	jrec := createReviewWith(t, h, jpyTok, "card", jpyBody)
	var jpy struct {
		ID string `json:"id"`
	}
	if jrec.Code != http.StatusCreated || json.Unmarshal(jrec.Body.Bytes(), &jpy) != nil {
		t.Fatalf("jpy request %d %s", jrec.Code, jrec.Body)
	}
	authorizeReview(t, h, jpy.ID, "pi_card_"+uuid.NewString())
	jv := doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+jpy.ID, jpyTok, nil)
	var jraw map[string]json.RawMessage
	if jv.Code != http.StatusOK || json.Unmarshal(jv.Body.Bytes(), &jraw) != nil {
		t.Fatalf("jpy requester view %d %s", jv.Code, jv.Body)
	}
	if string(jraw["usd_payment"]) != "null" || string(jraw["base_price_yen"]) == "null" || string(jraw["payment"]) == "null" {
		t.Fatalf("jpy requester view changed: usd_payment=%s base=%s payment=%s", jraw["usd_payment"], jraw["base_price_yen"], jraw["payment"])
	}
	cv := doJSON(t, h, http.MethodGet, "/v1/coach/requests/"+jpy.ID, coachSession, nil)
	var jc map[string]json.RawMessage
	if cv.Code != http.StatusOK || json.Unmarshal(cv.Body.Bytes(), &jc) != nil {
		t.Fatalf("jpy coach view %d %s", cv.Code, cv.Body)
	}
	if string(jc["coach_reward_yen"]) == "null" || jc["coach_reward"] != nil || jc["usd_order"] != nil {
		t.Fatalf("jpy coach view changed: yen=%s reward=%s usd=%s", jc["coach_reward_yen"], jc["coach_reward"], jc["usd_order"])
	}
}
