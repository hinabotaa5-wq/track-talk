package httpx_test

// #2121 レーンB：紹介両方20%OFF（#2088）の網羅テスト。
// 基本の割引・pending付与・読み取り有効化・重ねがけ（スタンダード）・相殺表示は
// TestReferralBoth20OffDiscountAndGrant、友達1人ごとのpending付与と返金取消しは
// TestCoachingReferralFromCapturedReviews、25%の選択・出し直しと固定額の戻し・
// 出し直し・最低額は coaching_coupon_test.go の各テストで固定済みのため、
// ここでは重複させず残りの境界（返金種別・期限切れ・チャージバック・相殺の
// 適用・確保中・有効化タイミング・プレミアム重ねがけ・発行済み条件）を固定する。

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// rbPurchase は指名コーチへ申し込み、支払い（カード仮押さえ／PayPay確定）まで進める。
func rbPurchase(t *testing.T, h http.Handler, admin, tok, code string, discount bool, method string, price int) (string, uuid.UUID, string) {
	t.Helper()
	coachID, coachTok := onDutyCoach(t, h, admin)
	if price > 0 {
		setStandardPrice(t, coachID, price)
	}
	body := reviewBodyFor(t, h, tok)
	body["method"] = method
	body["requested_coach_id"] = coachID
	if code != "" {
		body["referral_code"] = code
	}
	if discount {
		body["referral_discount"] = true
	}
	rec := createReviewWith(t, h, tok, method, body)
	var created reviewRequestView
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &created) != nil || created.ID == "" {
		t.Fatalf("purchase %d %s", rec.Code, rec.Body.String())
	}
	if method == "paypay" {
		var session string
		queryRowArgs(t, `SELECT checkout_session_id FROM review_payments WHERE request_id=$1`, []any{created.ID}, &session)
		if rec := stripeWebhook(t, h, testWebhookSecret, "checkout.session.completed", map[string]any{
			"id": session, "payment_status": "paid", "payment_intent": "pi_paypay_" + uuid.NewString(),
			"metadata": map[string]any{"kind": "review"},
		}); rec.Code != http.StatusOK {
			t.Fatalf("paypay webhook %d %s", rec.Code, rec.Body.String())
		}
	} else {
		authorizeReview(t, h, created.ID, "pi_card_"+uuid.NewString())
	}
	return created.ID, coachID, coachTok
}

func rbReturn(t *testing.T, h http.Handler, coachTok, requestID string) {
	t.Helper()
	if rec := doJSON(t, h, http.MethodPost, "/v1/coach/requests/"+requestID+"/start", coachTok, nil); rec.Code != 200 {
		t.Fatalf("start %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+requestID+"/response", coachTok, responseBody()); rec.Code != 200 {
		t.Fatalf("return %d %s", rec.Code, rec.Body.String())
	}
}

// rbOwner は起点購入を返却まで済ませ、紹介コードを返す。
func rbOwner(t *testing.T, h http.Handler, admin string) (uuid.UUID, string, string) {
	t.Helper()
	ownerID, owner := demoRequester(t, h, admin)
	req, _, coachTok := rbPurchase(t, h, admin, owner, "", false, "card", 0)
	rbReturn(t, h, coachTok, req)
	var code string
	queryRowArgs(t, `SELECT code FROM coaching_referral_codes WHERE owner_id=$1 AND closed_at IS NULL`, []any{ownerID}, &code)
	if len(code) != 6 {
		t.Fatalf("owner code %q", code)
	}
	return ownerID, owner, code
}

// rbFriend は友達の購入を返却まで済ませる（captureでpending grantが付く）。
func rbFriend(t *testing.T, h http.Handler, admin, code string) (uuid.UUID, string, string) {
	t.Helper()
	buyerID, buyer := demoRequester(t, h, admin)
	req, _, coachTok := rbPurchase(t, h, admin, buyer, code, false, "card", 0)
	rbReturn(t, h, coachTok, req)
	return buyerID, buyer, req
}

// rbGrant は紹介者×友達のgrantとクーポンの状態を返す。
func rbGrant(t *testing.T, referrer, buyer uuid.UUID) (grantID, couponID, grantStatus, coupon string) {
	t.Helper()
	queryRowArgs(t, `SELECT g.id::text, g.coaching_coupon_id::text, g.status, c.status
		FROM referral_grants g JOIN coaching_coupons c ON c.id=g.coaching_coupon_id
		WHERE g.referrer_id=$1 AND g.buyer_id=$2 ORDER BY g.created_at DESC LIMIT 1`,
		[]any{referrer, buyer}, &grantID, &couponID, &grantStatus, &coupon)
	return
}

// rbActivate は対象購入の期限を過去にして読み取りで有効化させる。
func rbActivate(t *testing.T, h http.Handler, ownerTok, requestID string) {
	t.Helper()
	execSQLArgs(t, `UPDATE review_requests SET due_at=now()-interval '1 hour' WHERE id=$1`, requestID)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me/coaching/coupons", ownerTok, nil); rec.Code != 200 {
		t.Fatalf("activate read %d %s", rec.Code, rec.Body.String())
	}
}

func rbOffset(t *testing.T, owner uuid.UUID, currency string) int {
	t.Helper()
	var bal int
	queryRowArgs(t, `SELECT COALESCE((SELECT balance_minor FROM referral_offsets WHERE owner_id=$1 AND currency=$2),0)`,
		[]any{owner, currency}, &bal)
	return bal
}

func rbDispute(t *testing.T, h http.Handler, event, disputeID, intent, status string, amount int) {
	t.Helper()
	if rec := stripeWebhook(t, h, testWebhookSecret, event, map[string]any{
		"id": disputeID, "amount": amount, "currency": "jpy", "status": status,
		"reason": "fraudulent", "payment_intent": intent,
	}); rec.Code != http.StatusOK {
		t.Fatalf("dispute %s %d %s", event, rec.Code, rec.Body.String())
	}
}

func rbIntentAmount(t *testing.T, requestID string) (string, int) {
	t.Helper()
	var intent string
	var amount int
	queryRowArgs(t, `SELECT payment_intent_id, amount_yen FROM review_payments WHERE request_id=$1`,
		[]any{requestID}, &intent, &amount)
	return intent, amount
}

// 履行前（PayPay確定・未返却）の全額返金で、カウントとpendingクーポンが
// 取り消され、紹介された方の初回資格が回復して再び20%割引が使える。
func TestReferralBothPreFulfillmentFullRefundRestoresFirstPurchase(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	ownerID, _, code := rbOwner(t, h, admin)
	buyerID, buyer := demoRequester(t, h, admin)

	req, _, _ := rbPurchase(t, h, admin, buyer, code, true, "paypay", 5000)
	var discount int
	queryRowArgs(t, `SELECT coupon_discount_yen FROM review_requests WHERE id=$1`, []any{req}, &discount)
	if discount != 1000 {
		t.Fatalf("first discount %d, want 1000", discount)
	}
	_, couponID, grantStatus, coupon := rbGrant(t, ownerID, buyerID)
	if grantStatus != "pending" || coupon != "pending" {
		t.Fatalf("grant before refund %s/%s", grantStatus, coupon)
	}
	// 履行前の全額返金（完了した返金の支払い状態遷移）。
	execSQLArgs(t, `UPDATE review_payments SET refunded_yen=amount_yen, status='refunded', refunded_at=now() WHERE request_id=$1`, req)
	if _, _, grantStatus, coupon = rbGrant(t, ownerID, buyerID); grantStatus != "canceled" || coupon != "canceled" {
		t.Fatalf("grant after refund %s/%s", grantStatus, coupon)
	}
	if n := scalar(t, `SELECT count(*) FROM coaching_referral_counts WHERE referrer_id=$1 AND buyer_id=$2 AND canceled_at IS NULL`, ownerID, buyerID); n != 0 {
		t.Fatalf("valid counts after refund %d", n)
	}
	_ = couponID
	// 初回資格が回復し、同じコードで再び20%割引＋pending付与になる。
	if !referralCheck(t, h, buyer, code) {
		t.Fatal("referral check not valid after pre-fulfillment refund")
	}
	req2, _, coachTok := rbPurchase(t, h, admin, buyer, code, true, "card", 5000)
	queryRowArgs(t, `SELECT coupon_discount_yen FROM review_requests WHERE id=$1`, []any{req2}, &discount)
	if discount != 1000 {
		t.Fatalf("restored discount %d, want 1000", discount)
	}
	rbReturn(t, h, coachTok, req2)
	if _, _, grantStatus, coupon = rbGrant(t, ownerID, buyerID); grantStatus != "available" || coupon != "unused" {
		t.Fatalf("grant after repurchase %s/%s", grantStatus, coupon)
	}
}

// 部分返金ではカウント・pendingを維持し初回も消費する。履行後の全額返金では
// pendingは取り消されるが初回は回復しない（別の紹介コードでも割引不可）。
func TestReferralBothPartialAndPostFulfillmentRefundKeepFirstConsumed(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	ownerID, _, code := rbOwner(t, h, admin)
	_, _, otherCode := rbOwner(t, h, admin)

	// 部分返金：pending維持・初回消費。
	buyer1ID, buyer1 := demoRequester(t, h, admin)
	req1, _, coachTok1 := rbPurchase(t, h, admin, buyer1, code, true, "card", 5000)
	rbReturn(t, h, coachTok1, req1)
	execSQLArgs(t, `UPDATE review_payments SET refunded_yen=100, status='partially_refunded' WHERE request_id=$1`, req1)
	if _, _, gs, cs := rbGrant(t, ownerID, buyer1ID); gs != "available" || cs != "unused" {
		t.Fatalf("grant after partial refund %s/%s", gs, cs)
	}
	if n := scalar(t, `SELECT count(*) FROM coaching_referral_counts WHERE referrer_id=$1 AND buyer_id=$2 AND canceled_at IS NULL`, ownerID, buyer1ID); n != 1 {
		t.Fatalf("valid counts after partial refund %d", n)
	}
	coachID, _ := onDutyCoach(t, h, admin)
	body := reviewBodyFor(t, h, buyer1)
	body["method"], body["requested_coach_id"] = "card", coachID
	body["referral_code"], body["referral_discount"] = otherCode, true
	if rec := createReviewWith(t, h, buyer1, "card", body); rec.Code == http.StatusCreated ||
		!strings.Contains(rec.Body.String(), "not_first_purchase") {
		t.Fatalf("discount after partial refund %d %s", rec.Code, rec.Body.String())
	}

	// 履行後全額返金：pending取消し・初回は回復しない。
	buyer2ID, buyer2 := demoRequester(t, h, admin)
	req2, _, coachTok2 := rbPurchase(t, h, admin, buyer2, code, true, "card", 5000)
	rbReturn(t, h, coachTok2, req2)
	execSQLArgs(t, `UPDATE review_payments SET refunded_yen=amount_yen, status='refunded', refunded_at=now() WHERE request_id=$1`, req2)
	if _, _, gs, cs := rbGrant(t, ownerID, buyer2ID); gs != "canceled" || cs != "canceled" {
		t.Fatalf("grant after post-fulfillment refund %s/%s", gs, cs)
	}
	body = reviewBodyFor(t, h, buyer2)
	body["method"], body["requested_coach_id"] = "card", coachID
	body["referral_code"], body["referral_discount"] = otherCode, true
	if rec := createReviewWith(t, h, buyer2, "card", body); rec.Code == http.StatusCreated ||
		!strings.Contains(rec.Body.String(), "not_first_purchase") {
		t.Fatalf("discount after post-fulfillment refund %d %s", rec.Code, rec.Body.String())
	}
}

// 期限切れの自動返金（PayPay確定・未返却で48時間期限超過）でpendingが取り消される。
func TestReferralBothExpiryAutoRefundCancelsPending(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, f := setupStripe(t)
	admin := adminToken(t, h)
	ownerID, _, code := rbOwner(t, h, admin)
	buyerID, buyer := demoRequester(t, h, admin)
	req, _, _ := rbPurchase(t, h, admin, buyer, code, false, "paypay", 0)
	if _, _, gs, cs := rbGrant(t, ownerID, buyerID); gs != "pending" || cs != "pending" {
		t.Fatalf("grant before expiry %s/%s", gs, cs)
	}
	execSQLArgs(t, `UPDATE review_requests SET due_at=now()-interval '1 minute' WHERE id=$1`, req)
	execSQLArgs(t, `UPDATE review_payments SET authorized_at=now()-interval '2 minutes' WHERE request_id=$1`, req)
	if rec := tick(t, h, "tick-secret"); rec.Code != 200 {
		t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
	}
	var reqStatus, payStatus string
	queryRowArgs(t, `SELECT r.status, p.status FROM review_requests r JOIN review_payments p ON p.request_id=r.id WHERE r.id=$1`,
		[]any{req}, &reqStatus, &payStatus)
	if reqStatus != "expired" || payStatus != "refunded" {
		t.Fatalf("after expiry tick request=%s payment=%s", reqStatus, payStatus)
	}
	if len(f.refundList()) == 0 {
		t.Fatal("auto refund was not sent to Stripe")
	}
	if _, _, gs, cs := rbGrant(t, ownerID, buyerID); gs != "canceled" || cs != "canceled" {
		t.Fatalf("grant after expiry refund %s/%s", gs, cs)
	}
	if n := scalar(t, `SELECT count(*) FROM coaching_referral_counts WHERE referrer_id=$1 AND buyer_id=$2 AND canceled_at IS NULL`, ownerID, buyerID); n != 0 {
		t.Fatalf("valid counts after expiry %d", n)
	}
}

// チャージバックでpendingが取り消され、運営勝ち（won）でpendingに戻り、
// その後通常どおり有効化できる。カウントも戻る。
func TestReferralBothChargebackPendingCanceledAndWonRestores(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	ownerID, owner, code := rbOwner(t, h, admin)
	buyerID, _, req := rbFriend(t, h, admin, code)
	intent, amount := rbIntentAmount(t, req)

	rbDispute(t, h, "charge.dispute.created", "dp_rb_pending", intent, "needs_response", amount)
	// 再送は冪等。
	rbDispute(t, h, "charge.dispute.created", "dp_rb_pending", intent, "needs_response", amount)
	if _, _, gs, cs := rbGrant(t, ownerID, buyerID); gs != "canceled" || cs != "canceled" {
		t.Fatalf("grant after dispute %s/%s", gs, cs)
	}
	if n := scalar(t, `SELECT count(*) FROM coaching_referral_counts WHERE referrer_id=$1 AND buyer_id=$2 AND canceled_at IS NULL`, ownerID, buyerID); n != 0 {
		t.Fatalf("valid counts after dispute %d", n)
	}
	rbDispute(t, h, "charge.dispute.closed", "dp_rb_pending", intent, "won", amount)
	rbDispute(t, h, "charge.dispute.closed", "dp_rb_pending", intent, "won", amount)
	// 返却済みなので、wonで戻った時点で有効化される（#2142）。
	if rec := doJSON(t, h, http.MethodGet, "/v1/me/coaching/coupons", owner, nil); rec.Code != 200 {
		t.Fatalf("coupons after won %d %s", rec.Code, rec.Body.String())
	}
	if _, _, gs, cs := rbGrant(t, ownerID, buyerID); gs != "available" || cs != "unused" {
		t.Fatalf("grant after won %s/%s", gs, cs)
	}
	if n := scalar(t, `SELECT count(*) FROM coaching_referral_counts WHERE referrer_id=$1 AND buyer_id=$2 AND canceled_at IS NULL`, ownerID, buyerID); n != 1 {
		t.Fatalf("valid counts after won %d", n)
	}
	rbActivate(t, h, owner, req)
	_, coupon, gs, cs := rbGrant(t, ownerID, buyerID)
	if gs != "available" || cs != "unused" {
		t.Fatalf("grant after activation %s/%s", gs, cs)
	}

	// 確保中にチャージバックされると戻し時に取り消され、wonで未使用に戻る。
	coachID, _ := onDutyCoach(t, h, admin)
	setStandardPrice(t, coachID, 5000)
	use, status, body := couponReview(t, h, owner, coachID, map[string]any{"coupon_id": coupon})
	if status != http.StatusCreated {
		t.Fatalf("reserve %d %s", status, body)
	}
	authorizeReview(t, h, use, "pi_card_"+uuid.NewString())
	rbDispute(t, h, "charge.dispute.created", "dp_rb_reserved", intent, "needs_response", amount)
	if got := couponStatus(t, coupon); got != "reserved" {
		t.Fatalf("dispute interrupted reservation: %s", got)
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+use+"/cancel", owner, nil); rec.Code != 200 {
		t.Fatalf("cancel %d %s", rec.Code, rec.Body.String())
	}
	if rec := tick(t, h, "tick-secret"); rec.Code != 200 {
		t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
	}
	if got := couponStatus(t, coupon); got != "canceled" {
		t.Fatalf("reserved coupon after release %s", got)
	}
	rbDispute(t, h, "charge.dispute.closed", "dp_rb_reserved", intent, "won", amount)
	if _, _, gs, cs = rbGrant(t, ownerID, buyerID); gs != "available" || cs != "unused" {
		t.Fatalf("grant after reserved won %s/%s", gs, cs)
	}
}

// チャージバックで未使用クーポンは取り消され、使用済みクーポンは相殺記録に
// なり、コーチ報酬は判定で回収対象になる。wonで相殺が戻り、未使用クーポンは
// 取消し期間ぶん有効期限が延びて復元する。
func TestReferralBothChargebackUsedOffsetEarningsAndWonRestore(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	ownerID, owner, code := rbOwner(t, h, admin)

	// 友達1：grantを有効化して紹介者が使い切る（¥5,000の20%=¥1,000割引）。
	buyer1ID, _, req1 := rbFriend(t, h, admin, code)
	rbActivate(t, h, owner, req1)
	_, coupon1, _, _ := rbGrant(t, ownerID, buyer1ID)
	coachID, coachTok := onDutyCoach(t, h, admin)
	setStandardPrice(t, coachID, 5000)
	useReq, status, body := couponReview(t, h, owner, coachID, map[string]any{"coupon_id": coupon1})
	if status != http.StatusCreated || !strings.Contains(body, `"coupon_discount_yen":1000`) {
		t.Fatalf("use coupon %d %s", status, body)
	}
	authorizeReview(t, h, useReq, "pi_card_"+uuid.NewString())
	rbReturn(t, h, coachTok, useReq)
	if got := couponStatus(t, coupon1); got != "used" {
		t.Fatalf("coupon1 after use %s", got)
	}

	// 友達2：grantを有効化して未使用のまま置く。期限は残り10日に寄せる。
	buyer2ID, _, req2 := rbFriend(t, h, admin, code)
	rbActivate(t, h, owner, req2)
	_, coupon2, _, _ := rbGrant(t, ownerID, buyer2ID)
	execSQLArgs(t, `UPDATE coaching_coupons SET expires_at=now()+interval '10 days' WHERE id=$1`, coupon2)

	// 報酬を記録してから両購入にチャージバック。
	if rec := tick(t, h, "tick-secret"); rec.Code != 200 {
		t.Fatalf("tick earnings %d %s", rec.Code, rec.Body.String())
	}
	intent1, amount1 := rbIntentAmount(t, req1)
	intent2, amount2 := rbIntentAmount(t, req2)
	rbDispute(t, h, "charge.dispute.created", "dp_rb_used", intent1, "lost", amount1)
	rbDispute(t, h, "charge.dispute.created", "dp_rb_unused", intent2, "lost", amount2)

	if _, _, gs, cs := rbGrant(t, ownerID, buyer1ID); gs != "canceled" || cs != "used" {
		t.Fatalf("used grant after dispute %s/%s", gs, cs)
	}
	if got := rbOffset(t, ownerID, "JPY"); got != 1000 {
		t.Fatalf("offset after used dispute %d, want 1000", got)
	}
	if _, _, gs, cs := rbGrant(t, ownerID, buyer2ID); gs != "canceled" || cs != "canceled" {
		t.Fatalf("unused grant after dispute %s/%s", gs, cs)
	}

	// コーチ報酬回収：lost判定（コーチ起因）で報酬全額が相殺台帳に積まれる。
	var earning int
	queryRowArgs(t, `SELECT amount_yen FROM coach_earnings WHERE review_request_id=$1`, []any{req1}, &earning)
	if earning <= 0 {
		t.Fatalf("earning %d", earning)
	}
	rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/fraud/disputes/dp_rb_used/determination", admin,
		map[string]any{"responsible": true, "reason": "チャージバック確定のため"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("determination %d %s", rec.Code, rec.Body.String())
	}
	if n := scalar(t, `SELECT COALESCE(sum(amount_yen),0) FROM coach_refund_adjustments WHERE kind='chargeback_offset'`); n != earning {
		t.Fatalf("chargeback offset %d, want earning %d", n, earning)
	}

	// 取消しから3日たってwon：相殺は戻り、未使用クーポンの期限は約3日延びる。
	execSQLArgs(t, `UPDATE referral_grants SET chargeback_canceled_at=now()-interval '3 days'
		WHERE referrer_id=$1 AND chargeback_canceled_at IS NOT NULL`, ownerID)
	rbDispute(t, h, "charge.dispute.closed", "dp_rb_used", intent1, "won", amount1)
	rbDispute(t, h, "charge.dispute.closed", "dp_rb_unused", intent2, "won", amount2)
	if got := rbOffset(t, ownerID, "JPY"); got != 0 {
		t.Fatalf("offset after won %d, want 0", got)
	}
	if _, _, gs, cs := rbGrant(t, ownerID, buyer1ID); gs != "available" || cs != "used" {
		t.Fatalf("used grant after won %s/%s", gs, cs)
	}
	if _, _, gs, cs := rbGrant(t, ownerID, buyer2ID); gs != "available" || cs != "unused" {
		t.Fatalf("unused grant after won %s/%s", gs, cs)
	}
	var extended bool
	queryRowArgs(t, `SELECT expires_at > now()+interval '12 days' AND expires_at < now()+interval '14 days'
		FROM coaching_coupons WHERE id=$1`, []any{coupon2}, &extended)
	if !extended {
		t.Fatal("coupon expiry was not extended by the chargeback period")
	}
	if n := scalar(t, `SELECT count(*) FROM coaching_referral_counts WHERE referrer_id=$1 AND canceled_at IS NULL`, ownerID); n != 2 {
		t.Fatalf("valid counts after won %d, want 2", n)
	}
}

// 相殺残高は次回クーポン使用時に割引額から差し引かれ、残高が割引額以上なら
// 割引0でクーポンを消費して残りが繰り越される。通貨ごとに記録される。
func TestReferralBothOffsetAppliedOnCouponUse(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	ownerID, owner, code := rbOwner(t, h, admin)
	buyer1ID, _, req1 := rbFriend(t, h, admin, code)
	buyer2ID, _, req2 := rbFriend(t, h, admin, code)
	rbActivate(t, h, owner, req1)
	rbActivate(t, h, owner, req2)
	_, coupon1, _, _ := rbGrant(t, ownerID, buyer1ID)
	_, coupon2, _, _ := rbGrant(t, ownerID, buyer2ID)

	execSQLArgs(t, `SELECT referral_offset_apply($1::uuid,'JPY',300,'test','rb-offset-jpy-'||$1::text)`, ownerID)
	execSQLArgs(t, `SELECT referral_offset_apply($1::uuid,'USD',777,'test','rb-offset-usd-'||$1::text)`, ownerID)

	coachID, coachTok := onDutyCoach(t, h, admin)
	setStandardPrice(t, coachID, 5000)
	// 割引¥1,000 - 相殺¥300 = 実割引¥700。
	use1, status, body := couponReview(t, h, owner, coachID, map[string]any{"coupon_id": coupon1})
	if status != http.StatusCreated || !strings.Contains(body, `"coupon_discount_yen":700`) ||
		!strings.Contains(body, `"cash_price_yen":4300`) {
		t.Fatalf("offset use %d %s", status, body)
	}
	var gross, applied int
	queryRowArgs(t, `SELECT discount_gross_yen, offset_applied_yen FROM review_requests WHERE id=$1`,
		[]any{use1}, &gross, &applied)
	if gross != 1000 || applied != 300 {
		t.Fatalf("snapshot gross=%d applied=%d", gross, applied)
	}
	if rbOffset(t, ownerID, "JPY") != 0 || rbOffset(t, ownerID, "USD") != 777 {
		t.Fatalf("balances JPY=%d USD=%d", rbOffset(t, ownerID, "JPY"), rbOffset(t, ownerID, "USD"))
	}
	authorizeReview(t, h, use1, "pi_card_"+uuid.NewString())
	rbReturn(t, h, coachTok, use1)

	// 相殺¥1,500 >= 割引¥1,000：実割引0で消費し、¥500が繰り越される。
	execSQLArgs(t, `SELECT referral_offset_apply($1::uuid,'JPY',1500,'test','rb-offset-jpy2-'||$1::text)`, ownerID)
	use2, status, body := couponReview(t, h, owner, coachID, map[string]any{"coupon_id": coupon2})
	if status != http.StatusCreated || !strings.Contains(body, `"coupon_discount_yen":0`) ||
		!strings.Contains(body, `"cash_price_yen":5000`) {
		t.Fatalf("full offset use %d %s", status, body)
	}
	queryRowArgs(t, `SELECT discount_gross_yen, offset_applied_yen FROM review_requests WHERE id=$1`,
		[]any{use2}, &gross, &applied)
	if gross != 1000 || applied != 1000 {
		t.Fatalf("snapshot2 gross=%d applied=%d", gross, applied)
	}
	if rbOffset(t, ownerID, "JPY") != 500 || rbOffset(t, ownerID, "USD") != 777 {
		t.Fatalf("balances2 JPY=%d USD=%d", rbOffset(t, ownerID, "JPY"), rbOffset(t, ownerID, "USD"))
	}
	authorizeReview(t, h, use2, "pi_card_"+uuid.NewString())
	rbReturn(t, h, coachTok, use2)
	if got := couponStatus(t, coupon2); got != "used" {
		t.Fatalf("coupon2 after zero-discount use %s", got)
	}
	// クーポン画面APIでも通貨ごとに分かれて出る。
	if rec := doJSON(t, h, http.MethodGet, "/v1/me/coaching/coupons", owner, nil); rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"offset_yen":500`) ||
		!strings.Contains(rec.Body.String(), `"offset_usd_cents":777`) {
		t.Fatalf("coupons offset view %d %s", rec.Code, rec.Body.String())
	}
}

// 確保中20%クーポンは、キャンセルで未使用に戻って同じ20%で使え、
// 対象購入の返金で取消し待ちになったものは戻し時に取り消され、
// コーチ期限切れ＋クーポン期限切れでは20%のまま出し直される。
func TestReferralBothReservedCouponReleaseCancelReissue(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	ownerID, owner, code := rbOwner(t, h, admin)
	buyerID, _, req := rbFriend(t, h, admin, code)
	rbActivate(t, h, owner, req)
	_, coupon, _, _ := rbGrant(t, ownerID, buyerID)
	coachID, _ := onDutyCoach(t, h, admin)
	setStandardPrice(t, coachID, 5000)

	// 戻し：確保→キャンセル→tickで未使用に戻り、20%のまま再び確保できる。
	use1, status, body := couponReview(t, h, owner, coachID, map[string]any{"coupon_id": coupon})
	if status != http.StatusCreated || !strings.Contains(body, `"coupon_discount_yen":1000`) {
		t.Fatalf("reserve %d %s", status, body)
	}
	authorizeReview(t, h, use1, "pi_card_"+uuid.NewString())
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+use1+"/cancel", owner, nil); rec.Code != 200 {
		t.Fatalf("cancel %d %s", rec.Code, rec.Body.String())
	}
	if rec := tick(t, h, "tick-secret"); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"coupons_released":1`) {
		t.Fatalf("tick release %d %s", rec.Code, rec.Body.String())
	}
	var percent int
	queryRowArgs(t, `SELECT discount_percent FROM coaching_coupons WHERE id=$1`, []any{coupon}, &percent)
	if couponStatus(t, coupon) != "unused" || percent != 20 {
		t.Fatalf("released coupon %s %d%%", couponStatus(t, coupon), percent)
	}

	// 取消し：再確保中に友達購入が全額返金されると、確保は中断されず
	// 戻し時に取り消される。
	use2, status, body := couponReview(t, h, owner, coachID, map[string]any{"coupon_id": coupon})
	if status != http.StatusCreated {
		t.Fatalf("reserve again %d %s", status, body)
	}
	authorizeReview(t, h, use2, "pi_card_"+uuid.NewString())
	execSQLArgs(t, `UPDATE review_payments SET refunded_yen=amount_yen, status='refunded', refunded_at=now() WHERE request_id=$1`, req)
	if got := couponStatus(t, coupon); got != "reserved" {
		t.Fatalf("refund interrupted reservation: %s", got)
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+use2+"/cancel", owner, nil); rec.Code != 200 {
		t.Fatalf("cancel2 %d %s", rec.Code, rec.Body.String())
	}
	if rec := tick(t, h, "tick-secret"); rec.Code != 200 {
		t.Fatalf("tick cancel %d %s", rec.Code, rec.Body.String())
	}
	if got := couponStatus(t, coupon); got != "canceled" {
		t.Fatalf("coupon after release-cancel %s", got)
	}
	if _, _, gs, _ := rbGrant(t, ownerID, buyerID); gs != "canceled" {
		t.Fatalf("grant after release-cancel %s", gs)
	}

	// 出し直し：別の20%クーポンを確保し、コーチ期限切れ＋クーポン期限切れで
	// 20%・6か月の新しい1枚が出し直される。
	buyer2ID, _, req2 := rbFriend(t, h, admin, code)
	rbActivate(t, h, owner, req2)
	_, coupon2, _, _ := rbGrant(t, ownerID, buyer2ID)
	coach2ID, _ := onDutyCoach(t, h, admin)
	setStandardPrice(t, coach2ID, 5000)
	use3, status, body := couponReview(t, h, owner, coach2ID, map[string]any{"coupon_id": coupon2})
	if status != http.StatusCreated {
		t.Fatalf("reserve3 %d %s", status, body)
	}
	authorizeReview(t, h, use3, "pi_card_"+uuid.NewString())
	execSQLArgs(t, `UPDATE review_requests SET due_at=now()-interval '1 minute' WHERE id=$1`, use3)
	execSQLArgs(t, `UPDATE coaching_coupons SET expires_at=now()-interval '1 minute' WHERE id=$1`, coupon2)
	if rec := tick(t, h, "tick-secret"); rec.Code != 200 {
		t.Fatalf("tick reissue %d %s", rec.Code, rec.Body.String())
	}
	if got := couponStatus(t, coupon2); got != "expired" {
		t.Fatalf("old coupon %s", got)
	}
	var reissued bool
	queryRowArgs(t, `SELECT discount_percent=20 AND amount_yen=0 AND expires_at>now()+interval '5 months'
		FROM coaching_coupons WHERE owner_id=$1 AND source='reissue' AND status='unused'`,
		[]any{ownerID}, &reissued)
	if !reissued {
		t.Fatal("20% coupon was not reissued at 20% for 6 months")
	}
}

// 有効化は履行完了（返却）だけでよい（#2142）。期限を過ぎても未履行なら
// 読み取り・tick・使用のどれでも使えず、履行後は期限前でも定期処理を待たず
// 使用時点で有効化が追いつく。tickでも期限前に有効化する。
func TestReferralBothActivationTiming(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	ownerID, owner, code := rbOwner(t, h, admin)

	// PayPay確定・未履行：期限を過ぎてもpendingのまま使えない。
	buyerID, buyer := demoRequester(t, h, admin)
	req, _, coachTok := rbPurchase(t, h, admin, buyer, code, false, "paypay", 0)
	_, coupon, gs, cs := rbGrant(t, ownerID, buyerID)
	if gs != "pending" || cs != "pending" {
		t.Fatalf("grant %s/%s", gs, cs)
	}
	execSQLArgs(t, `UPDATE review_requests SET due_at=now()-interval '1 hour' WHERE id=$1`, req)
	coachID, _ := onDutyCoach(t, h, admin)
	setStandardPrice(t, coachID, 5000)
	if _, status, body := couponReview(t, h, owner, coachID, map[string]any{"coupon_id": coupon}); status == http.StatusCreated {
		t.Fatalf("pending coupon usable before fulfillment: %d %s", status, body)
	}
	if rec := doJSON(t, h, http.MethodGet, "/v1/me/coaching/coupons", owner, nil); rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"pending"`) {
		t.Fatalf("coupons view %d %s", rec.Code, rec.Body.String())
	}
	if _, _, gs, cs = rbGrant(t, ownerID, buyerID); gs != "pending" || cs != "pending" {
		t.Fatalf("grant activated before fulfillment %s/%s", gs, cs)
	}
	// 履行完了後は、読み取りもtickも挟まず使用時点で有効化が追いつく。
	// 返却操作は期限内に行い、期限前のまま使用時点で有効化が追いつく。
	execSQLArgs(t, `UPDATE review_requests SET due_at=now()+interval '1 hour' WHERE id=$1`, req)
	rbReturn(t, h, coachTok, req)
	use, status, body := couponReview(t, h, owner, coachID, map[string]any{"coupon_id": coupon})
	if status != http.StatusCreated || !strings.Contains(body, `"coupon_discount_yen":1000`) {
		t.Fatalf("use-time activation %d %s", status, body)
	}
	if got := couponStatus(t, coupon); got != "reserved" {
		t.Fatalf("coupon after use-time activation %s (request %s)", got, use)
	}

	// 履行済みなら期限判定前でもtickで有効化する（#2142）。
	buyer2ID, _, req2 := rbFriend(t, h, admin, code)
	_, coupon2, _, _ := rbGrant(t, ownerID, buyer2ID)
	execSQLArgs(t, `UPDATE review_requests SET due_at=now()+interval '1 hour' WHERE id=$1`, req2)
	if rec := tick(t, h, "tick-secret"); rec.Code != 200 {
		t.Fatalf("tick before due %d %s", rec.Code, rec.Body.String())
	}
	if _, _, gs, cs = rbGrant(t, ownerID, buyer2ID); gs != "available" || cs != "unused" {
		t.Fatalf("grant after tick activation %s/%s", gs, cs)
	}
	var expiryOK bool
	queryRowArgs(t, `SELECT expires_at>now()+interval '5 months' AND expires_at<now()+interval '7 months'
		FROM coaching_coupons WHERE id=$1`, []any{coupon2}, &expiryOK)
	if !expiryOK {
		t.Fatal("activated coupon expiry is not about 6 months")
	}
}

// プレミアムでも紹介コード割引とクーポンの重ねがけはAPIで断る
// （スタンダードは TestReferralBoth20OffDiscountAndGrant で固定済み）。
func TestReferralBothPremiumStackingRejected(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	_, _, code := rbOwner(t, h, admin)
	buyerID, buyer := demoRequester(t, h, admin)
	coachID, _ := onDutyCoach(t, h, admin)
	setPremiumPrice(t, coachID, 10000)
	body := premiumBody(t, h, buyer, coachID, g("race", 1))
	body["referral_code"] = code
	body["referral_discount"] = true
	body["use_coupon"] = true
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", buyer, body)
	if rec.Code == http.StatusCreated || !strings.Contains(rec.Body.String(), "discount_stacking_not_allowed") {
		t.Fatalf("premium stacking %d %s", rec.Code, rec.Body.String())
	}
	if n := scalar(t, `SELECT count(*) FROM review_requests WHERE requester_id=$1`, buyerID); n != 0 {
		t.Fatalf("stacked premium request was kept: %d", n)
	}
}

// 発行済み25%OFF・固定額クーポンは発行時条件のまま使える
// （25%は最低額なしで25%、固定額は額面どおり・3,000円以上）。
func TestReferralBothLegacyCouponTermsKept(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	userID, user := demoRequester(t, h, admin)
	coachID, _ := onDutyCoach(t, h, admin)

	legacy25 := uuid.New()
	execSQLArgs(t, `INSERT INTO coaching_coupons (id, owner_id, source, amount_yen, discount_percent, expires_at)
		VALUES ($1, $2, 'referral', 0, 25, now()+interval '6 months')`, legacy25, userID)
	setStandardPrice(t, coachID, 1000)
	if _, status, body := couponReview(t, h, user, coachID, map[string]any{"coupon_id": legacy25.String()}); status != http.StatusCreated ||
		!strings.Contains(body, `"coupon_discount_yen":250`) || !strings.Contains(body, `"cash_price_yen":750`) {
		t.Fatalf("legacy 25%% use %d %s", status, body)
	}

	fixed := grantTestCoupon(t, userID, "6 months") // ¥2,000固定額
	setStandardPrice(t, coachID, 2999)
	if _, status, body := couponReview(t, h, user, coachID, map[string]any{"coupon_id": fixed}); status == http.StatusCreated {
		t.Fatalf("fixed coupon usable below minimum: %d %s", status, body)
	}
	setStandardPrice(t, coachID, 3000)
	if _, status, body := couponReview(t, h, user, coachID, map[string]any{"coupon_id": fixed}); status != http.StatusCreated ||
		!strings.Contains(body, `"coupon_discount_yen":2000`) || !strings.Contains(body, `"cash_price_yen":1000`) {
		t.Fatalf("legacy fixed use %d %s", status, body)
	}
}

// #2485 円のカード払いが仮押さえ中（authorized・captured_at 空）の1件目があると、
// 2件目は紹介コード20%割引の初回にならない（スタンダード・プレミアム両方）。
// 仮押さえが取り消し・失効で外れたら、初回に戻って割引が使える。
func TestReferralBothAuthorizedJPYPaymentConsumesFirstPurchase(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	_, _, code := rbOwner(t, h, admin)
	buyerID, buyer := demoRequester(t, h, admin)

	// 購入実績ゼロなら初回として割引が使える（従来どおり）。
	if !referralCheck(t, h, buyer, code) {
		t.Fatal("referral check not valid before any purchase")
	}

	// 1件目を定価のカード払いで申し込み、仮押さえのまま返却を待つ。
	req1, _, _ := rbPurchase(t, h, admin, buyer, "", false, "card", 5000)
	var payStatus string
	var captured bool
	queryRowArgs(t, `SELECT status, captured_at IS NOT NULL FROM review_payments WHERE request_id=$1`, []any{req1}, &payStatus, &captured)
	if payStatus != "authorized" || captured {
		t.Fatalf("first payment %s captured=%v, want authorized and not captured", payStatus, captured)
	}
	if referralCheck(t, h, buyer, code) {
		t.Fatal("referral check valid while the first JPY payment is authorized")
	}

	// スタンダード：2件目に紹介コード割引を付けても通らない。
	coachID, _ := onDutyCoach(t, h, admin)
	setStandardPrice(t, coachID, 5000)
	body := reviewBodyFor(t, h, buyer)
	body["method"], body["requested_coach_id"] = "card", coachID
	body["referral_code"], body["referral_discount"] = code, true
	if rec := createReviewWith(t, h, buyer, "card", body); rec.Code == http.StatusCreated ||
		!strings.Contains(rec.Body.String(), "not_first_purchase") {
		t.Fatalf("standard discount while authorized %d %s", rec.Code, rec.Body.String())
	}

	// プレミアム：同じく通らない。
	setPremiumPrice(t, coachID, 10000)
	pbody := premiumBody(t, h, buyer, coachID, g("race", 1))
	pbody["referral_code"], pbody["referral_discount"] = code, true
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", buyer, pbody); rec.Code == http.StatusCreated ||
		!strings.Contains(rec.Body.String(), "not_first_purchase") {
		t.Fatalf("premium discount while authorized %d %s", rec.Code, rec.Body.String())
	}
	if n := scalar(t, `SELECT count(*) FROM review_requests WHERE requester_id=$1 AND discount_kind='referral_code'`, buyerID); n != 0 {
		t.Fatalf("referral discounted requests kept while authorized: %d", n)
	}

	// 仮押さえが Stripe で取り消された（失効）→ 支払いは数から外れ、初回に戻る。
	var intent string
	queryRowArgs(t, `SELECT payment_intent_id FROM review_payments WHERE request_id=$1`, []any{req1}, &intent)
	if rec := stripeWebhook(t, h, testWebhookSecret, "payment_intent.canceled", map[string]any{
		"id": intent, "object": "payment_intent", "status": "canceled",
	}); rec.Code != http.StatusOK {
		t.Fatalf("payment_intent.canceled %d %s", rec.Code, rec.Body.String())
	}
	queryRowArgs(t, `SELECT status FROM review_payments WHERE request_id=$1`, []any{req1}, &payStatus)
	if payStatus != "canceled" {
		t.Fatalf("first payment after cancel %s", payStatus)
	}
	if !referralCheck(t, h, buyer, code) {
		t.Fatal("referral check not valid after the authorization was canceled")
	}
	req2, _, _ := rbPurchase(t, h, admin, buyer, code, true, "card", 5000)
	var discount int
	queryRowArgs(t, `SELECT coupon_discount_yen FROM review_requests WHERE id=$1`, []any{req2}, &discount)
	if discount != 1000 {
		t.Fatalf("discount after canceled authorization %d, want 1000", discount)
	}
}
