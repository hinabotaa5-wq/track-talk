package httpx_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestCoachingReferralFromCapturedReviews(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	ownerID, owner := demoRequester(t, h, admin)
	_, buyer := demoRequester(t, h, admin)
	_, reviewer := demoRequester(t, h, admin)
	capturedCardReviewWithReferral(t, h, owner, "")

	var code string
	queryRowArgs(t, "SELECT code FROM coaching_referral_codes WHERE owner_id=$1", []any{ownerID}, &code)
	if len(code) != 6 {
		t.Fatalf("unexpected code length: %q", code)
	}
	checkout := func(token, referral string) string {
		t.Helper()
		return capturedCardReviewWithReferral(t, h, token, referral)
	}
	assertCount := func(want int) {
		t.Helper()
		var count int
		queryRowArgs(t, "SELECT count(*) FROM coaching_referral_counts WHERE referrer_id=$1 AND canceled_at IS NULL", []any{ownerID}, &count)
		if count != want {
			t.Fatalf("friend count = %d, want %d", count, want)
		}
	}
	checkout(owner, code)
	checkout(buyer, "INVALID")
	assertCount(0)
	counted := checkout(buyer, "  "+strings.ToLower(code)+"  ")
	checkout(buyer, code)
	assertCount(1)

	checkout(reviewer, code)
	assertCount(2)
	// 新制度（#2088／#2142）：友達1人ごとに20%OFFクーポン1枚が付与され、返却時点で有効化される。
	var coupon uuid.UUID
	var correctExpiry bool
	queryRowArgs(t, `SELECT c.id,
		c.status='unused' AND c.amount_yen=0 AND c.discount_percent=20
		AND c.source='referral' AND c.owner_id=$1
		FROM referral_grants g
		JOIN coaching_coupons c ON c.id=g.coaching_coupon_id
		WHERE g.referrer_id=$1 AND g.status='available'
		ORDER BY g.created_at LIMIT 1`,
		[]any{ownerID}, &coupon, &correctExpiry)
	if !correctExpiry {
		t.Fatal("wrong reward coupons")
	}
	var grants int
	queryRowArgs(t, "SELECT count(*) FROM referral_grants WHERE referrer_id=$1 AND status='available'", []any{ownerID}, &grants)
	if grants != 2 {
		t.Fatalf("available grants = %d, want 2", grants)
	}
	// G3：付与の通知はクーポンの文面で届く（「無料チケット」の文言を含まない）。
	notices := coachingNotifications(t, h, owner)
	count := 0
	for _, n := range notices {
		if strings.Contains(n.Title, "紹介特典") {
			count++
			if n.Title != "紹介特典：20%OFFクーポン1枚をプレゼントしました" || strings.Contains(n.Title+n.Body, "無料チケット") || !strings.Contains(n.Body, "6か月有効") {
				t.Fatalf("reward notification %+v", n)
			}
		}
	}
	if count < 1 {
		t.Fatalf("reward notifications: %d", count)
	}
	// G3：紹介進捗 API は特典の種類と有効期限を返し、「無料チケット」の文言を含まない。
	if rec := doJSON(t, h, http.MethodGet, "/v1/me/coaching/referral", owner, nil); rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"reward_kind":"coupon"`) || strings.Contains(rec.Body.String(), "無料チケット") {
		t.Fatalf("referral progress %d %s", rec.Code, rec.Body.String())
	}

	_, afterReward := demoRequester(t, h, admin)
	checkout(afterReward, code)
	assertCount(3)

	// This is the payment status transition made by the completed refund.
	execSQLArgs(t, "UPDATE review_payments SET refunded_yen=amount_yen, status='refunded' WHERE request_id=$1", counted)
	assertCount(2)
	var couponStatus string
	queryRowArgs(t, "SELECT status FROM coaching_coupons WHERE id=$1", []any{coupon}, &couponStatus)
	if couponStatus != "canceled" {
		t.Fatalf("canceled reward coupon is %s", couponStatus)
	}
	var active int
	queryRowArgs(t, "SELECT count(*) FROM referral_grants WHERE referrer_id=$1 AND status='available'", []any{ownerID}, &active)
	if active != 2 {
		t.Fatalf("active grants = %d", active)
	}
	if rec := doJSON(t, h, http.MethodGet, "/v1/admin/coaching/referrals?code="+code, buyer, nil); rec.Code != 403 {
		t.Fatalf("referral lookup by non-admin %d", rec.Code)
	}
}
