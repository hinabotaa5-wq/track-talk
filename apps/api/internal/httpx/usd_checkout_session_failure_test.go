package httpx_test

// #2153 の前提確認: USD の支払い画面の作成に失敗すると、checkout 行は checkout_id なし・closed_at なしで残る
// （閉じる処理はない）。初回購入の判定はこの行を確保期限で「終わった」と扱う。

import (
	"net/http"
	"testing"

	"github.com/hinata/track-talk/apps/api/internal/config"
)

func TestUSDCheckoutSessionFailureLeavesRowOpen(t *testing.T) {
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

	f.mu.Lock()
	f.failSessions = 10
	f.mu.Unlock()
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tok, body); rec.Code < 400 {
		t.Fatalf("checkout with failing Stripe %d %s", rec.Code, rec.Body)
	}
	var rows, open int
	queryRowArgs(t, `SELECT count(*), count(*) FILTER (WHERE c.checkout_id IS NULL AND c.closed_at IS NULL)
		FROM commerce_us_checkouts c JOIN commerce_orders o USING (order_id) WHERE o.user_id=$1`, []any{uid}, &rows, &open)
	if rows != 1 || open != 1 {
		t.Fatalf("checkout rows=%d open-without-session=%d, want 1/1", rows, open)
	}
}
