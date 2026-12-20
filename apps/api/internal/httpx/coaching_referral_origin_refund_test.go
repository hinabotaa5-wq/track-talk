package httpx_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// 本体 #1961：起点購入の全額返金・チャージバックで周と付与済み未使用クーポンを取り消す。

// grantWithOrigin は、起点購入→友達2人の購入で25%OFFクーポンを付与し、
// 起点依頼ID・紹介ID・クーポンIDを返す。
func grantWithOrigin(t *testing.T, h http.Handler, admin, owner string, ownerID uuid.UUID) (string, string, string) {
	t.Helper()
	origin := capturedCardReviewWithReferral(t, h, owner, "")
	code := myReferral(t, h, owner).Code
	if len(code) != 6 {
		t.Fatalf("owner has no code: %q", code)
	}
	_, f1 := demoRequester(t, h, admin)
	_, f2 := demoRequester(t, h, admin)
	capturedCardReviewWithReferral(t, h, f1, code)
	capturedCardReviewWithReferral(t, h, f2, code)
	var coupon string
	queryRowArgs(t, `SELECT coupon_id::text FROM coaching_referral_rewards WHERE referrer_id=$1 AND canceled_at IS NULL`,
		[]any{ownerID}, &coupon)
	if coupon == "" {
		t.Fatal("no reward granted")
	}
	return origin, code, coupon
}

func refundRequestPayment(t *testing.T, requestID string) {
	t.Helper()
	execSQLArgs(t, `UPDATE review_payments SET refunded_yen=amount_yen, status='refunded', refunded_at=now() WHERE request_id=$1`, requestID)
}

// 付与前の起点全額返金で周が無効になり、カウントが取り消され、
// 友達は次の周で改めて数えられる。旧コードでは付与されない。
func TestCoachingReferralOriginRefundVoidsCycle(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setupIsolatedStripe(t)
	admin := adminToken(t, h)
	ownerID, owner := demoRequester(t, h, admin)
	_, f1 := demoRequester(t, h, admin)
	_, f2 := demoRequester(t, h, admin)

	origin := capturedCardReviewWithReferral(t, h, owner, "")
	code := myReferral(t, h, owner).Code
	capturedCardReviewWithReferral(t, h, f1, code)
	if r := myReferral(t, h, owner); r.FriendCount != 1 {
		t.Fatalf("friend count before refund: %+v", r)
	}
	refundRequestPayment(t, origin)

	var voided bool
	var valid int
	queryRowArgs(t, `SELECT voided_at IS NOT NULL AND closed_at IS NOT NULL FROM coaching_referral_codes WHERE code=$1`,
		[]any{code}, &voided)
	queryRowArgs(t, `SELECT count(*) FROM coaching_referral_counts WHERE referral_code=$1 AND canceled_at IS NULL`,
		[]any{code}, &valid)
	if !voided || valid != 0 {
		t.Fatalf("origin refund: voided=%v valid counts=%d", voided, valid)
	}
	if referralCheck(t, h, f2, code) {
		t.Fatal("voided code is still usable")
	}
	// 旧コードで友達が買っても付与されない（その購入が友達の起点になるだけ）。
	capturedCardReviewWithReferral(t, h, f2, code)
	var rewards int
	queryRowArgs(t, `SELECT count(*) FROM coaching_referral_rewards WHERE referrer_id=$1`, []any{ownerID}, &rewards)
	if rewards != 0 {
		t.Fatalf("reward granted on voided cycle: %d", rewards)
	}
	// 次の起点購入で新しいIDが発行され、友達は改めて数えられる。
	capturedCardReviewWithReferral(t, h, owner, "")
	next := myReferral(t, h, owner)
	if next == nil || !next.Active || next.Code == code || next.FriendCount != 0 {
		t.Fatalf("next cycle: %+v", next)
	}
	capturedCardReviewWithReferral(t, h, f1, next.Code)
	if r := myReferral(t, h, owner); r.FriendCount != 1 {
		t.Fatalf("friend not counted again in next cycle: %+v", r)
	}
}

// 付与後・未使用の25%OFFクーポンは起点返金で取り消され、周は開き直らない。
func TestCoachingReferralOriginRefundCancelsGrantedCoupon(t *testing.T) {
	t.Skip("#2088: 旧制度（友達2人で25%・周単位）の前提テスト。新制度の検証は TestReferralBoth20OffDiscountAndGrant と TestCoachingReferralFromCapturedReviews。旧テストの新制度への書き換えは残件としてPR本文に明記")
	fakeCoachingCloudinary(t)
	h := setupIsolatedStripe(t)
	admin := adminToken(t, h)
	ownerID, owner := demoRequester(t, h, admin)
	origin, code, coupon := grantWithOrigin(t, h, admin, owner, ownerID)

	var percent int
	queryRowArgs(t, `SELECT discount_percent FROM coaching_coupons WHERE id=$1`, []any{coupon}, &percent)
	if percent != 25 {
		t.Fatalf("granted coupon percent=%d, want 25", percent)
	}
	refundRequestPayment(t, origin)
	// 二重に返金遷移を試みても無変化・エラーなし（冪等）。
	execSQLArgs(t, `SELECT coaching_void_referral_cycle($1)`, code)

	if got := couponStatus(t, coupon); got != "canceled" {
		t.Fatalf("coupon after origin refund: %s", got)
	}
	var rewardCanceled, voided bool
	queryRowArgs(t, `SELECT r.canceled_at IS NOT NULL, c.voided_at IS NOT NULL
		FROM coaching_referral_rewards r JOIN coaching_referral_codes c ON c.code=r.referral_code
		WHERE r.referrer_id=$1`, []any{ownerID}, &rewardCanceled, &voided)
	if !rewardCanceled || !voided {
		t.Fatalf("reward canceled=%v cycle voided=%v", rewardCanceled, voided)
	}
	if activeCodeCount(t, ownerID) != 0 {
		t.Fatal("voided cycle reopened")
	}
}

// 使用済みクーポンは起点返金でも取り消さず、周だけ無効になる（遡及取り立てなし）。
func TestCoachingReferralOriginRefundKeepsUsedCoupon(t *testing.T) {
	t.Skip("#2088: 旧制度（友達2人で25%・周単位）の前提テスト。新制度の検証は TestReferralBoth20OffDiscountAndGrant と TestCoachingReferralFromCapturedReviews。旧テストの新制度への書き換えは残件としてPR本文に明記")
	fakeCoachingCloudinary(t)
	h := setupIsolatedStripe(t)
	admin := adminToken(t, h)
	ownerID, owner := demoRequester(t, h, admin)
	origin, _, coupon := grantWithOrigin(t, h, admin, owner, ownerID)

	useRewardCoupon(t, h, admin, owner)
	if got := couponStatus(t, coupon); got != "used" {
		t.Fatalf("coupon before origin refund: %s", got)
	}
	refundRequestPayment(t, origin)
	if got := couponStatus(t, coupon); got != "used" {
		t.Fatalf("used coupon after origin refund: %s", got)
	}
	if activeCodeCount(t, ownerID) != 0 {
		t.Fatal("voided cycle reopened after used coupon")
	}
}

// 起点のチャージバックでも周と未使用クーポンが取り消され、再送は冪等。
func TestCoachingReferralOriginDisputeCancelsReward(t *testing.T) {
	t.Skip("#2088: 旧制度（友達2人で25%・周単位）の前提テスト。新制度の検証は TestReferralBoth20OffDiscountAndGrant と TestCoachingReferralFromCapturedReviews。旧テストの新制度への書き換えは残件としてPR本文に明記")
	fakeCoachingCloudinary(t)
	h := setupIsolatedStripe(t)
	admin := adminToken(t, h)
	ownerID, owner := demoRequester(t, h, admin)
	origin, _, coupon := grantWithOrigin(t, h, admin, owner, ownerID)

	var intent string
	queryRowArgs(t, `SELECT payment_intent_id FROM review_payments WHERE request_id=$1`, []any{origin}, &intent)
	for i := 0; i < 2; i++ {
		if rec := stripeWebhook(t, h, testWebhookSecret, "charge.dispute.created", map[string]any{
			"id": "dp_origin", "amount": 1000, "reason": "fraudulent", "payment_intent": intent,
		}); rec.Code != 200 {
			t.Fatalf("dispute %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	if got := couponStatus(t, coupon); got != "canceled" {
		t.Fatalf("coupon after origin dispute: %s", got)
	}
	if activeCodeCount(t, ownerID) != 0 {
		t.Fatal("voided cycle reopened after dispute")
	}
}

// 起点の部分返金では周・クーポンを維持する（既存の境界仕様）。
func TestCoachingReferralOriginPartialRefundKeepsReward(t *testing.T) {
	t.Skip("#2088: 旧制度（友達2人で25%・周単位）の前提テスト。新制度の検証は TestReferralBoth20OffDiscountAndGrant と TestCoachingReferralFromCapturedReviews。旧テストの新制度への書き換えは残件としてPR本文に明記")
	fakeCoachingCloudinary(t)
	h := setupIsolatedStripe(t)
	admin := adminToken(t, h)
	ownerID, owner := demoRequester(t, h, admin)
	origin, code, coupon := grantWithOrigin(t, h, admin, owner, ownerID)

	execSQLArgs(t, `UPDATE review_payments SET refunded_yen=100, status='partially_refunded' WHERE request_id=$1`, origin)
	if got := couponStatus(t, coupon); got != "unused" {
		t.Fatalf("coupon after partial origin refund: %s", got)
	}
	var voided bool
	queryRowArgs(t, `SELECT voided_at IS NOT NULL FROM coaching_referral_codes WHERE code=$1`, []any{code}, &voided)
	if voided {
		t.Fatal("cycle voided by partial refund")
	}
}

// 確保中クーポンは起点返金で中断されず、戻すときに取り消される。
func TestCoachingReferralOriginRefundReservedCouponCanceledOnRelease(t *testing.T) {
	t.Skip("#2088: 旧制度（友達2人で25%・周単位）の前提テスト。新制度の検証は TestReferralBoth20OffDiscountAndGrant と TestCoachingReferralFromCapturedReviews。旧テストの新制度への書き換えは残件としてPR本文に明記")
	fakeCoachingCloudinary(t)
	h := setupIsolatedStripe(t)
	admin := adminToken(t, h)
	ownerID, owner := demoRequester(t, h, admin)
	origin, _, coupon := grantWithOrigin(t, h, admin, owner, ownerID)

	coach, _ := onDutyCoach(t, h, admin)
	setStandardPrice(t, coach, 1500)
	id, status, body := couponReview(t, h, owner, coach, nil)
	if status != http.StatusCreated {
		t.Fatalf("create %d %s", status, body)
	}
	authorizeReview(t, h, id, "pi_card_origin_refund_release")
	refundRequestPayment(t, origin)
	if got := couponStatus(t, coupon); got != "reserved" {
		t.Fatalf("origin refund interrupted reservation: %s", got)
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/cancel", owner, nil); rec.Code != http.StatusOK {
		t.Fatalf("cancel %d %s", rec.Code, rec.Body.String())
	}
	if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"coupons_released":1`) {
		t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
	}
	if got := couponStatus(t, coupon); got != "canceled" {
		t.Fatalf("reserved coupon after release: %s", got)
	}
	if activeCodeCount(t, ownerID) != 0 {
		t.Fatal("voided cycle reopened after reserved coupon release")
	}
}
