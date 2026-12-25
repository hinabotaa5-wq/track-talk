package httpx_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/internal/httpx"
)

// allowPayPayForTest は、このテストの間だけ、動画添削とその追加相談の支払い方法に PayPay を戻す。
// 今は PayPay を受け付けていないが、その場で払い・目安を過ぎたら返金する経路は残しているので、
// 再び使えるようにした時に備えてテストで確かめ続ける。
func allowPayPayForTest(t *testing.T) {
	t.Helper()
	t.Cleanup(httpx.SetReviewPaymentMethodsForTest([]string{"card", "paypay"}))
}

// createReviewWith は、依頼を送る。PayPay を選んだときは、この1回の申込みの間だけ PayPay を受け付ける。
// 後の支払い画面の作り直しなどでも PayPay を使うテストは、allowPayPayForTest でテスト全体を通して受け付ける。
func createReviewWith(t *testing.T, h http.Handler, tu, method string, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	if method == "paypay" {
		defer httpx.SetReviewPaymentMethodsForTest([]string{"card", "paypay"})()
	}
	return doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, body)
}

// paidReview は、支払い方法を選んで依頼を送り、Stripe から支払いが届いたところまで進める。
// PayPay を選んだときは、この申込みの間だけ PayPay を受け付ける（PayPay を受け付けていた時の経路を確かめるため）。
func paidReview(t *testing.T, h http.Handler, tu, method, intent string) string {
	t.Helper()
	body := reviewBodyFor(t, h, tu)
	body["method"] = method
	rec := createReviewWith(t, h, tu, method, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		reviewRequestView
		CheckoutURL string `json:"checkout_url"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if created.Status != "awaiting_payment" || created.CheckoutURL == "" {
		t.Fatalf("created %+v", created)
	}
	status := "paid"
	if method == "card" {
		status = "unpaid" // 仮押さえのときは unpaid のまま届く。
	}
	var session string
	queryRowArgs(t, `SELECT checkout_session_id FROM review_payments WHERE request_id = $1`, []any{created.ID}, &session)
	rec = stripeWebhook(t, h, testWebhookSecret, "checkout.session.completed", map[string]any{
		"id": session, "payment_status": status, "payment_intent": intent, "metadata": map[string]any{"kind": "review"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("webhook %d %s", rec.Code, rec.Body.String())
	}
	return created.ID
}

// cardReview は、カードで申し込み、仮押さえが届いたところまで進める。
func cardReview(t *testing.T, h http.Handler, tu string) string {
	t.Helper()
	return paidReview(t, h, tu, "card", "pi_card_"+uuid.NewString())
}

func reviewPaymentStatus(t *testing.T, id string) string {
	t.Helper()
	var status string
	queryRowArgs(t, `SELECT status FROM review_payments WHERE request_id = $1 AND status <> 'pending'`, []any{id}, &status)
	return status
}

func TestReviewPaymentCapturedOnReturn(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, f := setupStripe(t)
	tadmin := adminToken(t, h)
	_, tc := onDutyCoach(t, h, tadmin)
	_, tu := demoRequester(t, h, tadmin)

	rec := doJSON(t, h, http.MethodGet, "/v1/coaching/estimate?tier=coach&event=100m", tu, nil)
	if !strings.Contains(rec.Body.String(), `"payments":true`) || !strings.Contains(rec.Body.String(), `"price_yen":1000`) {
		t.Fatalf("estimate %s", rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, reviewBodyFor(t, h, tu)); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"method"`) {
		t.Fatalf("no method %d %s", rec.Code, rec.Body.String())
	}

	id := paidReview(t, h, tu, "card", "pi_card_1")
	form := f.lastSession()
	if form.Get("payment_method_types[0]") != "card" || form.Get("payment_intent_data[capture_method]") != "manual" ||
		form.Get("managed_payments[enabled]") != "false" ||
		form.Get("line_items[0][price_data][unit_amount]") != "1000" || form.Get("metadata[kind]") != "review" ||
		form.Get("success_url") != "https://web.test/coaching/requests/"+id+"?paid=1" {
		t.Fatalf("session %v", form)
	}
	if reviewPaymentStatus(t, id) != "authorized" {
		t.Fatalf("authorized %s", reviewPaymentStatus(t, id))
	}
	// 支払いが届いたので、コーチに打診される。
	offers := coachRequests(t, h, tc).Reviewing
	if len(offers) != 1 || offers[0].ID != id {
		t.Fatalf("offers %+v", offers)
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coach/requests/"+offers[0].ID+"/start", tc, nil); rec.Code != http.StatusOK {
		t.Fatalf("accept %d", rec.Code)
	}
	if captured, _ := f.calls(); len(captured) != 0 {
		t.Fatalf("captured before return %v", captured)
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, responseBody()); rec.Code != http.StatusOK {
		t.Fatalf("response %d %s", rec.Code, rec.Body.String())
	}
	// 返却で確定する。
	if captured, _ := f.calls(); len(captured) != 1 || captured[0] != "pi_card_1" {
		t.Fatalf("captured %v", captured)
	}
	rec = doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+id, tu, nil)
	if !strings.Contains(rec.Body.String(), `"payment":{"amount_yen":1000`) || !strings.Contains(rec.Body.String(), `"status":"captured"`) {
		t.Fatalf("detail %s", rec.Body.String())
	}
}

func TestReviewPaymentReleasedWhenOverdue(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, f := setupStripe(t)
	tadmin := adminToken(t, h)
	_, tu := demoRequester(t, h, tadmin)

	// 受付中のコーチがいないので、どちらも待ち行列で止まる。
	card := paidReview(t, h, tu, "card", "pi_card_2")
	paypay := paidReview(t, h, tu, "paypay", "pi_paypay_2")
	if reviewPaymentStatus(t, paypay) != "captured" {
		t.Fatalf("paypay %s", reviewPaymentStatus(t, paypay))
	}
	// 払わないまま閉じた依頼。
	body := reviewBodyFor(t, h, tu)
	body["method"] = "card"
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, body)
	var unpaid reviewRequestView
	_ = json.Unmarshal(rec.Body.Bytes(), &unpaid)
	// 今は PayPay を受け付けないので、支払い画面の作り直しでも PayPay は断る。
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+unpaid.ID+"/checkout", tu, map[string]any{"method": "paypay", "guardian_email": "parent@example.org", "guardian_permission": true}); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"method"`) {
		t.Fatalf("paypay checkout must be rejected %d %s", rec.Code, rec.Body.String())
	}
	// 以下は PayPay を再び使えるようにした時のふるまい。
	allowPayPayForTest(t)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+unpaid.ID+"/checkout", tu, map[string]any{"method": "paypay", "guardian_email": "parent@example.org", "guardian_permission": true}); rec.Code != http.StatusOK {
		t.Fatalf("checkout again %d %s", rec.Code, rec.Body.String())
	}

	execSQLArgs(t, `UPDATE review_requests SET due_at = now() - interval '1 minute' WHERE id = ANY($1::uuid[])`, []string{card, paypay})
	execSQLArgs(t, `UPDATE review_payments SET authorized_at = now() - interval '2 minutes' WHERE request_id = ANY($1::uuid[])`, []string{card, paypay})
	execSQLArgs(t, `UPDATE review_requests SET created_at = now() - interval '3 hours' WHERE id = $1`, unpaid.ID)
	if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"review_payments_released":2`) {
		t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
	}
	if _, canceled := f.calls(); len(canceled) != 1 || canceled[0] != "pi_card_2" {
		t.Fatalf("canceled %v", canceled)
	}
	refunds := f.refundList()
	if len(refunds) != 1 || refunds[0].Get("payment_intent") != "pi_paypay_2" || refunds[0].Get("amount") != "1000" {
		t.Fatalf("refunds %v", refunds)
	}
	if reviewPaymentStatus(t, card) != "canceled" || reviewPaymentStatus(t, paypay) != "refunded" {
		t.Fatalf("statuses %s %s", reviewPaymentStatus(t, card), reviewPaymentStatus(t, paypay))
	}
	if rec := doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+unpaid.ID, tu, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("unpaid request should be gone %d", rec.Code)
	}

	// 目安を過ぎてから届いた支払いは、始めずに取り消す。
	late := reviewBodyFor(t, h, tu)
	late["method"] = "card"
	rec = doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, late)
	var lateReq reviewRequestView
	_ = json.Unmarshal(rec.Body.Bytes(), &lateReq)
	execSQLArgs(t, `UPDATE review_requests SET due_at = now() - interval '1 minute' WHERE id = $1`, lateReq.ID)
	var session string
	queryRowArgs(t, `SELECT checkout_session_id FROM review_payments WHERE request_id = $1`, []any{lateReq.ID}, &session)
	stripeWebhook(t, h, testWebhookSecret, "checkout.session.completed", map[string]any{
		"id": session, "payment_status": "unpaid", "payment_intent": "pi_card_late", "metadata": map[string]any{"kind": "review"},
	})
	if _, canceled := f.calls(); len(canceled) != 2 || canceled[1] != "pi_card_late" {
		t.Fatalf("late canceled %v", canceled)
	}
}

// 退会すると依頼が消える。確定していない代金があるあいだは退会させず、返却済みで確定した代金は退会しても返金しない。
func TestWithdrawKeepsSettledReviewPayment(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, f := setupStripe(t)
	tadmin := adminToken(t, h)
	_, tu := demoRequester(t, h, tadmin)
	confirm := map[string]string{"confirm": "退会する"}

	id := paidReview(t, withSource(h, "dm"), tu, "paypay", "pi_paypay_withdraw")
	if rec := doJSON(t, h, http.MethodDelete, "/v1/me", tu, confirm); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "review_in_progress") {
		t.Fatalf("withdraw before return %d %s", rec.Code, rec.Body.String())
	}

	execSQLArgs(t, `UPDATE review_requests SET status = 'returned', returned_at = now() WHERE id = $1`, id)
	execSQLArgs(t, `UPDATE review_payments SET authorized_at = now() - interval '2 minutes' WHERE request_id = $1`, id)
	if rec := doJSON(t, h, http.MethodDelete, "/v1/me", tu, confirm); rec.Code != http.StatusOK {
		t.Fatalf("withdraw after return %d %s", rec.Code, rec.Body.String())
	}
	if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK {
		t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
	}
	if refunds := f.refundList(); len(refunds) != 0 {
		t.Fatalf("settled payment refunded %v", refunds)
	}
	assertPurchaseSource(t, "SELECT s.source FROM purchase_sources s JOIN review_payments p ON p.id=s.payment_id WHERE p.payment_intent_id=$1 AND p.payer_id IS NULL", "pi_paypay_withdraw", "dm")
}

// 1本の依頼に二重の支払いがあったら、返却のあとでも最初の1本だけを確定し、残りは取り消す。
func TestReviewPaymentDuplicateAfterReturn(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, f := setupStripe(t)
	tadmin := adminToken(t, h)
	_, tu := demoRequester(t, h, tadmin)
	id := paidReview(t, h, tu, "card", "pi_card_first")
	execSQLArgs(t, `INSERT INTO review_payments (id, request_id, payer_id, method, amount_yen, checkout_session_id, checkout_url,
			session_expires_at, payment_intent_id, status, authorized_at)
		SELECT gen_random_uuid(), request_id, payer_id, method, amount_yen, 'cs_second', checkout_url,
			session_expires_at, 'pi_card_second', 'authorized', now()
		FROM review_payments WHERE request_id = $1 AND status = 'authorized'`, id)
	execSQLArgs(t, `UPDATE review_payments SET authorized_at = authorized_at - interval '5 minutes' WHERE payment_intent_id = 'pi_card_first'`)
	execSQLArgs(t, `UPDATE review_payments SET authorized_at = authorized_at - interval '2 minutes' WHERE payment_intent_id = 'pi_card_second'`)
	execSQLArgs(t, `UPDATE review_requests SET status = 'returned', returned_at = now() WHERE id = $1`, id)
	if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK {
		t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
	}
	captured, canceled := f.calls()
	if len(captured) != 1 || captured[0] != "pi_card_first" || len(canceled) != 1 || canceled[0] != "pi_card_second" {
		t.Fatalf("captured %v canceled %v", captured, canceled)
	}
}

// Stripe が断り続ける支払いが50件以上たまっても、ほかの支払いは次の tick で処理される。
func TestReviewPaymentReleaseDoesNotStallBehindFailures(t *testing.T) {
	h, f := setupStripe(t)
	payer := uuid.New()
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", token(t, payer), nil); rec.Code != http.StatusOK {
		t.Fatalf("me %d", rec.Code)
	}
	// 依頼が消えた仮押さえ（取り消す対象）。断られる50件を先に、正常な1件をあとに入れる。
	insert := `INSERT INTO review_payments (id, payer_id, method, amount_yen, checkout_session_id, checkout_url, session_expires_at, payment_intent_id, status, authorized_at, updated_at)
		VALUES (gen_random_uuid(), $1, 'card', 1000, $2, 'https://checkout.stripe.test/x', now(), $2, 'authorized', now() - interval '1 hour', $3)`
	// 断られる行が残るとほかのテストの tick の枠を使うので、終わったら消す。
	t.Cleanup(func() { execSQLArgs(t, `DELETE FROM review_payments WHERE payer_id = $1`, payer) })
	for i := 0; i < 50; i++ {
		execSQLArgs(t, insert, payer, fmt.Sprintf("pi_fail_%s_%d", payer, i), time.Now().Add(-time.Hour))
	}
	good := "pi_good_" + payer.String()
	execSQLArgs(t, insert, payer, good, time.Now())
	canceled := func() bool {
		_, c := f.calls()
		return slices.Contains(c, good)
	}
	for range 2 {
		if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK {
			t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
		}
		if canceled() {
			return
		}
	}
	t.Fatal("the good payment was never released")
}

// 18歳未満の支払い画面は、ロックを持つトランザクションの接続だけで作る。
// 別の接続を待つと、接続の数だけ同時に来たときに全員が止まる。
func TestReviewPaymentMinorCheckoutUsesOneConnection(t *testing.T) {
	allowPayPayForTest(t)
	testPoolMaxConns = 1
	t.Cleanup(func() { testPoolMaxConns = 0 })
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	_, tm := demoUser(t, h, time.Date(time.Now().Year()-14, 1, 1, 0, 0, 0, 0, time.UTC))
	body := reviewBodyFor(t, h, tm)
	body["method"] = "paypay"
	body["guardian_permission"] = true
	done := make(chan int, 1)
	go func() { done <- doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tm, body).Code }()
	select {
	case code := <-done:
		if code != http.StatusCreated {
			t.Fatalf("create %d", code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("minor checkout waited for a second connection while holding the lock")
	}
}

// 返却して代金が確定した直後(tick が報酬を記録する前)に依頼した人が退会しても、コーチの報酬は残る。
func TestWithdrawRecordsCoachEarningFirst(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	tadmin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, tadmin)
	_, tu := demoRequester(t, h, tadmin)
	id := paidReview(t, h, tu, "paypay", "pi_paypay_earning")
	execSQLArgs(t, `UPDATE review_requests SET status = 'returned', returned_at = now(), coach_id = $2 WHERE id = $1`, id, coach)
	execSQLArgs(t, `UPDATE review_payments SET authorized_at = now() - interval '2 minutes' WHERE request_id = $1`, id)
	if rec := doJSON(t, h, http.MethodDelete, "/v1/me", tu, map[string]string{"confirm": "退会する"}); rec.Code != http.StatusOK {
		t.Fatalf("withdraw %d %s", rec.Code, rec.Body.String())
	}
	var n int
	queryRowArgs(t, `SELECT count(*)::int FROM coach_earnings WHERE coach_id = $1`, []any{coach}, &n)
	if n != 1 {
		t.Fatalf("coach earnings after the requester withdrew = %d", n)
	}
}

// お支払い待ちの依頼は、選手が自分で取り消せる。支払い行は触らず、取り消したあとに払い終えても仮押さえは解放される。
func TestCancelAwaitingPaymentReview(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, f := setupStripe(t)
	tadmin := adminToken(t, h)
	_, tu := demoRequester(t, h, tadmin)
	_, other := demoRequester(t, h, tadmin)

	body := reviewBodyFor(t, h, tu)
	body["method"] = "card"
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, body)
	var unpaid reviewRequestView
	_ = json.Unmarshal(rec.Body.Bytes(), &unpaid)
	if rec.Code != http.StatusCreated || unpaid.Status != "awaiting_payment" {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	path := "/v1/coaching/requests/" + unpaid.ID

	// 他人の依頼は取り消せない。
	if rec := doJSON(t, h, http.MethodPost, path+"/cancel", other, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("other cancel %d %s", rec.Code, rec.Body.String())
	}
	// 本人は取り消せる。支払い行は pending のまま。
	rec = doJSON(t, h, http.MethodPost, path+"/cancel", tu, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel %d %s", rec.Code, rec.Body.String())
	}
	var canceled struct {
		Status     string  `json:"status"`
		CanceledAt *string `json:"canceled_at"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &canceled)
	if canceled.Status != "expired" || canceled.CanceledAt == nil {
		t.Fatalf("canceled %+v", canceled)
	}
	var payStatus string
	queryRowArgs(t, `SELECT status FROM review_payments WHERE request_id = $1`, []any{unpaid.ID}, &payStatus)
	if payStatus != "pending" {
		t.Fatalf("payment must stay pending, got %s", payStatus)
	}
	// 取り消した依頼は払い直せない。
	if rec := doJSON(t, h, http.MethodPost, path+"/checkout", tu, map[string]any{"method": "card", "guardian_email": "parent@example.org", "guardian_permission": true}); rec.Code != http.StatusConflict {
		t.Fatalf("checkout after cancel %d %s", rec.Code, rec.Body.String())
	}

	// 取り消したあとに開いていた決済画面で払い終えても、依頼は進まず仮押さえは解放される。
	var session string
	queryRowArgs(t, `SELECT checkout_session_id FROM review_payments WHERE request_id = $1`, []any{unpaid.ID}, &session)
	if rec := stripeWebhook(t, h, testWebhookSecret, "checkout.session.completed", map[string]any{
		"id": session, "payment_status": "unpaid", "payment_intent": "pi_card_after_cancel", "metadata": map[string]any{"kind": "review"},
	}); rec.Code != http.StatusOK {
		t.Fatalf("webhook %d %s", rec.Code, rec.Body.String())
	}
	if _, released := f.calls(); len(released) != 1 || released[0] != "pi_card_after_cancel" {
		t.Fatalf("released %v", released)
	}
	var status string
	queryRowArgs(t, `SELECT status FROM review_requests WHERE id = $1`, []any{unpaid.ID}, &status)
	if status != "expired" {
		t.Fatalf("request must stay expired, got %s", status)
	}
	if reviewPaymentStatus(t, unpaid.ID) != "canceled" {
		t.Fatalf("payment %s", reviewPaymentStatus(t, unpaid.ID))
	}

	// 支払い済み（待ち行列）の依頼は、この経路では取り消せない。
	paid := paidReview(t, h, tu, "card", "pi_card_paid_cancel")
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+paid+"/cancel", tu, nil); rec.Code != http.StatusConflict {
		t.Fatalf("cancel paid %d %s", rec.Code, rec.Body.String())
	}
}

// 申込みから返金までの通し：仮押さえ→コーチ開始→回答で確定→報酬記録→運営返金→
// charge.refunded の知らせと返金の再送でも二重にならず、報酬は送金から外れ、管理一覧に残る。
func TestReviewPurchaseReturnRefundThrough(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, f := setupStripe(t)
	tadmin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, tadmin)
	_, tu := demoRequester(t, h, tadmin)

	id := paidReview(t, h, tu, "card", "pi_card_through_refund")
	if reviewPaymentStatus(t, id) != "authorized" {
		t.Fatalf("authorized %s", reviewPaymentStatus(t, id))
	}
	offers := coachRequests(t, h, tc).Reviewing
	if len(offers) != 1 || offers[0].ID != id {
		t.Fatalf("offers %+v", offers)
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coach/requests/"+id+"/start", tc, nil); rec.Code != http.StatusOK {
		t.Fatalf("start %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, responseBody()); rec.Code != http.StatusOK {
		t.Fatalf("response %d %s", rec.Code, rec.Body.String())
	}
	if captured, _ := f.calls(); len(captured) != 1 || captured[0] != "pi_card_through_refund" {
		t.Fatalf("captured %v", captured)
	}
	if reviewPaymentStatus(t, id) != "captured" {
		t.Fatalf("captured status %s", reviewPaymentStatus(t, id))
	}

	// tick でコーチ報酬（1,000円の70%）が記録される。
	if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK {
		t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
	}
	var earnings, earningYen int
	queryRowArgs(t, `SELECT count(*)::int, COALESCE(sum(amount_yen),0)::int FROM coach_earnings WHERE coach_id=$1 AND review_request_id=$2`, []any{coach, id}, &earnings, &earningYen)
	if earnings != 1 || earningYen != 700 {
		t.Fatalf("earnings %d rows %d yen", earnings, earningYen)
	}

	var payment string
	queryRowArgs(t, `SELECT id FROM review_payments WHERE request_id=$1 AND status='captured'`, []any{id}, &payment)
	refund := func() {
		t.Helper()
		rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/payments/"+payment+"/refund", tadmin,
			map[string]any{"source": "review", "reason": "通しテストの返金", "reason_category": "coach_or_undelivered"})
		if rec.Code != http.StatusAccepted {
			t.Fatalf("refund %d %s", rec.Code, rec.Body.String())
		}
	}
	refund()
	if reviewPaymentStatus(t, id) != "refunded" {
		t.Fatalf("refunded %s", reviewPaymentStatus(t, id))
	}
	if refunds := f.refundList(); len(refunds) != 1 || refunds[0].Get("payment_intent") != "pi_card_through_refund" || refunds[0].Get("amount") != "1000" {
		t.Fatalf("refunds %v", refunds)
	}

	// Stripe からの charge.refunded と、運営の返金の再送で、二重に返金しない。
	rec := stripeWebhook(t, h, testWebhookSecret, "charge.refunded", map[string]any{
		"id": "ch_through", "currency": "jpy", "payment_intent": "pi_card_through_refund", "amount_refunded": 1000,
		"refunds": map[string]any{"data": []map[string]any{{"id": "re_through", "amount": 1000, "status": "succeeded"}}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("charge.refunded webhook %d %s", rec.Code, rec.Body.String())
	}
	refund()
	if len(f.refundList()) != 1 || reviewPaymentStatus(t, id) != "refunded" {
		t.Fatalf("duplicate refund %v status %s", f.refundList(), reviewPaymentStatus(t, id))
	}

	// 依頼は返却済みのまま、支払いは返金済みとして見える。
	rec = doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+id, tu, nil)
	var view struct {
		Status  string `json:"status"`
		Payment struct {
			Status     string  `json:"status"`
			AmountYen  int     `json:"amount_yen"`
			RefundedAt *string `json:"refunded_at"`
		} `json:"payment"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &view) != nil ||
		view.Status != "returned" || view.Payment.Status != "refunded" || view.Payment.AmountYen != 1000 || view.Payment.RefundedAt == nil {
		t.Fatalf("detail %d %s", rec.Code, rec.Body.String())
	}

	// 返金した分の報酬は送金から外れる。繰り越し期間を過ぎていても送金されない。
	var excluded int
	queryRowArgs(t, `SELECT count(*)::int FROM captured_refund_earnings x
		JOIN coach_earnings e ON e.id=x.earning_id
		WHERE e.coach_id=$1 AND e.review_request_id=$2 AND x.excluded`, []any{coach, id}, &excluded)
	if excluded != 1 {
		t.Fatalf("excluded earnings %d", excluded)
	}
	execSQLArgs(t, `UPDATE coach_earnings SET confirmed_at=now()-interval '3 months' WHERE coach_id=$1 AND review_request_id=$2`, coach, id)
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/payouts/run", tadmin, nil); rec.Code != http.StatusOK {
		t.Fatalf("payouts/run %d %s", rec.Code, rec.Body.String())
	}
	if transfers := f.transferList(); len(transfers) != 0 {
		t.Fatalf("refunded earning was paid %v", transfers)
	}

	// 管理一覧に、この支払いの返金記録が1件残る。
	rec = doJSON(t, h, http.MethodGet, "/v1/admin/coaching/payments", tadmin, nil)
	var list struct {
		Refunds []struct {
			PaymentID string `json:"payment_id"`
			Status    string `json:"status"`
			AmountYen int    `json:"amount_yen"`
			Reason    string `json:"reason"`
			AdminID   string `json:"admin_id"`
		} `json:"refunds"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &list) != nil {
		t.Fatalf("admin payments %d %s", rec.Code, rec.Body.String())
	}
	found := 0
	for _, r := range list.Refunds {
		if r.PaymentID == payment {
			found++
			if r.Status != "succeeded" || r.AmountYen != 1000 || r.Reason != "通しテストの返金" || r.AdminID == "" {
				t.Fatalf("refund record %+v", r)
			}
		}
	}
	if found != 1 {
		t.Fatalf("refund records for the payment = %d in %s", found, rec.Body.String())
	}
}

// 返金の作成が err なしで failed / canceled を返したら、返金済みにせず captured のまま残し、
// 次の tick で再試行する（本体 #2496）。再試行で成功したら従来どおり refunded になり、
// 返金完了の通知（種類 review_refund）が出る。
func TestReviewPaymentRefundFailedOrCanceledIsRetried(t *testing.T) {
	for _, status := range []string{"failed", "canceled"} {
		t.Run(status, func(t *testing.T) {
			fakeCoachingCloudinary(t)
			h, f := setupStripe(t)
			tadmin := adminToken(t, h)
			_, tu := demoRequester(t, h, tadmin)
			id := paidReview(t, h, tu, "paypay", "pi_paypay_refund_"+status)
			if reviewPaymentStatus(t, id) != "captured" {
				t.Fatalf("captured %s", reviewPaymentStatus(t, id))
			}
			execSQLArgs(t, `UPDATE review_requests SET due_at = now() - interval '1 minute' WHERE id = $1`, id)
			execSQLArgs(t, `UPDATE review_payments SET authorized_at = now() - interval '2 minutes' WHERE request_id = $1`, id)

			f.mu.Lock()
			f.refundResultStatus = status
			f.mu.Unlock()
			if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK ||
				!strings.Contains(rec.Body.String(), `"review_payments_released":0`) {
				t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
			}
			if refunds := f.refundList(); len(refunds) != 1 || refunds[0].Get("payment_intent") != "pi_paypay_refund_"+status {
				t.Fatalf("refund calls after first tick %v", refunds)
			}
			if got := reviewPaymentStatus(t, id); got != "captured" {
				t.Fatalf("payment after %s refund = %s, want captured (retry target)", status, got)
			}
			if n := scalar(t, `SELECT count(*) FROM review_payments WHERE request_id = $1 AND refunded_at IS NOT NULL`, id); n != 0 {
				t.Fatalf("refunded_at set after %s refund", status)
			}
			if n := scalar(t, `SELECT count(*) FROM refund_completion_notices n
				JOIN review_payments p ON p.id = n.id WHERE p.request_id = $1`, id); n != 0 {
				t.Fatalf("refund notice queued after %s refund = %d", status, n)
			}
			if n := scalar(t, `SELECT count(*) FROM notifications n
				JOIN review_payments p ON p.id = n.id WHERE p.request_id = $1`, id); n != 0 {
				t.Fatalf("refund bell after %s refund = %d", status, n)
			}

			// 原因が解消して再試行が成功したら、返金済みになり完了通知が出る。
			f.mu.Lock()
			f.refundResultStatus = "succeeded"
			f.mu.Unlock()
			if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK ||
				!strings.Contains(rec.Body.String(), `"review_payments_released":1`) {
				t.Fatalf("retry tick %d %s", rec.Code, rec.Body.String())
			}
			if got := reviewPaymentStatus(t, id); got != "refunded" {
				t.Fatalf("payment after successful retry = %s, want refunded", got)
			}
			var title string
			queryRowArgs(t, `SELECT n.title FROM notifications n
				JOIN review_payments p ON p.id = n.id WHERE p.request_id = $1`, []any{id}, &title)
			if !strings.Contains(title, "返金が完了しました") {
				t.Fatalf("refund bell title %q", title)
			}
		})
	}
}

// 差分監査 M-2：返金が failed で終わったら、同じ冪等キー（Stripe は24時間同じ失敗を返す）ではなく
// 失敗の数を付けた新しいキーで作り直し、運営へ1回だけ知らせる。上限（3回）まで失敗したら作り直さない。
func TestReviewPaymentFailedRefundRecreatedWithNewKey(t *testing.T) {
	fakeCoachingCloudinary(t)
	opsTo := "ops-review-refund-" + uuid.NewString() + "@example.com"
	h, f := setupStripeConfig(t, func(c *config.Config) { c.OpsAlertEmail = opsTo })
	f.mu.Lock()
	f.refundKeepStatus = true
	f.mu.Unlock()
	tadmin := adminToken(t, h)
	_, tu := demoRequester(t, h, tadmin)
	id := paidReview(t, h, tu, "paypay", "pi_paypay_refund_newkey")
	execSQLArgs(t, `UPDATE review_requests SET due_at = now() - interval '1 minute' WHERE id = $1`, id)
	execSQLArgs(t, `UPDATE review_payments SET authorized_at = now() - interval '2 minutes' WHERE request_id = $1`, id)

	f.mu.Lock()
	f.refundResultStatus = "failed"
	f.mu.Unlock()
	if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK {
		t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
	}
	if got := reviewPaymentStatus(t, id); got != "captured" || len(f.refundList()) != 1 {
		t.Fatalf("after failed refund status=%s refunds=%d", got, len(f.refundList()))
	}
	if sent := mailsSentTo(opsTo); len(sent) != 1 || !strings.Contains(sent[0].Text, "pi_paypay_refund_newkey") {
		t.Fatalf("ops alerts %+v, want one naming the payment", sent)
	}

	// 原因が直ったら、次の tick で新しいキーの返金が作られて返金済みになる。
	f.mu.Lock()
	f.refundResultStatus = "succeeded"
	f.mu.Unlock()
	if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK {
		t.Fatalf("retry tick %d %s", rec.Code, rec.Body.String())
	}
	if got := reviewPaymentStatus(t, id); got != "refunded" || len(f.refundList()) != 2 {
		t.Fatalf("after retry status=%s refunds=%d", got, len(f.refundList()))
	}
	// 返金済みのあとは何度 tick しても返金を作らない。
	if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK || len(f.refundList()) != 2 {
		t.Fatalf("extra refund after success: %d", len(f.refundList()))
	}
	if sent := mailsSentTo(opsTo); len(sent) != 1 {
		t.Fatalf("ops alerts after success = %d, want 1", len(sent))
	}
}

func TestReviewPaymentFailedRefundStopsAtLimit(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, f := setupStripe(t)
	f.mu.Lock()
	f.refundKeepStatus = true
	f.refundResultStatus = "failed"
	f.mu.Unlock()
	tadmin := adminToken(t, h)
	_, tu := demoRequester(t, h, tadmin)
	id := paidReview(t, h, tu, "paypay", "pi_paypay_refund_limit")
	execSQLArgs(t, `UPDATE review_requests SET due_at = now() - interval '1 minute' WHERE id = $1`, id)
	execSQLArgs(t, `UPDATE review_payments SET authorized_at = now() - interval '2 minutes' WHERE request_id = $1`, id)
	for i := 0; i < 6; i++ {
		if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK {
			t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
		}
	}
	if got := reviewPaymentStatus(t, id); got != "captured" || len(f.refundList()) != 3 {
		t.Fatalf("status=%s refunds=%d, want captured and 3 attempts", got, len(f.refundList()))
	}
}
