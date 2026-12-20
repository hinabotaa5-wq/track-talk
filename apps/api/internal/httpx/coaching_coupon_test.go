package httpx_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

// grantTestCoupon は、利用者に ¥2,000 クーポン（本体 #1453 の現行額面）を1枚付与する（付与の経路は紹介のテストで確かめる）。
func grantTestCoupon(t *testing.T, owner uuid.UUID, expires string) string {
	t.Helper()
	id := uuid.NewString()
	execSQLArgs(t, `INSERT INTO coaching_coupons (id, owner_id, source, amount_yen, expires_at)
		VALUES ($1, $2, 'referral', 2000, now() + $3::interval)`, id, owner, expires)
	return id
}

// setStandardPrice は、コーチのスタンダードの有効価格を直接置く（価格申請の経路は coach_price_test で確かめる）。
func setStandardPrice(t *testing.T, coach uuid.UUID, yen int) {
	t.Helper()
	execSQLArgs(t, `INSERT INTO coach_prices (coach_id, plan, price_yen) VALUES ($1, 'standard', $2)
		ON CONFLICT (coach_id, plan) DO UPDATE SET price_yen = EXCLUDED.price_yen`, coach, yen)
}

// asLegacyCouponReservation は、依頼に確保したクーポンを、変更前（¥500 額面）の規則で確保された状態に戻す
// （本体 #1453 のデプロイをまたいで確保中だったクーポンを再現する）。
func asLegacyCouponReservation(t *testing.T, coupon, request string) {
	t.Helper()
	execSQLArgs(t, `UPDATE coaching_coupons SET amount_yen=500 WHERE id=$1`, coupon)
	execSQLArgs(t, `UPDATE review_requests SET coupon_discount_yen=500 WHERE id=$1`, request)
}

func couponAmount(t *testing.T, id string) int {
	t.Helper()
	var amount int
	queryRowArgs(t, `SELECT amount_yen FROM coaching_coupons WHERE id=$1`, []any{id}, &amount)
	return amount
}

func couponStatus(t *testing.T, id string) string {
	t.Helper()
	var status string
	queryRowArgs(t, `SELECT status FROM coaching_coupons WHERE id=$1`, []any{id}, &status)
	return status
}

// couponReview は、コーチを指名し、クーポンを使ってカードで申し込み、作成された依頼の ID を返す。
// 料金は指名したコーチの有効価格（本体 #1052）。クーポンは ¥3,000 以上の申込みだけで使える（本体 #1453）。
func couponReview(t *testing.T, h http.Handler, tok string, coach uuid.UUID, extra map[string]any) (string, int, string) {
	t.Helper()
	body := reviewBodyFor(t, h, tok)
	body["method"], body["use_coupon"], body["requested_coach_id"] = "card", true, coach.String()
	for k, v := range extra {
		body[k] = v
	}
	rec := createReviewWith(t, h, tok, "card", body)
	var created reviewRequestView
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	return created.ID, rec.Code, rec.Body.String()
}

func authorizeReview(t *testing.T, h http.Handler, id, intent string) {
	t.Helper()
	var session string
	queryRowArgs(t, `SELECT checkout_session_id FROM review_payments WHERE request_id=$1`, []any{id}, &session)
	if rec := stripeWebhook(t, h, testWebhookSecret, "checkout.session.completed", map[string]any{
		"id": session, "payment_status": "unpaid", "payment_intent": intent, "metadata": map[string]any{"kind": "review"},
	}); rec.Code != http.StatusOK {
		t.Fatalf("authorize %d %s", rec.Code, rec.Body.String())
	}
}

// 本体 #1031 C1・C3（#1453 T3）：¥8,000 にクーポンを使うと支払いは ¥6,000。返却でクーポンは使用済になり、
// コーチ報酬は割引前の ¥8,000 × 70% = ¥5,600、運営負担の ¥2,000 は選手の支払いと分けて記録される。
func TestReviewCouponPaysRemainderAndKeepsEarnings(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, f := setupStripe(t)
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	setStandardPrice(t, coach, 8000)
	userID, tu := demoRequester(t, h, admin)
	coupon := grantTestCoupon(t, userID, "6 months")

	if rec := doJSON(t, h, http.MethodGet, "/v1/me/coaching/coupons", tu, nil); rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"coupons":{"amount_yen":2000,"available":1`) ||
		!strings.Contains(rec.Body.String(), `"kind":"fixed"`) {
		t.Fatalf("coupon balance %d %s", rec.Code, rec.Body.String())
	}
	id, code, body := couponReview(t, h, tu, coach, nil)
	if code != http.StatusCreated {
		t.Fatalf("create %d %s", code, body)
	}
	if !strings.Contains(body, `"cash_price_yen":6000`) || !strings.Contains(body, `"coupon_discount_yen":2000`) {
		t.Fatalf("created %s", body)
	}
	if form := f.lastSession(); form.Get("line_items[0][price_data][unit_amount]") != "6000" {
		t.Fatalf("checkout amount %v", form)
	}
	if s := couponStatus(t, coupon); s != "reserved" {
		t.Fatalf("coupon after create %s", s)
	}
	authorizeReview(t, h, id, "pi_card_coupon1")
	if rec := doJSON(t, h, http.MethodPost, "/v1/coach/requests/"+id+"/start", tc, nil); rec.Code != 200 {
		t.Fatalf("start %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, responseBody()); rec.Code != 200 {
		t.Fatalf("return %d %s", rec.Code, rec.Body.String())
	}
	if captured, _ := f.calls(); len(captured) != 1 || captured[0] != "pi_card_coupon1" {
		t.Fatalf("captured %v", captured)
	}
	if s := couponStatus(t, coupon); s != "used" {
		t.Fatalf("coupon after return %s", s)
	}
	// 報酬は tick で記録する。
	if rec := tick(t, h, "tick-secret"); rec.Code != 200 {
		t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
	}
	var paid, gross, share, subsidy int
	queryRowArgs(t, `SELECT p.amount_yen, e.gross_yen, e.amount_yen, e.platform_subsidy_yen FROM coach_earnings e
		JOIN review_payments p ON p.request_id=e.review_request_id AND p.status='captured'
		WHERE e.review_request_id=$1 AND e.coach_id=$2`, []any{id, coach}, &paid, &gross, &share, &subsidy)
	if paid != 6000 || gross != 8000 || share != 5600 || subsidy != 2000 {
		t.Fatalf("paid=%d gross=%d earnings=%d subsidy=%d", paid, gross, share, subsidy)
	}

	// C3：クーポンを使わない申込はこれまでどおり価格を払い、割引も運営負担も記録しない（コーチ未指定の共通価格 ¥1,000）。
	_, other := demoRequester(t, h, admin)
	plain := paidReview(t, h, other, "card", "pi_card_plain")
	if form := f.lastSession(); form.Get("line_items[0][price_data][unit_amount]") != "1000" {
		t.Fatalf("plain checkout %v", form)
	}
	var discount int
	queryRowArgs(t, `SELECT coupon_discount_yen FROM review_requests WHERE id=$1`, []any{plain}, &discount)
	if discount != 0 {
		t.Fatalf("plain discount %d", discount)
	}
}

// 本体 #1031 C4・C5：チケット指定・他人の・期限切れの・使用済のクーポンは使えない。断ったときは依頼もクーポンも残さない。
func TestReviewCouponRejectsInvalidUse(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	setStandardPrice(t, coach, 3000)
	userID, tu := demoRequester(t, h, admin)
	otherID, _ := demoRequester(t, h, admin)
	mine := grantTestCoupon(t, userID, "6 months")
	theirs := grantTestCoupon(t, otherID, "6 months")
	expired := grantTestCoupon(t, userID, "-1 minute")
	used := grantTestCoupon(t, userID, "6 months")
	execSQLArgs(t, `UPDATE coaching_coupons SET status='used', used_at=now() WHERE id=$1`, used)

	body := reviewBodyFor(t, h, tu)
	body["method"], body["use_coupon"] = "tickets", true
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, body); rec.Code != http.StatusBadRequest ||
		!strings.Contains(rec.Body.String(), "tickets_abolished") {
		t.Fatalf("coupon with tickets %d %s", rec.Code, rec.Body.String())
	}
	for name, id := range map[string]string{"other's": theirs, "expired": expired, "used": used} {
		if _, code, body := couponReview(t, h, tu, coach, map[string]any{"coupon_id": id}); code != http.StatusUnprocessableEntity ||
			!strings.Contains(body, "coupon_unavailable") {
			t.Fatalf("%s coupon %d %s", name, code, body)
		}
	}
	var requests int
	queryRowArgs(t, `SELECT count(*) FROM review_requests WHERE requester_id=$1`, []any{userID}, &requests)
	if requests != 0 {
		t.Fatalf("rejected requests were kept: %d", requests)
	}
	for id, want := range map[string]string{mine: "unused", theirs: "unused", used: "used", expired: "unused"} {
		if s := couponStatus(t, id); s != want {
			t.Fatalf("coupon %s is %s, want %s", id, s, want)
		}
	}
	// 1回の申込に使えるのは1枚だけ。
	id, code, resp := couponReview(t, h, tu, coach, nil)
	if code != http.StatusCreated {
		t.Fatalf("valid coupon %d %s", code, resp)
	}
	var reserved int
	queryRowArgs(t, `SELECT count(*) FROM coaching_coupons WHERE request_id=$1`, []any{id}, &reserved)
	if reserved != 1 || couponStatus(t, mine) != "reserved" {
		t.Fatalf("reserved %d, mine %s", reserved, couponStatus(t, mine))
	}
}

// 本体 #1031 C6：着手前のキャンセルと期限切れでは、tick でクーポンが未使用に戻る。
// 戻す時点で有効期限を過ぎていれば、選手都合の終了では戻さずに失効させ、出し直さない。
func TestReviewCouponReleasedOnCancelAndTimeout(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	setStandardPrice(t, coach, 3000)
	userID, tu := demoRequester(t, h, admin)

	start := func(intent string) (string, string) {
		t.Helper()
		coupon := grantTestCoupon(t, userID, "6 months")
		id, code, body := couponReview(t, h, tu, coach, map[string]any{"coupon_id": coupon})
		if code != http.StatusCreated {
			t.Fatalf("create %d %s", code, body)
		}
		authorizeReview(t, h, id, intent)
		return id, coupon
	}
	cancel := func(id string) {
		t.Helper()
		if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/cancel", tu, nil); rec.Code != 200 {
			t.Fatalf("cancel %d %s", rec.Code, rec.Body.String())
		}
	}
	canceled, canceledCoupon := start("pi_card_coupon_cancel")
	cancel(canceled)
	late, lateCoupon := start("pi_card_coupon_late")
	cancel(late)
	execSQLArgs(t, `UPDATE coaching_coupons SET expires_at=now()-interval '1 minute' WHERE id=$1`, lateCoupon)
	timedOut, timedOutCoupon := start("pi_card_coupon_timeout")
	execSQLArgs(t, `UPDATE review_requests SET due_at=now()-interval '1 minute' WHERE id=$1`, timedOut)

	if rec := tick(t, h, "tick-secret"); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"coupons_released":3`) {
		t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
	}
	if rec := tick(t, h, "tick-secret"); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"coupons_released":0`) {
		t.Fatalf("repeat tick %s", rec.Body.String())
	}
	for _, id := range []string{canceledCoupon, timedOutCoupon} {
		var status string
		var request *string
		queryRowArgs(t, `SELECT status, request_id::text FROM coaching_coupons WHERE id=$1`, []any{id}, &status, &request)
		if status != "unused" || request != nil {
			t.Fatalf("released coupon %s: %s %v", id, status, request)
		}
	}
	var total int
	queryRowArgs(t, `SELECT count(*) FROM coaching_coupons WHERE owner_id=$1`, []any{userID}, &total)
	if s := couponStatus(t, lateCoupon); s != "expired" || total != 3 {
		t.Fatalf("late coupon %s, coupons %d", s, total)
	}
}

// 本体 #1031 C2・C7：価格の全額をクーポンで割り引いた（支払い0円の）依頼は、支払いなしで返却まで進み、
// コーチ報酬は割引前の価格 × 70%（¥2,000 なら ¥1,400）、運営負担は価格の全額として記録する。
// 現行の額面（¥2,000）と下限（¥3,000）では起きないが、0円の経路は残している（本体 #1453）。
func TestReviewCouponFullDiscountRecordsEarnings(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setupConfig(t, func(cfg *config.Config) { cfg.CoachingTickSecret = "tick-secret" })
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	setStandardPrice(t, coach, 3000)
	userID, tu := demoRequester(t, h, admin)
	coupon := grantTestCoupon(t, userID, "6 months")
	id, code, body := couponReview(t, h, tu, coach, nil)
	if code != http.StatusCreated {
		t.Fatalf("create %d %s", code, body)
	}
	// 価格 ¥2,000 の依頼にクーポン ¥2,000 を使った状態にする（申込みは ¥3,000 以上に限るため、行を直接合わせる）。
	execSQLArgs(t, `UPDATE review_requests SET base_price_yen=2000 WHERE id=$1`, id)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coach/requests/"+id+"/start", tc, nil); rec.Code != 200 {
		t.Fatalf("start %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, responseBody()); rec.Code != 200 {
		t.Fatalf("return %d %s", rec.Code, rec.Body.String())
	}
	if s := couponStatus(t, coupon); s != "used" {
		t.Fatalf("coupon %s", s)
	}
	if rec := tick(t, h, "tick-secret"); rec.Code != 200 {
		t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
	}
	var gross, share, subsidy, payments int
	queryRowArgs(t, `SELECT gross_yen, amount_yen, platform_subsidy_yen FROM coach_earnings WHERE review_request_id=$1 AND coach_id=$2`,
		[]any{id, coach}, &gross, &share, &subsidy)
	queryRowArgs(t, `SELECT count(*) FROM review_payments WHERE request_id=$1`, []any{id}, &payments)
	if gross != 2000 || share != 1400 || subsidy != 2000 || payments != 0 {
		t.Fatalf("gross=%d earnings=%d subsidy=%d payments=%d", gross, share, subsidy, payments)
	}
}

// 本体 #1453 T2：スタンダードの境界。¥2,999 にクーポンを使うと use_coupon のフィールドエラーで断り、依頼もクーポンも残さない。
// ¥3,000 ちょうどなら割引 ¥2,000・支払い ¥1,000。
func TestReviewCouponMinimumPriceBoundary(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, f := setupStripe(t)
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	userID, tu := demoRequester(t, h, admin)
	coupon := grantTestCoupon(t, userID, "6 months")

	setStandardPrice(t, coach, 2999)
	if _, code, body := couponReview(t, h, tu, coach, nil); code != http.StatusUnprocessableEntity ||
		!strings.Contains(body, `"use_coupon":"クーポンは3,000円以上の申込みで使えます"`) {
		t.Fatalf("below minimum %d %s", code, body)
	}
	var requests int
	queryRowArgs(t, `SELECT count(*) FROM review_requests WHERE requester_id=$1`, []any{userID}, &requests)
	if requests != 0 || couponStatus(t, coupon) != "unused" {
		t.Fatalf("rejected: requests=%d coupon=%s", requests, couponStatus(t, coupon))
	}

	setStandardPrice(t, coach, 3000)
	_, code, body := couponReview(t, h, tu, coach, nil)
	if code != http.StatusCreated || !strings.Contains(body, `"cash_price_yen":1000`) || !strings.Contains(body, `"coupon_discount_yen":2000`) {
		t.Fatalf("at minimum %d %s", code, body)
	}
	if form := f.lastSession(); form.Get("line_items[0][price_data][unit_amount]") != "1000" {
		t.Fatalf("checkout amount %v", form)
	}
	if s := couponStatus(t, coupon); s != "reserved" {
		t.Fatalf("coupon %s", s)
	}
}

// 本体 #1623 T5：確保中だったクーポンは、依頼が不成立で終わって未使用に戻るとき額面が変わらない
// （既存の ¥2,000 を ¥1,000 に減額しない。ここでは ¥500 で確かめ、そのまま申込みに使える）。
func TestReviewCouponLegacyReservationReleasedAtSameFace(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	setStandardPrice(t, coach, 3000)
	userID, tu := demoRequester(t, h, admin)
	coupon := grantTestCoupon(t, userID, "6 months")
	id, code, body := couponReview(t, h, tu, coach, nil)
	if code != http.StatusCreated {
		t.Fatalf("create %d %s", code, body)
	}
	asLegacyCouponReservation(t, coupon, id)
	authorizeReview(t, h, id, "pi_card_legacy_release")
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/cancel", tu, nil); rec.Code != 200 {
		t.Fatalf("cancel %d %s", rec.Code, rec.Body.String())
	}
	if rec := tick(t, h, "tick-secret"); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"coupons_released":1`) {
		t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
	}
	if s, amount := couponStatus(t, coupon), couponAmount(t, coupon); s != "unused" || amount != 500 {
		t.Fatalf("released coupon %s %d", s, amount)
	}
	next, code, body := couponReview(t, h, tu, coach, map[string]any{"coupon_id": coupon})
	if code != http.StatusCreated || !strings.Contains(body, `"coupon_discount_yen":500`) || !strings.Contains(body, `"cash_price_yen":2500`) {
		t.Fatalf("reuse %d %s", code, body)
	}
	var request string
	queryRowArgs(t, `SELECT request_id::text FROM coaching_coupons WHERE id=$1 AND status='reserved'`, []any{coupon}, &request)
	if request != next {
		t.Fatalf("reserved for %s, want %s", request, next)
	}
}

// 本体 #1623 T6：クーポンが運営者・コーチ都合の終了（期限切れ）で失効に回って出し直されるとき、
// 新しいクーポンは旧クーポンの額面を引き継ぎ、そのまま申込みに使える（ここでは ¥500）。
func TestReviewCouponLegacyReissuedAtSameFace(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	setStandardPrice(t, coach, 3000)
	userID, tu := demoRequester(t, h, admin)
	coupon := grantTestCoupon(t, userID, "6 months")
	id, code, body := couponReview(t, h, tu, coach, nil)
	if code != http.StatusCreated {
		t.Fatalf("create %d %s", code, body)
	}
	asLegacyCouponReservation(t, coupon, id)
	authorizeReview(t, h, id, "pi_card_legacy_reissue")
	execSQLArgs(t, `UPDATE review_requests SET due_at=now()-interval '1 minute' WHERE id=$1`, id)
	execSQLArgs(t, `UPDATE coaching_coupons SET expires_at=now()-interval '1 minute' WHERE id=$1`, coupon)
	if rec := tick(t, h, "tick-secret"); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"coupons_released":1`) {
		t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
	}
	if s := couponStatus(t, coupon); s != "expired" {
		t.Fatalf("old coupon %s", s)
	}
	var reissued string
	var amount int
	queryRowArgs(t, `SELECT id::text, amount_yen FROM coaching_coupons WHERE owner_id=$1 AND source='reissue' AND status='unused'`,
		[]any{userID}, &reissued, &amount)
	if amount != 500 {
		t.Fatalf("reissued amount %d", amount)
	}
	// 期限切れになったコーチは受付が止まるため、別の受付中のコーチ（¥3,000）で使う。
	other, _ := onDutyCoach(t, h, admin)
	setStandardPrice(t, other, 3000)
	if _, code, body := couponReview(t, h, tu, other, map[string]any{"coupon_id": reissued}); code != http.StatusCreated ||
		!strings.Contains(body, `"coupon_discount_yen":500`) || !strings.Contains(body, `"cash_price_yen":2500`) {
		t.Fatalf("reuse reissued %d %s", code, body)
	}
}

func TestReviewPercentageCouponSelection(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	user, token := demoRequester(t, h, admin)
	fixed := grantTestCoupon(t, user, "1 month")
	percentage := uuid.New()
	execSQLArgs(t, `INSERT INTO coaching_coupons (id, owner_id, source, amount_yen, discount_percent, expires_at)
		VALUES ($1, $2, 'referral', 0, 25, now()+interval '6 months')`, percentage, user)

	setStandardPrice(t, coach, 999)
	if _, status, _ := couponReview(t, h, token, coach, map[string]any{"coupon_id": fixed}); status != http.StatusUnprocessableEntity {
		t.Fatalf("fixed coupon was accepted under the minimum: %d", status)
	}
	id, status, body := couponReview(t, h, token, coach, nil)
	if status != http.StatusCreated || !strings.Contains(body, `"coupon_discount_yen":249`) ||
		!strings.Contains(body, `"cash_price_yen":750`) {
		t.Fatalf("percentage order %d %s", status, body)
	}
	var selected uuid.UUID
	queryRowArgs(t, `SELECT id FROM coaching_coupons WHERE request_id=$1 AND status='reserved' `, []any{id}, &selected)
	if selected != percentage || couponStatus(t, fixed) != "unused" {
		t.Fatalf("selected %s, want percentage %s", selected, percentage)
	}
}

// 発行済み25%クーポンは発行時条件のまま（新制度の20%に書き換えない）。
// コーチ都合の期限切れで出し直されるときも25%・6か月を引き継ぐ。
func TestReviewPercentageCouponReissuedAfterCoachTimeout(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	setStandardPrice(t, coach, 1500)
	user, token := demoRequester(t, h, admin)
	coupon := uuid.New()
	execSQLArgs(t, `INSERT INTO coaching_coupons (id, owner_id, source, amount_yen, discount_percent, expires_at)
		VALUES ($1, $2, 'referral', 0, 25, now()+interval '6 months')`, coupon, user)
	id, status, body := couponReview(t, h, token, coach, nil)
	if status != http.StatusCreated {
		t.Fatalf("create %d %s", status, body)
	}
	authorizeReview(t, h, id, "pi_card_percent_timeout")
	execSQLArgs(t, `UPDATE review_requests SET due_at=now()-interval '1 minute' WHERE id=$1`, id)
	execSQLArgs(t, `UPDATE coaching_coupons SET expires_at=now()-interval '1 minute' WHERE id=$1`, coupon)
	if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"coupons_released":1`) {
		t.Fatalf("tick %d %s", rec.Code, rec.Body)
	}
	var reissued bool
	queryRowArgs(t, `SELECT discount_percent=25 AND amount_yen=0 AND expires_at=granted_at+interval '6 months'
		FROM coaching_coupons WHERE owner_id=$1 AND source='reissue' AND status='unused' `, []any{user}, &reissued)
	if !reissued || couponStatus(t, coupon.String()) != "expired" {
		t.Fatalf("expected expiration and a fresh percentage coupon, got reissued=%v", reissued)
	}
}

// 確保中の特典クーポンは、対象購入が返金されても確保は中断されず、
// 依頼が不成立で戻るときに取り消される（grant も取消しで確定する）。
func TestReservedPercentageCouponCanceledOnReleaseAfterQualifyingRefund(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	_, token, coupon := grantRewardCoupons(t, h, admin)
	coach, _ := onDutyCoach(t, h, admin)
	setStandardPrice(t, coach, 1500)
	id, status, body := couponReview(t, h, token, coach, nil)
	if status != http.StatusCreated || !strings.Contains(body, `"coupon_discount_yen":300`) {
		t.Fatalf("create %d %s", status, body)
	}
	authorizeReview(t, h, id, "pi_card_percent_refund_release")
	// 数えられていた友達の購入を返金する。
	execSQLArgs(t, `UPDATE review_payments SET refunded_yen=amount_yen, status='refunded'
		WHERE id=(SELECT review_payment_id FROM referral_grants WHERE coaching_coupon_id=$1)`, coupon)
	if got := couponStatus(t, coupon); got != "reserved" {
		t.Fatalf("refund interrupted reservation: %s", got)
	}
	var cancelPending, grantCanceled bool
	queryRowArgs(t, `SELECT cancel_pending_at IS NOT NULL, canceled_at IS NOT NULL
		FROM referral_grants WHERE coaching_coupon_id=$1`, []any{coupon}, &cancelPending, &grantCanceled)
	if !cancelPending || grantCanceled {
		t.Fatalf("grant cancelPending=%v canceled=%v, want true/false while reserved", cancelPending, grantCanceled)
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/cancel", token, nil); rec.Code != http.StatusOK {
		t.Fatalf("cancel %d %s", rec.Code, rec.Body)
	}
	if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK {
		t.Fatalf("tick %d %s", rec.Code, rec.Body)
	}
	queryRowArgs(t, `SELECT cancel_pending_at IS NOT NULL, canceled_at IS NOT NULL AND status='canceled'
		FROM referral_grants WHERE coaching_coupon_id=$1`, []any{coupon}, &cancelPending, &grantCanceled)
	if !grantCanceled || couponStatus(t, coupon) != "canceled" {
		t.Fatalf("expected reserved coupon and its grant to be canceled on release")
	}
}
