package httpx

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/commerce"
)

// #2152: USD 単位返金の coupon_return は、実際にクーポン残高（率クーポンは使用1回）を
// 戻したときだけ、戻した額で記録する。返金額・クーポンの戻し方そのものは変えない。

type couponReturnTTM struct{}

func (couponReturnTTM) RateMicros(_ context.Context, _ string, _ time.Time) (int64, time.Time, error) {
	return 150_000_000, time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC), nil
}

type couponReturnFixture struct {
	s       *Server
	orderID string
	units   []string
}

// seedCouponReturnOrder は2単位（group・summary）の USD 注文と取引記録を作る。
// 単位はどちらも返金承認済み（Stripe 返金後の確定待ち）。
func seedCouponReturnOrder(t *testing.T, couponID string) couponReturnFixture {
	t.Helper()
	s := commerceTestServer(t)
	s.ttmRateProvider = couponReturnTTM{}
	ctx := context.Background()
	orderID := "coupon-return-" + uuid.NewString()
	units := []string{orderID + "-g1", orderID + "-s"}
	paid := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	if _, err := s.createCommerceOrder(ctx, commerceOrderInput{
		OrderID: orderID, UserID: uuid.New(), CoachID: uuid.New(), Product: "premium",
		State: commerce.OrderInProgress, IsTest: commerce.No, PaidAt: &paid,
		Units: []commerceUnitInput{
			{UnitID: units[0], Kind: commerce.UnitGroup, State: commerce.RefundApproved},
			{UnitID: units[1], Kind: commerce.UnitSummary, State: commerce.RefundApproved},
		},
	}); err != nil {
		t.Fatal(err)
	}
	var coupon any
	kind := "referral_code"
	if couponID != "" {
		coupon, kind = couponID, "coupon"
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO order_records
		(order_id, user_id, coach_id, product, contracted_at, declared_country, declared_state,
		 billing_state, currency, price_minor, coupon_minor, tax_minor, charged_minor, coupon_id,
		 payment_id, status, retain_until, discount_kind)
		VALUES ($1,$2,$3,'premium',$4,'US','KY','KY','USD',20000,2000,1080,19080,$5,$6,'paid','2033-12-31',$7)`,
		orderID, uuid.New(), uuid.New(), paid, coupon, "pi_cr_"+uuid.NewString(), kind); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO order_record_units
		(order_id, unit_index, weight, allocation_minor, status)
		VALUES ($1,0,1,9000,'pending'), ($1,1,1,9000,'pending')`, orderID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// retain_until のガードがあるため、保持期間削除の印を立てたトランザクションで消す。
		ctx := context.Background()
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, `SELECT set_config('tracktalk.retention_delete', 'on', true)`); err != nil {
			t.Error(err)
			return
		}
		if _, err := tx.Exec(ctx, `DELETE FROM order_records WHERE order_id=$1`, orderID); err != nil {
			t.Error(err)
			return
		}
		if err := tx.Commit(ctx); err != nil {
			t.Error(err)
		}
	})
	return couponReturnFixture{s: s, orderID: orderID, units: units}
}

func (f couponReturnFixture) refund(t *testing.T, couponID string, unit int, fully bool, restore int64) {
	t.Helper()
	plan := usdRefundPlan{
		orderID: f.orderID, unitID: f.units[unit], unitIndex: unit, couponID: couponID,
		inc:   commerce.RefundIncrement{Gross: 10000, Cash: 9540, CouponRestore: restore, Tax: 540},
		fully: fully,
	}
	if _, err := f.s.finalizeUSDUnitRefund(context.Background(), plan, "re_"+f.units[unit],
		time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("finalize unit %d: %v", unit, err)
	}
}

func (f couponReturnFixture) eventSum(t *testing.T, kind string) (count, sum int64) {
	t.Helper()
	if err := f.s.pool.QueryRow(context.Background(), `SELECT count(*), COALESCE(sum(amount_minor),0)
		FROM order_record_events WHERE order_id=$1 AND kind=$2`, f.orderID, kind).Scan(&count, &sum); err != nil {
		t.Fatal(err)
	}
	return count, sum
}

func insertCouponReturnCoupon(t *testing.T, s *Server, couponID, sql string, args ...any) {
	t.Helper()
	if _, err := s.pool.Exec(context.Background(), sql, append([]any{couponID}, args...)...); err != nil {
		t.Fatal(err)
	}
}

func couponState(t *testing.T, s *Server, couponID string) (balance int64, status string, reserved *string) {
	t.Helper()
	if err := s.pool.QueryRow(context.Background(),
		`SELECT balance_minor, status, reserved_order_id FROM commerce_coupons WHERE coupon_id=$1`,
		couponID).Scan(&balance, &status, &reserved); err != nil {
		t.Fatal(err)
	}
	return balance, status, reserved
}

// 1: 紹介コード割引（クーポンなし）の全額返金では coupon_return を記録しない。現金・税は従来どおり。
func TestUSDRefundCouponReturnReferralCodeDiscount(t *testing.T) {
	f := seedCouponReturnOrder(t, "")
	f.refund(t, "", 0, false, 1000)
	f.refund(t, "", 1, true, 1000)
	if n, _ := f.eventSum(t, "coupon_return"); n != 0 {
		t.Fatalf("coupon_return=%d want 0", n)
	}
	if n, sum := f.eventSum(t, "refund"); n != 2 || sum != 2*9540 {
		t.Fatalf("refund events=%d sum=%d", n, sum)
	}
	if n, sum := f.eventSum(t, "tax_adjustment"); n != 2 || sum != 2*540 {
		t.Fatalf("tax events=%d sum=%d", n, sum)
	}
}

// 2: 率クーポンは部分返金で戻らず記録もない。全額返金で使用1回が戻り、戻した額で1件。
func TestUSDRefundCouponReturnPercentage(t *testing.T) {
	couponID := "cr-pct-" + uuid.NewString()
	f := seedCouponReturnOrder(t, couponID)
	insertCouponReturnCoupon(t, f.s, couponID, `INSERT INTO commerce_coupons
		(coupon_id, owner_id, currency, face_minor, min_price_minor, discount_percent, expiry_months, balance_minor,
		 status, issued_at, available_at, expires_at, reservation_id, reserved_order_id)
		VALUES ($1, $2, 'USD', 0, 0, 20, 6, 0, 'used', now(), now(), now()+interval '6 months', 'rsv-1', $3)`,
		uuid.New(), f.orderID)
	f.refund(t, couponID, 0, false, 1000)
	if n, _ := f.eventSum(t, "coupon_return"); n != 0 {
		t.Fatalf("partial: coupon_return=%d want 0", n)
	}
	if _, status, _ := couponState(t, f.s, couponID); status != "used" {
		t.Fatalf("partial: coupon status=%s want used", status)
	}
	f.refund(t, couponID, 1, true, 1000)
	if n, sum := f.eventSum(t, "coupon_return"); n != 1 || sum != 1000 {
		t.Fatalf("full: coupon_return=%d sum=%d want 1/1000", n, sum)
	}
	if _, status, reserved := couponState(t, f.s, couponID); status != "available" || reserved != nil {
		t.Fatalf("full: coupon status=%s reserved=%v", status, reserved)
	}
}

// 3: 固定額クーポンの部分返金は、戻した残高と coupon_return が一致する（額面で頭打ちでも一致）。
func TestUSDRefundCouponReturnFixedPartial(t *testing.T) {
	couponID := "cr-fixed-" + uuid.NewString()
	f := seedCouponReturnOrder(t, couponID)
	insertCouponReturnCoupon(t, f.s, couponID, `INSERT INTO commerce_coupons
		(coupon_id, owner_id, currency, face_minor, min_price_minor, expiry_months, balance_minor,
		 status, issued_at, available_at, expires_at, reservation_id, reserved_order_id)
		VALUES ($1, $2, 'USD', 2000, 2000, 6, 1400, 'available', now(), now(), now()+interval '6 months', 'rsv-2', $3)`,
		uuid.New(), f.orderID)
	f.refund(t, couponID, 0, false, 1000)
	balance, _, _ := couponState(t, f.s, couponID)
	n, sum := f.eventSum(t, "coupon_return")
	if balance != 2000 || n != 1 || sum != 600 {
		t.Fatalf("balance=%d coupon_return=%d sum=%d want 2000/1/600", balance, n, sum)
	}
}

// 4: 期限切れで戻せないときは coupon_return を記録しない。
func TestUSDRefundCouponReturnExpired(t *testing.T) {
	couponID := "cr-exp-" + uuid.NewString()
	f := seedCouponReturnOrder(t, couponID)
	insertCouponReturnCoupon(t, f.s, couponID, `INSERT INTO commerce_coupons
		(coupon_id, owner_id, currency, face_minor, min_price_minor, expiry_months, balance_minor,
		 status, issued_at, available_at, expires_at)
		VALUES ($1, $2, 'USD', 2000, 2000, 6, 0, 'used', '2026-01-01', '2026-01-01', '2026-07-01')`,
		uuid.New())
	f.refund(t, couponID, 0, false, 1000)
	if n, _ := f.eventSum(t, "coupon_return"); n != 0 {
		t.Fatalf("coupon_return=%d want 0", n)
	}
	if n, _ := f.eventSum(t, "refund"); n != 1 {
		t.Fatalf("refund events=%d want 1", n)
	}
}

// 5: 起点返金で解消済みのペアのクーポンは取り消し、coupon_return を記録しない。
func TestUSDRefundCouponReturnDissolvedPair(t *testing.T) {
	couponID := "cr-pair-" + uuid.NewString()
	f := seedCouponReturnOrder(t, couponID)
	pairKey := "pair-" + uuid.NewString()
	if _, err := f.s.pool.Exec(context.Background(), `INSERT INTO commerce_coupon_pairs
		(pair_key, referrer_id, seq, currency, face_minor, min_price_minor, expiry_months, dissolved, formed_at)
		VALUES ($1, $2, 1, 'USD', 2000, 2000, 6, true, now())`, pairKey, uuid.New()); err != nil {
		t.Fatal(err)
	}
	insertCouponReturnCoupon(t, f.s, couponID, `INSERT INTO commerce_coupons
		(coupon_id, owner_id, pair_key, currency, face_minor, min_price_minor, expiry_months, balance_minor,
		 status, issued_at, available_at, expires_at)
		VALUES ($1, $2, $3, 'USD', 2000, 2000, 6, 0, 'used', now(), now(), now()+interval '6 months')`,
		uuid.New(), pairKey)
	f.refund(t, couponID, 0, false, 1000)
	if n, _ := f.eventSum(t, "coupon_return"); n != 0 {
		t.Fatalf("coupon_return=%d want 0", n)
	}
	if balance, status, _ := couponState(t, f.s, couponID); status != "canceled" || balance != 0 {
		t.Fatalf("coupon status=%s balance=%d want canceled/0", status, balance)
	}
}

// 7: 同じ返金を2回流しても記録は1件。
func TestUSDRefundCouponReturnIdempotent(t *testing.T) {
	couponID := "cr-idem-" + uuid.NewString()
	f := seedCouponReturnOrder(t, couponID)
	insertCouponReturnCoupon(t, f.s, couponID, `INSERT INTO commerce_coupons
		(coupon_id, owner_id, currency, face_minor, min_price_minor, expiry_months, balance_minor,
		 status, issued_at, available_at, expires_at)
		VALUES ($1, $2, 'USD', 2000, 2000, 6, 0, 'used', now(), now(), now()+interval '6 months')`,
		uuid.New())
	f.refund(t, couponID, 0, false, 1000)
	f.refund(t, couponID, 0, false, 1000)
	balance, _, _ := couponState(t, f.s, couponID)
	n, sum := f.eventSum(t, "coupon_return")
	if balance != 1000 || n != 1 || sum != 1000 {
		t.Fatalf("balance=%d coupon_return=%d sum=%d want 1000/1/1000", balance, n, sum)
	}
	if n, _ := f.eventSum(t, "refund"); n != 1 {
		t.Fatalf("refund events=%d want 1", n)
	}
}
