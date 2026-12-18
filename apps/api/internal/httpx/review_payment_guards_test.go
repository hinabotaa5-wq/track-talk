package httpx_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// 穴調査 9-5：未払いの依頼は同じ人につき3件まで。取り消せばまた申し込める。
func TestReviewUnpaidLimitPerRequester(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	tadmin := adminToken(t, h)
	_, tu := demoRequester(t, h, tadmin)
	_, other := demoRequester(t, h, tadmin)

	create := func(tok string) (int, string, string) {
		body := reviewBodyFor(t, h, tok)
		body["method"] = "card"
		rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tok, body)
		var out reviewRequestView
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out.ID, rec.Body.String()
	}
	var first string
	for i := 0; i < 3; i++ {
		code, id, body := create(tu)
		if code != http.StatusCreated {
			t.Fatalf("unpaid %d: %d %s", i+1, code, body)
		}
		if i == 0 {
			first = id
		}
	}
	if code, _, body := create(tu); code != http.StatusTooManyRequests || !strings.Contains(body, `"too_many_unpaid"`) {
		t.Fatalf("4th unpaid: %d %s", code, body)
	}
	// 別の人は数に入らない。
	if code, _, body := create(other); code != http.StatusCreated {
		t.Fatalf("other requester: %d %s", code, body)
	}
	// 1件取り消すと、また申し込める。
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+first+"/cancel", tu, nil); rec.Code != http.StatusOK {
		t.Fatalf("cancel %d %s", rec.Code, rec.Body.String())
	}
	if code, _, body := create(tu); code != http.StatusCreated {
		t.Fatalf("after cancel: %d %s", code, body)
	}
}

// 穴調査 3-8：支払い画面の開き直しは、未払いの依頼が消える時刻（作成＋2時間）より前に閉じる画面だけ。
func TestReviewCheckoutReopenBeforeUnpaidDeletion(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	tadmin := adminToken(t, h)
	_, tu := demoRequester(t, h, tadmin)
	body := reviewBodyFor(t, h, tu)
	body["method"] = "card"
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, body)
	var unpaid reviewRequestView
	_ = json.Unmarshal(rec.Body.Bytes(), &unpaid)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	path := "/v1/coaching/requests/" + unpaid.ID + "/checkout"
	reopen := map[string]any{"method": "card", "guardian_permission": true}

	// 作成から1時間：画面（31分）が削除前に閉じるので開ける。
	execSQLArgs(t, `UPDATE review_requests SET created_at = now() - interval '60 minutes' WHERE id = $1`, unpaid.ID)
	if rec := doJSON(t, h, http.MethodPost, path, tu, reopen); rec.Code != http.StatusOK {
		t.Fatalf("reopen at 60m: %d %s", rec.Code, rec.Body.String())
	}
	// 作成から1時間40分：画面が閉じる前に依頼が消えるので開かない（due_at はまだ先でも）。
	execSQLArgs(t, `UPDATE review_requests SET created_at = now() - interval '100 minutes' WHERE id = $1`, unpaid.ID)
	if rec := doJSON(t, h, http.MethodPost, path, tu, reopen); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"checkout_window_closed"`) {
		t.Fatalf("reopen at 100m: %d %s", rec.Code, rec.Body.String())
	}
}

// 穴調査 3-5：支払い行の無い Checkout の完了は、再送ループにせず正常応答する（運営への知らせは内部テストで確かめる）。
func TestReviewWebhookUnknownSessionIsAcknowledged(t *testing.T) {
	h, _ := setupStripe(t)
	for range 2 {
		rec := stripeWebhook(t, h, testWebhookSecret, "checkout.session.completed", map[string]any{
			"id": "cs_orphan_review", "payment_status": "unpaid", "payment_intent": "pi_orphan_review",
			"amount_total": 5500, "currency": "jpy", "metadata": map[string]any{"kind": "review"},
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("orphan webhook %d %s", rec.Code, rec.Body.String())
		}
	}
}
