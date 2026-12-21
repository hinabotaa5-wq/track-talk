package httpx_test

// #2154: 紹介者が特典クーポンを使ったまま退会したあとでも、友達の返金・チャージバック・
// チャージバック勝ちの反映が失敗しない（相殺する相手がいないので相殺額0で取り消す）。

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// rbUsedThenWithdrawn は、友達1人分の特典クーポンを紹介者が使い切ってから退会した状態を作る。
func rbUsedThenWithdrawn(t *testing.T, h http.Handler, admin string) (ownerID, buyerID uuid.UUID, friendReq string) {
	t.Helper()
	ownerID, owner, code := rbOwner(t, h, admin)
	buyerID, _, friendReq = rbFriend(t, h, admin, code)
	rbActivate(t, h, owner, friendReq)
	_, coupon, _, _ := rbGrant(t, ownerID, buyerID)
	coachID, coachTok := onDutyCoach(t, h, admin)
	setStandardPrice(t, coachID, 5000)
	useReq, status, body := couponReview(t, h, owner, coachID, map[string]any{"coupon_id": coupon})
	if status != http.StatusCreated || !strings.Contains(body, `"coupon_discount_yen":1000`) {
		t.Fatalf("use coupon %d %s", status, body)
	}
	authorizeReview(t, h, useReq, "pi_card_"+uuid.NewString())
	rbReturn(t, h, coachTok, useReq)
	if got := couponStatus(t, coupon); got != "used" {
		t.Fatalf("coupon %s", got)
	}
	if rec := tick(t, h, "tick-secret"); rec.Code != 200 {
		t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
	}
	withdrawAccount(t, h, owner)
	if n := scalar(t, `SELECT count(*) FROM referral_grants WHERE buyer_id=$1 AND referrer_id IS NULL`, buyerID); n != 1 {
		t.Fatalf("grant referrer not cleared by withdrawal: %d", n)
	}
	return ownerID, buyerID, friendReq
}

func withdrawnGrant(t *testing.T, buyer uuid.UUID) (status string, offset int, chargeback bool) {
	t.Helper()
	queryRowArgs(t, `SELECT status, offset_amount_minor, chargeback_canceled_at IS NOT NULL FROM referral_grants WHERE buyer_id=$1`,
		[]any{buyer}, &status, &offset, &chargeback)
	return
}

// 紹介者の退会後に友達の購入を返金 → 返金の反映が成功し、grant は相殺0で取り消される。
func TestReferralWithdrawnReferrerFriendRefund(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	ownerID, buyerID, friendReq := rbUsedThenWithdrawn(t, h, admin)
	execSQLArgs(t, `UPDATE review_payments SET refunded_yen=amount_yen, status='refunded', refunded_at=now() WHERE request_id=$1`, friendReq)
	if gs, off, _ := withdrawnGrant(t, buyerID); gs != "canceled" || off != 0 {
		t.Fatalf("grant after refund %s offset %d", gs, off)
	}
	if n := scalar(t, `SELECT count(*) FROM referral_offset_events WHERE owner_id=$1`, ownerID); n != 0 {
		t.Fatalf("offset events for withdrawn referrer %d", n)
	}
}

// 紹介者の退会後に友達がチャージバック → 異議の反映が成功し、勝てば grant が戻る。
func TestReferralWithdrawnReferrerFriendChargebackAndWon(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	_, buyerID, friendReq := rbUsedThenWithdrawn(t, h, admin)
	intent, amount := rbIntentAmount(t, friendReq)
	dpID := "dp_2154_" + uuid.NewString()
	rbDispute(t, h, "charge.dispute.created", dpID, intent, "needs_response", amount)
	if gs, off, cb := withdrawnGrant(t, buyerID); gs != "canceled" || off != 0 || !cb {
		t.Fatalf("grant after dispute %s offset %d chargeback %v", gs, off, cb)
	}
	rbDispute(t, h, "charge.dispute.closed", dpID, intent, "won", amount)
	if gs, _, cb := withdrawnGrant(t, buyerID); gs != "available" || cb {
		t.Fatalf("grant after won %s chargeback %v", gs, cb)
	}
}
