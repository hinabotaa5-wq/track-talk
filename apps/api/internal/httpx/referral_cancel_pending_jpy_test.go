package httpx_test

// #2148: 国内の特典クーポンが確保中に取消し待ちになったまま、返却で使用されたとき・
// 未払いの依頼が2時間で消えたときに、取消しが確定することを固定する。

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// rbReservedForPendingCancel は、友達1人分の特典クーポンを有効化して ¥5,000 の依頼に確保する。
func rbReservedForPendingCancel(t *testing.T, h http.Handler, admin string) (ownerID, buyerID uuid.UUID, coupon, friendReq, useReq, useCoachTok string) {
	t.Helper()
	ownerID, owner, code := rbOwner(t, h, admin)
	buyerID, _, friendReq = rbFriend(t, h, admin, code)
	rbActivate(t, h, owner, friendReq)
	_, coupon, _, _ = rbGrant(t, ownerID, buyerID)
	coachID, coachTok := onDutyCoach(t, h, admin)
	setStandardPrice(t, coachID, 5000)
	useReq, status, body := couponReview(t, h, owner, coachID, map[string]any{"coupon_id": coupon})
	if status != http.StatusCreated || !strings.Contains(body, `"coupon_discount_yen":1000`) {
		t.Fatalf("reserve %d %s", status, body)
	}
	return ownerID, buyerID, coupon, friendReq, useReq, coachTok
}

func rbGrantCanceledDetail(t *testing.T, referrer, buyer uuid.UUID) (status string, offset int, chargeback bool) {
	t.Helper()
	queryRowArgs(t, `SELECT status, offset_amount_minor, chargeback_canceled_at IS NOT NULL FROM referral_grants
		WHERE referrer_id=$1 AND buyer_id=$2`, []any{referrer, buyer}, &status, &offset, &chargeback)
	return
}

// 確保中に友達の購入が返金され取消し待ち → 返却で使用 → 相殺して取り消す。
func TestReferralCancelPendingCouponUsedByReturn(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	ownerID, buyerID, coupon, friendReq, useReq, coachTok := rbReservedForPendingCancel(t, h, admin)
	authorizeReview(t, h, useReq, "pi_card_"+uuid.NewString())
	execSQLArgs(t, `UPDATE review_payments SET refunded_yen=amount_yen, status='refunded', refunded_at=now() WHERE request_id=$1`, friendReq)
	if couponStatus(t, coupon) != "reserved" {
		t.Fatalf("coupon %s", couponStatus(t, coupon))
	}
	rbReturn(t, h, coachTok, useReq)
	if got := couponStatus(t, coupon); got != "used" {
		t.Fatalf("coupon after return %s", got)
	}
	if gs, off, _ := rbGrantCanceledDetail(t, ownerID, buyerID); gs != "canceled" || off != 1000 {
		t.Fatalf("grant after use %s offset %d", gs, off)
	}
	if n := scalar(t, `SELECT count(*) FROM referral_offset_events WHERE owner_id=$1 AND kind='grant_used_canceled' AND delta_minor=1000`, ownerID); n != 1 {
		t.Fatalf("offset events %d, want 1", n)
	}
	if got := rbOffset(t, ownerID, "JPY"); got != 1000 {
		t.Fatalf("offset balance %d, want 1000", got)
	}
}

// 同じ流れで友達がチャージバック → 使用で取り消され chargeback_canceled_at が入り、
// チャージバック勝ちで相殺が戻る。
func TestReferralCancelPendingCouponUsedThenChargebackWon(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	ownerID, buyerID, coupon, friendReq, useReq, coachTok := rbReservedForPendingCancel(t, h, admin)
	authorizeReview(t, h, useReq, "pi_card_"+uuid.NewString())
	if rec := tick(t, h, "tick-secret"); rec.Code != 200 {
		t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
	}
	intent, amount := rbIntentAmount(t, friendReq)
	dpID := "dp_2148_" + uuid.NewString()
	rbDispute(t, h, "charge.dispute.created", dpID, intent, "needs_response", amount)
	if couponStatus(t, coupon) != "reserved" {
		t.Fatalf("coupon %s", couponStatus(t, coupon))
	}
	rbReturn(t, h, coachTok, useReq)
	if gs, off, cb := rbGrantCanceledDetail(t, ownerID, buyerID); gs != "canceled" || off != 1000 || !cb {
		t.Fatalf("grant after use %s offset %d chargeback %v", gs, off, cb)
	}
	if got := rbOffset(t, ownerID, "JPY"); got != 1000 {
		t.Fatalf("offset balance %d, want 1000", got)
	}
	rbDispute(t, h, "charge.dispute.closed", dpID, intent, "won", amount)
	if got := rbOffset(t, ownerID, "JPY"); got != 0 {
		t.Fatalf("offset after won %d, want 0", got)
	}
	if gs, _, _ := rbGrantCanceledDetail(t, ownerID, buyerID); gs != "available" {
		t.Fatalf("grant after won %s", gs)
	}
}

// 取消し待ちの特典クーポンを確保した未払いの依頼が2時間で消える → クーポン・grant とも取り消される。
func TestReferralCancelPendingCouponOnDeletedUnpaidRequest(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	ownerID, buyerID, coupon, friendReq, useReq, _ := rbReservedForPendingCancel(t, h, admin)
	execSQLArgs(t, `UPDATE review_payments SET refunded_yen=amount_yen, status='refunded', refunded_at=now() WHERE request_id=$1`, friendReq)
	execSQLArgs(t, `UPDATE review_requests SET created_at=now()-interval '3 hours' WHERE id=$1`, useReq)
	for i := 0; i < 2; i++ {
		if rec := tick(t, h, "tick-secret"); rec.Code != 200 {
			t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
		}
	}
	if n := scalar(t, `SELECT count(*) FROM review_requests WHERE id=$1`, useReq); n != 0 {
		t.Fatalf("unpaid request kept %d", n)
	}
	if got := couponStatus(t, coupon); got != "canceled" {
		t.Fatalf("coupon %s, want canceled", got)
	}
	if gs, off, _ := rbGrantCanceledDetail(t, ownerID, buyerID); gs != "canceled" || off != 0 {
		t.Fatalf("grant %s offset %d", gs, off)
	}
}

// 取消し待ちでない場合は、未払いの依頼が消えるとクーポンは未使用に戻り、確保時に差し引いた相殺額も戻る。
func TestReferralCouponOnDeletedUnpaidRequestRestoresOffset(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	ownerID, owner, code := rbOwner(t, h, admin)
	buyerID, _, friendReq := rbFriend(t, h, admin, code)
	rbActivate(t, h, owner, friendReq)
	_, coupon, _, _ := rbGrant(t, ownerID, buyerID)
	execSQLArgs(t, `SELECT referral_offset_apply($1,'JPY',300,'test',$2)`, ownerID, "test-2148:"+ownerID.String())
	coachID, _ := onDutyCoach(t, h, admin)
	setStandardPrice(t, coachID, 5000)
	useReq, status, body := couponReview(t, h, owner, coachID, map[string]any{"coupon_id": coupon})
	if status != http.StatusCreated || !strings.Contains(body, `"coupon_discount_yen":700`) {
		t.Fatalf("reserve %d %s", status, body)
	}
	if got := rbOffset(t, ownerID, "JPY"); got != 0 {
		t.Fatalf("offset after reserve %d", got)
	}
	execSQLArgs(t, `UPDATE review_requests SET created_at=now()-interval '3 hours' WHERE id=$1`, useReq)
	if rec := tick(t, h, "tick-secret"); rec.Code != 200 {
		t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
	}
	if n := scalar(t, `SELECT count(*) FROM review_requests WHERE id=$1`, useReq); n != 0 {
		t.Fatalf("unpaid request kept %d", n)
	}
	if got := couponStatus(t, coupon); got != "unused" {
		t.Fatalf("coupon %s, want unused", got)
	}
	if got := rbOffset(t, ownerID, "JPY"); got != 300 {
		t.Fatalf("offset after delete %d, want 300", got)
	}
	if gs, _, _ := rbGrantCanceledDetail(t, ownerID, buyerID); gs != "available" {
		t.Fatalf("grant %s", gs)
	}
}
