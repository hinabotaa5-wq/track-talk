package orderrecord

import (
	"testing"
	"time"
)

var contracted = time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)

func usCapture() Capture {
	// P $50.00, coupon $13.00, tax $2.96, A = 5000-1300+296 = 3996.
	return Capture{
		OrderID: "ord_1", UserID: "user_1", CoachID: "coach_1",
		Product: "standard", ContractedAt: contracted,
		DeclaredCountry: "US", DeclaredState: "FL",
		Currency: "USD", PriceMinor: 5000, CouponMinor: 1300,
		TaxRateBps: 800, TaxMinor: 296, ChargedMinor: 3996,
		CouponID: "cpn_1", PaymentID: "pi_1", CheckoutID: "cs_1",
	}
}

// Test item 1: order-unit record with P/C/tax/A and Stripe ids reconciles.
func TestCaptureAndStripeReconciliation(t *testing.T) {
	c := usCapture()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	pay, err := NewEvent(c.OrderID, EventPayment, -1, contracted, "USD", c.ChargedMinor, 155_500_000, "pi_1")
	if err != nil {
		t.Fatal(err)
	}
	pay.ReceivedJPY = 6100
	refund, err := NewEvent(c.OrderID, EventRefund, -1, contracted.AddDate(0, 0, 3), "USD", 3996, 154_000_000, "re_1")
	if err != nil {
		t.Fatal(err)
	}
	lines := []StripeLine{
		{ObjectID: "pi_1", Kind: "payment", Currency: "USD", AmountMinor: 3996},
		{ObjectID: "re_1", Kind: "refund", Currency: "USD", AmountMinor: 3996},
	}
	if got := Reconcile([]Event{pay, refund}, lines); len(got) != 0 {
		t.Fatalf("unmatched: %v", got)
	}
	lines[1].AmountMinor = 3995
	if got := Reconcile([]Event{pay, refund}, lines); len(got) != 1 {
		t.Fatalf("amount mismatch not detected: %v", got)
	}
	bad := c
	bad.ChargedMinor++
	if err := bad.Validate(); err == nil {
		t.Fatal("A != P-C+T accepted")
	}
}

// Test item 2: premium deferred revenue recognized on delivery and expiry.
func TestPremiumDeferredRevenue(t *testing.T) {
	// Net sales $70.00, weights 3+3+1 = 7 (two groups of 3, summary 1).
	d, err := NewDeferred(7000, []int64{3, 3, 1})
	if err != nil {
		t.Fatal(err)
	}
	var sum int64
	for _, u := range d.Units {
		sum += u.AllocationMinor
	}
	if sum != 7000 || d.DeferredMinor != 7000 {
		t.Fatalf("allocation sum %d deferred %d", sum, d.DeferredMinor)
	}
	if err := d.Recognize(0, contracted.AddDate(0, 0, 2), false); err != nil {
		t.Fatal(err)
	}
	if d.Units[0].AllocationMinor != 3000 || d.RecognizedMinor != 3000 || d.DeferredMinor != 4000 {
		t.Fatalf("after delivery: %+v", d)
	}
	if err := d.Recognize(2, contracted.AddDate(0, 1, 0), true); err != nil {
		t.Fatal(err)
	}
	if d.RecognizedMinor != 4000 || d.DeferredMinor != 3000 {
		t.Fatalf("after expiry: %+v", d)
	}
	if err := d.RefundUnit(1); err != nil {
		t.Fatal(err)
	}
	if d.DeferredMinor != 0 || d.RefundedMinor != 3000 {
		t.Fatalf("after refund: %+v", d)
	}
	if err := d.Recognize(1, contracted, false); err == nil {
		t.Fatal("refunded unit recognized")
	}
	// Rounding: allocations still sum exactly for awkward amounts.
	d2, err := NewDeferred(1001, []int64{3, 3, 1})
	if err != nil {
		t.Fatal(err)
	}
	sum = 0
	for _, u := range d2.Units {
		sum += u.AllocationMinor
	}
	if sum != 1001 {
		t.Fatalf("rounding sum %d", sum)
	}
}

// Test item 3: sales / tax payable / coupon discount / reward separated.
func TestSeparation(t *testing.T) {
	s, err := usCapture().Separate()
	if err != nil {
		t.Fatal(err)
	}
	if s.GrossSalesMinor != 5000 || s.CouponDiscountMinor != 1300 ||
		s.NetSalesMinor != 3700 || s.TaxPayableMinor != 296 || s.ChargedMinor != 3996 {
		t.Fatalf("separation: %+v", s)
	}
	// Coupon deducted once: net + discount = gross, charged = net + tax.
	if s.NetSalesMinor+s.CouponDiscountMinor != s.GrossSalesMinor ||
		s.NetSalesMinor+s.TaxPayableMinor != s.ChargedMinor {
		t.Fatal("double deduction or tax in sales")
	}
	reward, err := NewEvent("ord_1", EventCoachReward, -1, contracted, "USD", 3500, 155_500_000, "")
	if err != nil {
		t.Fatal(err)
	}
	if reward.Kind == EventPayment || reward.JPYAmount != 5443 {
		t.Fatalf("reward event: %+v", reward)
	}
}

// Test item 4: accounting conversion uses recognition-date TTM only.
func TestTTMOnlyConversion(t *testing.T) {
	// $39.96 at TTM 155.5 = 6213.78 -> 6214 yen, round-half-up.
	jpy, err := ConvertJPY("USD", 3996, 155_500_000)
	if err != nil || jpy != 6214 {
		t.Fatalf("jpy %d err %v", jpy, err)
	}
	// GBP 17.50 at 210.25 = 3679.375 -> 3679.
	jpy, err = ConvertJPY("GBP", 1750, 210_250_000)
	if err != nil || jpy != 3679 {
		t.Fatalf("jpy %d err %v", jpy, err)
	}
	e, err := NewEvent("ord_1", EventDelivery, 0, contracted, "USD", 3996, 155_500_000, "")
	if err != nil {
		t.Fatal(err)
	}
	monthly := e
	monthly.RateSource = "monthly_pricing"
	if err := monthly.Validate(); err == nil {
		t.Fatal("monthly pricing rate accepted as accounting rate")
	}
	wrong := e
	wrong.JPYAmount++
	if err := wrong.Validate(); err == nil {
		t.Fatal("JPY amount inconsistent with TTM accepted")
	}
}

// Test item 5: retention per §9 table (US tax record 7 years).
func TestRetention(t *testing.T) {
	us := RetentionUntil("US", contracted)
	// Period end 2026-12-31 + 2 months + 7 years = 2034-02-28 (clamped).
	if us.Year() != 2034 || us.Month() != time.February {
		t.Fatalf("US retention %v", us)
	}
	jp := RetentionUntil("JP", contracted)
	if !jp.Equal(contracted.AddDate(6, 0, 0)) {
		t.Fatalf("JP retention %v", jp)
	}
	if !us.After(jp) {
		t.Fatal("US tax retention must be the longer")
	}
}

// Issue #1754 §4-3: chargeback・付随仕訳 kind と為替差損益の符号。
func TestEventKindsAndSign(t *testing.T) {
	for _, kind := range []string{EventChargeback, EventSellerTax, EventWiseFee, EventTaxPayment} {
		e, err := NewEvent("o1", kind, -1, contracted, "USD", 100, 150_000_000, "obj_1")
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if err := e.Validate(); err != nil {
			t.Fatalf("%s validate: %v", kind, err)
		}
	}
	// chargeback は Stripe オブジェクトID必須。
	if _, err := NewEvent("o1", EventChargeback, -1, contracted, "USD", 100, 150_000_000, ""); err == nil {
		t.Fatal("chargeback without stripe object id accepted")
	}
	fx, err := NewEvent("o1", EventFXDifference, -1, contracted, "USD", 100, 150_000_000, "")
	if err != nil {
		t.Fatal(err)
	}
	fx.Sign = -1
	if err := fx.Validate(); err != nil {
		t.Fatalf("fx loss sign: %v", err)
	}
	pay, err := NewEvent("o1", EventPayment, -1, contracted, "USD", 100, 150_000_000, "pi_1")
	if err != nil {
		t.Fatal(err)
	}
	pay.Sign = -1
	if err := pay.Validate(); err == nil {
		t.Fatal("negative sign on payment accepted")
	}
}

// #2160: 紹介コード割引（割引額あり・クーポンなし）の取引記録を受け付け、
// クーポンも紹介コードも無い割引は従来どおり拒否する。
func TestCaptureReferralDiscount(t *testing.T) {
	ref := usCapture()
	ref.CouponID, ref.ReferralDiscount = "", true
	if err := ref.Validate(); err != nil {
		t.Fatalf("referral discount capture: %v", err)
	}
	sep, err := ref.Separate()
	if err != nil || sep.CouponDiscountMinor != 1300 || sep.NetSalesMinor != 3700 {
		t.Fatalf("referral separation %+v err=%v", sep, err)
	}
	none := usCapture()
	none.CouponID = ""
	if err := none.Validate(); err != ErrRecord {
		t.Fatalf("discount without coupon or referral code: %v", err)
	}
	both := usCapture()
	both.ReferralDiscount = true
	if err := both.Validate(); err != ErrRecord {
		t.Fatalf("referral discount with coupon id: %v", err)
	}
	zero := usCapture()
	zero.CouponID, zero.ReferralDiscount = "", true
	zero.CouponMinor, zero.ChargedMinor = 0, 5296
	if err := zero.Validate(); err != ErrRecord {
		t.Fatalf("referral discount without amount: %v", err)
	}
}
