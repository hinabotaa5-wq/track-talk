package httpx_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// 本体 #1961・#2088：起点購入の全額返金・チャージバックで紹介コードを無効にし、
// 友達1人ごとに付与された20%OFFクーポン（pending／未使用）も取り消す。
// 使用済みは相殺記録になり、確保中は戻し時に取り消される。部分返金では維持する。

// grantWithOrigin は、起点購入→友達1人の購入で20%OFFクーポンを付与・有効化し（#2142）、
// 起点依頼ID・紹介コード・クーポンIDを返す。
func grantWithOrigin(t *testing.T, h http.Handler, admin, owner string, ownerID uuid.UUID) (string, string, string) {
	t.Helper()
	origin := capturedCardReviewWithReferral(t, h, owner, "")
	code := myReferral(t, h, owner).Code
	if len(code) != 6 {
		t.Fatalf("owner has no code: %q", code)
	}
	_, f1 := demoRequester(t, h, admin)
	capturedCardReviewWithReferral(t, h, f1, code)
	var coupon string
	var percent int
	queryRowArgs(t, `SELECT c.id::text, c.discount_percent FROM referral_grants g
		JOIN coaching_coupons c ON c.id=g.coaching_coupon_id
		WHERE g.referrer_id=$1 AND g.status='available' AND c.status='unused'`,
		[]any{ownerID}, &coupon, &percent)
	if coupon == "" || percent != 20 {
		t.Fatalf("available grant coupon=%q percent=%d", coupon, percent)
	}
	return origin, code, coupon
}

func refundRequestPayment(t *testing.T, requestID string) {
	t.Helper()
	execSQLArgs(t, `UPDATE review_payments SET refunded_yen=amount_yen, status='refunded', refunded_at=now() WHERE request_id=$1`, requestID)
}

// 付与前の起点全額返金でコードが無効になり、カウントが取り消され、
// 友達は次のコードで改めて数えられる。旧コードでは付与されない。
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
	var grants int
	queryRowArgs(t, `SELECT count(*) FROM referral_grants WHERE referrer_id=$1 AND canceled_at IS NULL`, []any{ownerID}, &grants)
	if grants != 0 {
		t.Fatalf("active grant on voided code: %d", grants)
	}
	// 次の起点購入で新しいコードが発行され、友達は改めて数えられる。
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

// 付与済みpendingの20%OFFクーポンは起点返金で取り消され、コードは開き直らない。
func TestCoachingReferralOriginRefundCancelsGrantedCoupon(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setupIsolatedStripe(t)
	admin := adminToken(t, h)
	ownerID, owner := demoRequester(t, h, admin)
	origin, code, coupon := grantWithOrigin(t, h, admin, owner, ownerID)

	refundRequestPayment(t, origin)
	// 二重に無効化を試みても無変化・エラーなし（冪等）。
	execSQLArgs(t, `SELECT coaching_void_referral_cycle($1)`, code)

	if got := couponStatus(t, coupon); got != "canceled" {
		t.Fatalf("coupon after origin refund: %s", got)
	}
	var grantCanceled, voided bool
	queryRowArgs(t, `SELECT g.canceled_at IS NOT NULL, c.voided_at IS NOT NULL
		FROM referral_grants g JOIN coaching_referral_codes c ON c.code=$2
		WHERE g.referrer_id=$1`, []any{ownerID, code}, &grantCanceled, &voided)
	if !grantCanceled || !voided {
		t.Fatalf("grant canceled=%v cycle voided=%v", grantCanceled, voided)
	}
	if activeCodeCount(t, ownerID) != 0 {
		t.Fatal("voided cycle reopened")
	}
}

// 使用済みクーポンは起点返金でも使用済みのまま残り、割引額が相殺残高に記録される。
func TestCoachingReferralOriginRefundKeepsUsedCoupon(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setupIsolatedStripe(t)
	admin := adminToken(t, h)
	ownerID, owner := demoRequester(t, h, admin)
	origin, _, coupon := grantWithOrigin(t, h, admin, owner, ownerID)

	// 有効化して使う（¥8,000の20%=¥1,600割引）。
	var friendReq string
	queryRowArgs(t, `SELECT review_request_id::text FROM referral_grants WHERE referrer_id=$1`, []any{ownerID}, &friendReq)
	rbActivate(t, h, owner, friendReq)
	useRewardCoupon(t, h, admin, owner)
	if got := couponStatus(t, coupon); got != "used" {
		t.Fatalf("coupon before origin refund: %s", got)
	}
	refundRequestPayment(t, origin)
	if got := couponStatus(t, coupon); got != "used" {
		t.Fatalf("used coupon after origin refund: %s", got)
	}
	var grantCanceled bool
	var offsetAmount int
	queryRowArgs(t, `SELECT canceled_at IS NOT NULL, offset_amount_minor FROM referral_grants WHERE referrer_id=$1`,
		[]any{ownerID}, &grantCanceled, &offsetAmount)
	// 使用済みは遡及取り立てなし（000280 と同じ）。grant も相殺も作らない。
	if grantCanceled || offsetAmount != 0 || rbOffset(t, ownerID, "JPY") != 0 {
		t.Fatalf("grant canceled=%v offset=%d balance=%d", grantCanceled, offsetAmount, rbOffset(t, ownerID, "JPY"))
	}
	if activeCodeCount(t, ownerID) != 0 {
		t.Fatal("voided cycle reopened after used coupon")
	}
}

// 起点のチャージバックでもコードとpendingクーポンが取り消され、再送は冪等。
func TestCoachingReferralOriginDisputeCancelsReward(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setupIsolatedStripe(t)
	admin := adminToken(t, h)
	ownerID, owner := demoRequester(t, h, admin)
	origin, _, coupon := grantWithOrigin(t, h, admin, owner, ownerID)

	intent, amount := rbIntentAmount(t, origin)
	for i := 0; i < 2; i++ {
		rbDispute(t, h, "charge.dispute.created", "dp_origin", intent, "needs_response", amount)
	}
	if got := couponStatus(t, coupon); got != "canceled" {
		t.Fatalf("coupon after origin dispute: %s", got)
	}
	var grantCanceled, chargebackMarked bool
	queryRowArgs(t, `SELECT canceled_at IS NOT NULL, chargeback_canceled_at IS NOT NULL
		FROM referral_grants WHERE referrer_id=$1`, []any{ownerID}, &grantCanceled, &chargebackMarked)
	if !grantCanceled || !chargebackMarked {
		t.Fatalf("grant canceled=%v chargeback marked=%v", grantCanceled, chargebackMarked)
	}
	if activeCodeCount(t, ownerID) != 0 {
		t.Fatal("voided cycle reopened after dispute")
	}
}

// 起点の部分返金ではコード・カウント・pendingクーポンを維持する。
func TestCoachingReferralOriginPartialRefundKeepsReward(t *testing.T) {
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
	var valid int
	queryRowArgs(t, `SELECT voided_at IS NOT NULL FROM coaching_referral_codes WHERE code=$1`, []any{code}, &voided)
	queryRowArgs(t, `SELECT count(*) FROM coaching_referral_counts WHERE referral_code=$1 AND canceled_at IS NULL`,
		[]any{code}, &valid)
	if voided || valid != 1 {
		t.Fatalf("partial refund voided=%v valid counts=%d", voided, valid)
	}
	if n := scalar(t, `SELECT count(*) FROM referral_grants WHERE referrer_id=$1 AND status='available'`, ownerID); n != 1 {
		t.Fatalf("available grants after partial refund %d", n)
	}
}

// 確保中クーポンは起点返金で中断されず、戻すときに取り消される。
func TestCoachingReferralOriginRefundReservedCouponCanceledOnRelease(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setupIsolatedStripe(t)
	admin := adminToken(t, h)
	ownerID, owner := demoRequester(t, h, admin)
	origin, _, coupon := grantWithOrigin(t, h, admin, owner, ownerID)

	var friendReq string
	queryRowArgs(t, `SELECT review_request_id::text FROM referral_grants WHERE referrer_id=$1`, []any{ownerID}, &friendReq)
	rbActivate(t, h, owner, friendReq)
	coach, _ := onDutyCoach(t, h, admin)
	setStandardPrice(t, coach, 1500)
	id, status, body := couponReview(t, h, owner, coach, map[string]any{"coupon_id": coupon})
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
	if n := scalar(t, `SELECT count(*) FROM referral_grants WHERE referrer_id=$1 AND status='canceled'`, ownerID); n != 1 {
		t.Fatalf("canceled grants %d", n)
	}
	if activeCodeCount(t, ownerID) != 0 {
		t.Fatal("voided cycle reopened after reserved coupon release")
	}
}
