package httpx_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// 動画添削の申込導線（本体 #569 フェーズB）のテスト。

// 支払いのある環境では、誰でも生まれた年月を登録すれば申し込める。/v1/me/coaching に demo は返さない（本体 #1546 で撤去）。
func TestReviewOpenWithoutInviteCodeWhenPaymentsConfigured(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	id := uuid.New()
	tu := token(t, id)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tu, nil); rec.Code != http.StatusOK {
		t.Fatalf("me %d", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodGet, "/v1/me/coaching", tu, nil); !strings.Contains(rec.Body.String(), `"review_open":true`) || strings.Contains(rec.Body.String(), `"demo"`) {
		t.Fatalf("coaching me %s", rec.Body.String())
	}
	execSQLArgs(t, `UPDATE profiles SET birth_month=$2 WHERE id=$1`, id, time.Date(1995, 4, 1, 0, 0, 0, 0, time.UTC))
	acceptPurchaseConsents(t, h, tu)
	body := reviewBodyFor(t, h, tu)
	body["method"] = "card"
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, body); rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), "checkout_url") {
		t.Fatalf("request without invite code %d %s", rec.Code, rec.Body.String())
	}
}

// 支払いのない検証用（Stripe の鍵がない環境）では申し込めない（デモ招待コードは本体 #1546 で撤去）。
func TestReviewStillNeedsInviteCodeWithoutPayments(t *testing.T) {
	h := setup(t)
	id := uuid.New()
	tu := token(t, id)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tu, nil); rec.Code != http.StatusOK {
		t.Fatalf("me %d", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodGet, "/v1/me/coaching", tu, nil); rec.Code == http.StatusOK && !strings.Contains(rec.Body.String(), `"review_open":false`) {
		t.Fatalf("coaching me %s", rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, map[string]any{"tier": "coach", "event": "100m", "question": "見てください"}); rec.Code != http.StatusForbidden && rec.Code != http.StatusNotFound {
		t.Fatalf("request without invite code in demo %d %s", rec.Code, rec.Body.String())
	}
}
