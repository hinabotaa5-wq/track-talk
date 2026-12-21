package httpx

// #2121 レーンC: USD紹介両方20%OFFの検証。
// 初回割引の可否、sales tax の課税価格、経過措置、down migration の安全側。

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/salestax"
)

func reserveReferralDiscount(t *testing.T, f *usdReferralFixture, buyer uuid.UUID, code string, price int64) (int64, usdDiscountSnapshot, error) {
	t.Helper()
	req := reviewRequestReq{
		ReferralCode: code, ReferralDiscount: true,
		USDCheckout: &usdReviewCheckoutRequest{},
	}
	var estDiscount int64
	var snap usdDiscountSnapshot
	var err error
	err = f.s.tx(f.ctx, func(q *db.Queries) error {
		est, s, e := reserveUSDReviewCoupon(f.ctx, q, buyer, uuid.NewString(), req, price, time.Now().UTC())
		estDiscount, snap = est.DiscountMinor, s
		return e
	})
	return estDiscount, snap, err
}

// discountErrCode は理由コード（referral_discount_unavailable:self 等）を返す。
func discountErrCode(err error) string {
	var e *ticketRuleError
	if errors.As(err, &e) {
		return e.code
	}
	if err == nil {
		return ""
	}
	return err.Error()
}

// USD初回購入は20%OFF。2回目・自己紹介・無効コード・初回でない購入は
// 理由付きで断られ、黙って定価にならない。
func TestUSDReferralFirstPurchaseDiscount(t *testing.T) {
	f := newUSDReferralFixture(t)

	buyer := f.profile()
	discount, snap, err := reserveReferralDiscount(t, f, buyer, f.code, 9999)
	if err != nil || discount != 1999 {
		t.Fatalf("first discount=%d err=%v, want 1999", discount, err)
	}
	if snap.kind != "referral_code" || snap.percent != 20 || snap.gross != 1999 ||
		snap.referrer == nil || *snap.referrer != f.owner || snap.code != f.code {
		t.Fatalf("snapshot %+v", snap)
	}

	// 自己紹介・無効コード。
	if _, _, err := reserveReferralDiscount(t, f, f.owner, f.code, 10000); err == nil ||
		discountErrCode(err) != "referral_discount_unavailable:self" {
		t.Fatalf("self discount err=%v", err)
	}
	invalid := "!!!!!!"
	if _, _, err := reserveReferralDiscount(t, f, f.profile(), invalid, 10000); err == nil ||
		discountErrCode(err) != "referral_discount_unavailable:invalid" {
		t.Fatalf("invalid discount err=%v", err)
	}

	// 購入が数えられた後の2回目は already_counted。
	f.friendPurchase(t, buyer, time.Now().UTC().Add(time.Hour))
	if _, _, err := reserveReferralDiscount(t, f, buyer, f.code, 10000); err == nil ||
		discountErrCode(err) != "referral_discount_unavailable:already_counted" {
		t.Fatalf("second discount err=%v", err)
	}

	// 紹介なしで購入済みの人は初回ではない。
	other := f.profile()
	orderID := uuid.NewString()
	f.exec(`INSERT INTO commerce_orders(order_id,user_id,coach_id,product,state,is_test,paid_at)
		VALUES($1,$2,$3,'standard','in_progress',false,now())`, orderID, other, f.owner)
	if _, _, err := reserveReferralDiscount(t, f, other, f.code, 10000); err == nil ||
		discountErrCode(err) != "referral_discount_unavailable:not_first_purchase" {
		t.Fatalf("not-first discount err=%v", err)
	}

	// 重ねがけは明示エラー。
	req := reviewRequestReq{
		ReferralCode: f.code, ReferralDiscount: true, UseCoupon: true,
		USDCheckout: &usdReviewCheckoutRequest{},
	}
	err = f.s.tx(f.ctx, func(q *db.Queries) error {
		_, _, e := reserveUSDReviewCoupon(f.ctx, q, f.profile(), uuid.NewString(), req, 10000, time.Now().UTC())
		return e
	})
	if err == nil || discountErrCode(err) != "discount_stacking_not_allowed" {
		t.Fatalf("stacking err=%v", err)
	}
}

type stubTaxRate struct {
	bps  int64
	base int64
}

func (s *stubTaxRate) RateBps(state string, addr salestax.Address, base int64) (int64, error) {
	s.base = base
	return s.bps, nil
}

// sales tax の課税価格は割引後で、見積り（us-tax-quote と同じ計算）と
// 確定額（usdQuoteFromSalesTax）が一致する。
func TestUSDReferralDiscountSalesTaxBase(t *testing.T) {
	f := newUSDReferralFixture(t)
	price := int64(10000)
	discount, _, err := reserveReferralDiscount(t, f, f.profile(), f.code, price)
	if err != nil || discount != 2000 {
		t.Fatalf("discount=%d err=%v", discount, err)
	}
	// 見積り側（sales_tax_quote.go）も同じ price*20/100 を使う。
	if quoteDiscount := price * int64(referralDiscountPercent) / 100; quoteDiscount != discount {
		t.Fatalf("quote discount %d != checkout discount %d", quoteDiscount, discount)
	}
	provider := &stubTaxRate{bps: 600} // KY 6%
	addr := salestax.Address{Name: "Test", Line1: "100 Main St", City: "Louisville",
		State: "KY", ZIP: "40202", Country: "US"}
	tax, err := salestax.Calculate(price, discount, addr, true, provider)
	if err != nil {
		t.Fatal(err)
	}
	// 課税基礎は割引後 8000、税 480、総額 8480（定価課税なら税600）。
	if provider.base != 8000 || tax.TaxCents != 480 || tax.TotalCents != 8480 {
		t.Fatalf("tax base=%d quote=%+v", provider.base, tax)
	}
	quote, err := usdQuoteFromSalesTax(tax)
	if err != nil {
		t.Fatal(err)
	}
	if quote.PriceCents != price || quote.CouponCents != discount ||
		quote.TaxCents != tax.TaxCents || quote.TotalCents != tax.TotalCents {
		t.Fatalf("confirmed quote %+v != estimate %+v", quote, tax)
	}
	if err := tax.EnsureChargeMatches(quote.TotalCents); err != nil {
		t.Fatal(err)
	}
}

// 経過措置（000295 up 末尾）: 進行中カウント1件ごとに20%OFF pending を
// 付与対象にし、米国未ペアも移行する。取消し・返金・365日超は対象外。
func TestReferralBothTransitionalMigration(t *testing.T) {
	f := newUSDReferralFixture(t)

	// 国内: 進行中カウント1件（capture済み・特典未付与）。
	domReferrer, domBuyer := f.profile(), f.profile()
	paymentID := uuid.New()
	f.exec(`INSERT INTO review_payments(id,request_id,payer_id,method,amount_yen,checkout_session_id,checkout_url,session_expires_at,payment_intent_id,status,authorized_at,captured_at)
		VALUES($1::uuid,NULL,$2,'card',500,'cs-'||$1::text,'https://example.test',now(),'pi-'||$1::text,'captured',now(),now())`,
		paymentID, domBuyer)
	f.exec(`INSERT INTO coaching_referral_counts(referrer_id,buyer_id,review_payment_id,referral_code)
		VALUES($1,$2,$3,$4)`, domReferrer, domBuyer, paymentID, f.code)
	// 国内: 取消し済みカウントは対象外。
	canceledBuyer := f.profile()
	payment2 := uuid.New()
	f.exec(`INSERT INTO review_payments(id,request_id,payer_id,method,amount_yen,checkout_session_id,checkout_url,session_expires_at,payment_intent_id,status,authorized_at,captured_at)
		VALUES($1::uuid,NULL,$2,'card',500,'cs-'||$1::text,'https://example.test',now(),'pi-'||$1::text,'captured',now(),now())`,
		payment2, canceledBuyer)
	f.exec(`INSERT INTO coaching_referral_counts(referrer_id,buyer_id,review_payment_id,referral_code,canceled_at)
		VALUES($1,$2,$3,$4,now())`, domReferrer, canceledBuyer, payment2, f.code)

	// 米国: 未ペア1件（365日以内）＋対象外2件（365日超・返金済み注文）。
	usReferrer := f.profile()
	mkUnpaired := func(purchasedAgo string, state string) string {
		referee := f.profile()
		orderID := uuid.NewString()
		f.exec(`INSERT INTO commerce_orders(order_id,user_id,coach_id,product,state,is_test,paid_at)
			VALUES($1,$2,$3,'standard',$4,false,now())`, orderID, referee, f.owner, state)
		f.exec(`INSERT INTO commerce_referral_counts(count_id,order_id,referrer_id,referee_id,purchased_at,status)
			VALUES($1,$2,$3,$4,now()-$5::interval,'unpaired')`,
			"legacy:"+orderID, orderID, usReferrer, referee, purchasedAgo)
		return orderID
	}
	usOrder := mkUnpaired("1 day", "in_progress")
	oldOrder := mkUnpaired("400 days", "in_progress")
	refundedOrder := mkUnpaired("1 day", "canceled_refunded")

	// migration 本体の経過措置ブロックをそのまま実行する。
	src, err := os.ReadFile("../../migrations/000295_referral_both_20off.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	idx := strings.Index(string(src), "-- 経過措置")
	if idx < 0 {
		t.Fatal("transitional block not found")
	}
	if _, err := f.s.pool.Exec(f.ctx, string(src)[idx:]); err != nil {
		t.Fatal(err)
	}

	var domGrants int
	if err := f.s.pool.QueryRow(f.ctx,
		`SELECT count(*) FROM referral_grants g JOIN coaching_coupons c ON c.id=g.coaching_coupon_id
		 WHERE g.referrer_id=$1 AND g.buyer_id=$2 AND g.status='pending'
		   AND c.status='pending' AND c.discount_percent=20`, domReferrer, domBuyer).Scan(&domGrants); err != nil || domGrants != 1 {
		t.Fatalf("domestic transitional grants=%d err=%v", domGrants, err)
	}
	if err := f.s.pool.QueryRow(f.ctx,
		`SELECT count(*) FROM referral_grants WHERE referrer_id=$1 AND buyer_id=$2`,
		domReferrer, canceledBuyer).Scan(&domGrants); err != nil || domGrants != 0 {
		t.Fatalf("canceled count granted=%d err=%v", domGrants, err)
	}
	var usStatus, countStatus string
	if err := f.s.pool.QueryRow(f.ctx,
		`SELECT g.status, c.status FROM referral_grants g
		 JOIN commerce_coupons c ON c.coupon_id=g.commerce_coupon_id
		 WHERE g.order_id=$1 AND c.discount_percent=20`, usOrder).Scan(&usStatus, &countStatus); err != nil ||
		usStatus != "pending" || countStatus != "pending" {
		t.Fatalf("us transitional grant=%q coupon=%q err=%v", usStatus, countStatus, err)
	}
	if err := f.s.pool.QueryRow(f.ctx,
		`SELECT status FROM commerce_referral_counts WHERE order_id=$1`, usOrder).Scan(&countStatus); err != nil || countStatus != "granted" {
		t.Fatalf("us count status=%q err=%v", countStatus, err)
	}
	for _, excluded := range []string{oldOrder, refundedOrder} {
		var n int
		if err := f.s.pool.QueryRow(f.ctx,
			`SELECT count(*) FROM referral_grants WHERE order_id=$1`, excluded).Scan(&n); err != nil || n != 0 {
			t.Fatalf("excluded order %s granted=%d err=%v", excluded, n, err)
		}
	}
}

// down migration: 20%クーポン・grant・相殺記録がある状態では 000295 は
// 下げずに失敗し、000296 down は無操作。データが無ければ下げられる
// （いずれも tx 内で実行し rollback して DB を変えない）。
func TestReferralBothDownMigrationGuard(t *testing.T) {
	f := newUSDReferralFixture(t)
	// 20% grant と相殺記録を作る。
	f.friendPurchase(t, f.profile(), time.Now().UTC().Add(time.Hour))
	if _, err := f.s.q.ReferralOffsetApply(f.ctx, f.owner, "USD", 100, "test", "down-guard-"+uuid.NewString()); err != nil {
		t.Fatal(err)
	}
	down296, err := os.ReadFile("../../migrations/000296_validate_referral_both_20off_checks.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	down295, err := os.ReadFile("../../migrations/000295_referral_both_20off.down.sql")
	if err != nil {
		t.Fatal(err)
	}

	tx, err := f.s.pool.Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(f.ctx, string(down296)); err != nil {
		t.Fatalf("000296 down: %v", err)
	}
	if _, err := tx.Exec(f.ctx, string(down295)); err == nil ||
		!strings.Contains(err.Error(), "cannot roll back 000295") {
		t.Fatalf("000295 down with 20%% data err=%v", err)
	}
	if err := tx.Rollback(f.ctx); err != nil {
		t.Fatal(err)
	}

	// データを消した tx 内では下げられる（rollback で元に戻す）。
	tx, err = f.s.pool.Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(f.ctx)
	for _, sql := range []string{
		`DELETE FROM referral_grants`,
		`DELETE FROM referral_offset_events`,
		`DELETE FROM referral_offsets`,
		`DELETE FROM commerce_coupon_events WHERE coupon_id IN (SELECT coupon_id FROM commerce_coupons WHERE discount_percent=20)`,
		`DELETE FROM commerce_coupons WHERE discount_percent=20`,
		`DELETE FROM coaching_coupons WHERE discount_percent=20`,
		`UPDATE review_requests SET discount_kind=NULL WHERE discount_kind IS NOT NULL`,
		`UPDATE commerce_us_checkouts SET discount_kind=NULL WHERE discount_kind IS NOT NULL`,
	} {
		if _, err := tx.Exec(f.ctx, sql); err != nil {
			t.Fatalf("cleanup %q: %v", sql, err)
		}
	}
	if _, err := tx.Exec(f.ctx, string(down295)); err != nil {
		t.Fatalf("000295 down without data: %v", err)
	}
	var exists bool
	if err := tx.QueryRow(f.ctx,
		`SELECT to_regclass('referral_grants') IS NOT NULL`).Scan(&exists); err != nil || exists {
		t.Fatalf("referral_grants still exists after down: %v %v", exists, err)
	}
}
