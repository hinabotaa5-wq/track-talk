package httpx_test

import (
	"encoding/json"
	"net/http"
	"sync"
	"testing"
)

// 動画添削の再設計（本体 #569 フェーズA）の、お金の経路のテスト。

func TestReviewPaymentSyncUsesStripeState(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, f := setupStripe(t)
	admin := adminToken(t, h)
	_, tc := onDutyCoach(t, h, admin)
	_, tu := demoRequester(t, h, admin)
	body := reviewBodyFor(t, h, tu)
	body["method"] = "card"
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	var created struct{ ID string }
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	var session string
	queryRowArgs(t, `SELECT checkout_session_id FROM review_payments WHERE request_id=$1`, []any{created.ID}, &session)

	sync := func() map[string]any {
		t.Helper()
		rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+created.ID+"/payment/sync", tu, nil)
		if rec.Code != 200 {
			t.Fatalf("sync %d %s", rec.Code, rec.Body.String())
		}
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}
	// まだ払っていない（戻るボタン・キャンセル）なら、支払い待ちのまま。
	if out := sync(); out["status"] != "awaiting_payment" || out["checkout_status"] != "open" {
		t.Fatalf("open %+v", out)
	}
	if offers := coachRequests(t, h, tc).Reviewing; len(offers) != 0 {
		t.Fatal("offered before payment")
	}
	// ほかの人は確かめられない。
	_, other := demoRequester(t, h, admin)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+created.ID+"/payment/sync", other, nil); rec.Code != 404 {
		t.Fatalf("other %d", rec.Code)
	}
	f.setCheckoutState(session, map[string]any{"status": "complete", "payment_status": "unpaid", "payment_intent": "pi_card_sync", "metadata": map[string]string{"kind": "review"}})
	out := sync()
	if out["status"] == "awaiting_payment" || out["checkout_status"] != "complete" {
		t.Fatalf("complete %+v", out)
	}
	if reviewPaymentStatus(t, created.ID) != "authorized" {
		t.Fatal("not authorized")
	}
	// 後から届いた Webhook と、もう一度の確認では何も増えない。
	if rec := stripeWebhook(t, h, testWebhookSecret, "checkout.session.completed", map[string]any{"id": session, "payment_status": "unpaid", "payment_intent": "pi_card_sync", "metadata": map[string]any{"kind": "review"}}); rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	sync()
	var payments, offers int
	queryRowArgs(t, `SELECT (SELECT count(*) FROM review_payments WHERE request_id=$1), (SELECT count(*) FROM review_offers WHERE request_id=$1)`, []any{created.ID}, &payments, &offers)
	if payments != 1 || offers != 0 {
		t.Fatalf("payments %d offers %d", payments, offers)
	}
}

func TestReviewCheckoutReopenIsSingleSession(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, f := setupStripe(t)
	_, tu := demoRequester(t, h, adminToken(t, h))
	body := reviewBodyFor(t, h, tu)
	body["method"] = "card"
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID          string
		CheckoutURL string `json:"checkout_url"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	before := sessionCount(f)
	start := make(chan struct{})
	urls := make([]string, 4)
	var wg sync.WaitGroup
	for i := range urls {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+created.ID+"/checkout", tu, map[string]any{"method": "card", "guardian_permission": true})
			var out struct {
				CheckoutURL string `json:"checkout_url"`
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &out)
			urls[i] = out.CheckoutURL
		}(i)
	}
	close(start)
	wg.Wait()
	for _, u := range urls {
		if u != created.CheckoutURL {
			t.Fatalf("urls %v created %s", urls, created.CheckoutURL)
		}
	}
	var payments int
	queryRowArgs(t, `SELECT count(*) FROM review_payments WHERE request_id=$1`, []any{created.ID}, &payments)
	if sessionCount(f) != before || payments != 1 {
		t.Fatalf("sessions %d→%d payments %d", before, sessionCount(f), payments)
	}
}
