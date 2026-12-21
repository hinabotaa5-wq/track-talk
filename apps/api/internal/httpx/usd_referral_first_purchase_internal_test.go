package httpx

// #2153: 支払い画面を作れずに確保期限を過ぎた USD 紹介コード注文は、初回購入を消費しない。
// 進行中・支払い済みの注文の扱いは変えない。

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

// insertReferralCodeUSDCheckout は紹介コード割引の USD 注文と checkout 行を作る。
func insertReferralCodeUSDCheckout(t *testing.T, f *usdReferralFixture, buyer uuid.UUID, checkoutID *string, reservedUntil time.Time) string {
	t.Helper()
	orderID := uuid.NewString()
	f.exec(`INSERT INTO commerce_orders(order_id,user_id,coach_id,product,state,is_test)
		VALUES($1,$2,$3,'standard','undeclared',false)`, orderID, buyer, f.owner)
	f.exec(`INSERT INTO commerce_us_checkouts(order_id,request_digest,application,video_public_ids,billing_state,billing_zip,declared_state,price_cents,coupon_cents,tax_cents,total_cents,rate_bps,language,reserved_until,stripe_expires_at,checkout_id,discount_kind)
		VALUES ($1,repeat('a',32)::bytea,'{}',ARRAY['fixture'],'NY','10001','NY',10000,2000,0,8000,0,'en',$2,$2,$3,'referral_code')`,
		orderID, reservedUntil, checkoutID)
	return orderID
}

func firstPurchase(t *testing.T, f *usdReferralFixture, buyer uuid.UUID) bool {
	t.Helper()
	first, err := f.s.q.IsFirstPurchase(f.ctx, buyer)
	if err != nil {
		t.Fatal(err)
	}
	return first
}

func TestUSDReferralCodeCheckoutFirstPurchase(t *testing.T) {
	f := newUSDReferralFixture(t)
	now := time.Now().UTC()

	// 1. 画面作成に失敗（checkout_id なし）して確保期限を過ぎた → 初回のまま、紹介コード割引を再び使える。
	failed := f.profile()
	insertReferralCodeUSDCheckout(t, f, failed, nil, now.Add(-time.Minute))
	if !firstPurchase(t, f, failed) {
		t.Fatal("failed checkout past reservation consumed first purchase")
	}
	if _, reason, err := f.s.q.ReferralDiscountEligibility(f.ctx, failed, f.code); err != nil || reason != "" {
		t.Fatalf("discount after failed checkout reason=%q err=%v", reason, err)
	}

	// 2. 同じ状態で確保期限前 → 進行中として初回を消費する。
	holding := f.profile()
	insertReferralCodeUSDCheckout(t, f, holding, nil, now.Add(10*time.Minute))
	if firstPurchase(t, f, holding) {
		t.Fatal("checkout within reservation did not consume first purchase")
	}

	// 3. 画面作成済みで支払い待ち（閉じていない）→ 確保期限を過ぎていても初回を消費する。
	open := f.profile()
	session := "cs_test_" + uuid.NewString()
	insertReferralCodeUSDCheckout(t, f, open, &session, now.Add(-time.Minute))
	if firstPurchase(t, f, open) {
		t.Fatal("open checkout did not consume first purchase")
	}

	// 4. 支払い済みの USD 注文 → 初回ではない。履行前の全額返金で終わった注文だけ → 初回のまま。
	paid := f.profile()
	f.exec(`INSERT INTO commerce_orders(order_id,user_id,coach_id,product,state,is_test,paid_at)
		VALUES($1,$2,$3,'standard','in_progress',false,now())`, uuid.NewString(), paid, f.owner)
	if firstPurchase(t, f, paid) {
		t.Fatal("paid order kept first purchase")
	}
	refunded := f.profile()
	f.exec(`INSERT INTO commerce_orders(order_id,user_id,coach_id,product,state,is_test,paid_at)
		VALUES($1,$2,$3,'standard','canceled_refunded',false,now())`, uuid.NewString(), refunded, f.owner)
	if !firstPurchase(t, f, refunded) {
		t.Fatal("pre-fulfillment full refund consumed first purchase")
	}
}
