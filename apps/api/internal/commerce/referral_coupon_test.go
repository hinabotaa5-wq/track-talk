package commerce

import (
	"testing"
	"time"
)

var couponT0 = time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)

func count(id, order string, at time.Time) ReferralCount {
	return ReferralCount{ID: id, OrderID: order, RefereeID: "referee-" + id, PurchasedAt: at}
}

// Test item: 紹介帰属90日・ペア成立・pending発行が冪等であること
func TestAttributionWindowAndPairIdempotency(t *testing.T) {
	attr := Attribution{ReferrerID: "r1", RefereeID: "u1", RegisteredAt: couponT0}
	if !attr.CountsPurchase(couponT0) || !attr.CountsPurchase(couponT0.Add(AttributionWindow)) {
		t.Fatal("boundary purchases must count")
	}
	if attr.CountsPurchase(couponT0.Add(AttributionWindow + time.Second)) {
		t.Fatal("purchase after 90 days must not count")
	}
	if attr.CountsPurchase(couponT0.Add(-time.Second)) {
		t.Fatal("purchase before registration must not count")
	}
	self := Attribution{ReferrerID: "r1", RefereeID: "r1", RegisteredAt: couponT0}
	if self.CountsPurchase(couponT0) {
		t.Fatal("self-referral must not count")
	}

	terms, err := USCouponTerms(160_000_000)
	if err != nil {
		t.Fatal(err)
	}
	program := NewReferralProgram("r1", terms)
	pair, err := program.AddCount(count("c1", "o1", couponT0), couponT0)
	if err != nil || pair != nil {
		t.Fatalf("first count must carry over: pair=%v err=%v", pair, err)
	}
	pair, err = program.AddCount(count("c2", "o2", couponT0.Add(time.Hour)), couponT0.Add(time.Hour))
	if err != nil || pair == nil {
		t.Fatalf("second count must form a pair: err=%v", err)
	}
	if pair.Key != "r1#1" || len(program.Pairs()) != 1 {
		t.Fatalf("pair key/sequence wrong: %s pairs=%d", pair.Key, len(program.Pairs()))
	}
	for _, c := range pair.Coupons {
		if c.Status != CouponPending || c.BalanceMinor != 650 || c.OwnerID != "r1" {
			t.Fatalf("pending coupon wrong: %+v", c)
		}
	}
	// Replays of either count/order return the same pair, never re-issue.
	again, err := program.AddCount(count("c2", "o2", couponT0.Add(time.Hour)), couponT0.Add(2*time.Hour))
	if err != nil || again != pair || len(program.Pairs()) != 1 {
		t.Fatalf("replay must be idempotent: err=%v pairs=%d", err, len(program.Pairs()))
	}
	again, err = program.AddCount(count("cX", "o1", couponT0), couponT0.Add(2*time.Hour))
	if err != nil || again != pair || len(program.Pairs()) != 1 {
		t.Fatalf("same order under a new count ID must not double-count: err=%v", err)
	}
	// Coupon-funded orders never count.
	used := count("c3", "o3", couponT0)
	used.CouponUsed = true
	if _, err := program.AddCount(used, couponT0); err == nil {
		t.Fatal("coupon order must be rejected as a count")
	}
	// Third count goes to the next pair; the fourth completes it with seq 2.
	if pair2, _ := program.AddCount(count("c3", "o3", couponT0), couponT0); pair2 != nil {
		t.Fatal("third count must carry over")
	}
	pair2, err := program.AddCount(count("c4", "o4", couponT0), couponT0)
	if err != nil || pair2 == nil || pair2.Key != "r1#2" {
		t.Fatalf("second pair wrong: %+v err=%v", pair2, err)
	}
	// An unpaired count older than 12 months expires instead of pairing.
	stale := NewReferralProgram("r2", terms)
	if _, err := stale.AddCount(count("s1", "so1", couponT0), couponT0); err != nil {
		t.Fatal(err)
	}
	late := couponT0.Add(CarryoverWindow + time.Second)
	pair3, err := stale.AddCount(count("s2", "so2", late), late)
	if err != nil || pair3 != nil || len(stale.Unpaired()) != 1 {
		t.Fatalf("aged-out carryover must not pair: pair=%v unpaired=%d err=%v", pair3, len(stale.Unpaired()), err)
	}
}

// Test item: 提供完了＋14日経過で2枚同時に使用可能化すること
func TestPendingActivationAfterProvisionPlus14Days(t *testing.T) {
	terms, _ := USCouponTerms(160_000_000)
	program := NewReferralProgram("r1", terms)
	_, _ = program.AddCount(count("c1", "o1", couponT0), couponT0)
	pair, _ := program.AddCount(count("c2", "o2", couponT0), couponT0)
	done1 := couponT0.Add(48 * time.Hour)
	done2 := couponT0.Add(72 * time.Hour)
	outcomes := [2]OrderOutcome{
		{OrderID: "o1", ProvisionCompletedAt: done1, ProvidedUnits: 1},
		{OrderID: "o2", ProvisionCompletedAt: done2, ProvidedUnits: 6},
	}
	// One second before the later 14-day mark: still pending.
	dissolved, err := program.EvaluatePair(pair, outcomes, done2.Add(QualityClaimWindow-time.Second))
	if err != nil || dissolved || pair.Active {
		t.Fatalf("must stay pending: dissolved=%v active=%v err=%v", dissolved, pair.Active, err)
	}
	// Exactly at the mark both activate together.
	at := done2.Add(QualityClaimWindow)
	dissolved, err = program.EvaluatePair(pair, outcomes, at)
	if err != nil || dissolved || !pair.Active {
		t.Fatalf("must activate: dissolved=%v active=%v err=%v", dissolved, pair.Active, err)
	}
	for _, c := range pair.Coupons {
		if c.Status != CouponAvailable || !c.AvailableAt.Equal(at) {
			t.Fatalf("coupon not activated together: %+v", c)
		}
		want := AddCalendarMonths(at, 6)
		if !c.ExpiresAt.Equal(want) {
			t.Fatalf("expiry = %v, want %v", c.ExpiresAt, want)
		}
	}
	// Re-evaluation is a no-op.
	if dissolved, err := program.EvaluatePair(pair, outcomes, at.Add(time.Hour)); err != nil || dissolved {
		t.Fatalf("active pair re-evaluation must be a no-op: %v %v", dissolved, err)
	}
	// Refund of a source order after activation expires one unused coupon;
	// a used coupon is not recovered.
	if !program.OnSourceRefundAfterActivation(pair, at) {
		t.Fatal("one unused coupon must expire")
	}
	if pair.Coupons[0].Status != CouponExpired || pair.Coupons[1].Status != CouponAvailable {
		t.Fatalf("exactly one coupon expires: %s %s", pair.Coupons[0].Status, pair.Coupons[1].Status)
	}
}

// Pending dissolution: canceled or zero-provided order removes its count and
// the survivor returns to carryover (§5.3, §11.2).
func TestPendingDissolutionReturnsSurvivor(t *testing.T) {
	terms := JapanCouponTerms()
	program := NewReferralProgram("r1", terms)
	_, _ = program.AddCount(count("c1", "o1", couponT0), couponT0)
	pair, _ := program.AddCount(count("c2", "o2", couponT0), couponT0)
	outcomes := [2]OrderOutcome{
		{OrderID: "o1", ProvisionCompletedAt: couponT0.Add(48 * time.Hour), ProvidedUnits: 0},
		{OrderID: "o2", ProvisionCompletedAt: couponT0.Add(48 * time.Hour), ProvidedUnits: 1},
	}
	dissolved, err := program.EvaluatePair(pair, outcomes, couponT0.Add(96*time.Hour))
	if err != nil || !dissolved {
		t.Fatalf("zero-provided order must dissolve the pair: %v %v", dissolved, err)
	}
	for _, c := range pair.Coupons {
		if c.Status != CouponCanceled {
			t.Fatalf("pending coupons must cancel on dissolution: %s", c.Status)
		}
	}
	if len(program.Unpaired()) != 1 || program.Unpaired()[0].ID != "c2" {
		t.Fatalf("survivor must return to carryover: %+v", program.Unpaired())
	}
	// The survivor pairs with the next count.
	pair2, err := program.AddCount(count("c3", "o3", couponT0.Add(100*time.Hour)), couponT0.Add(100*time.Hour))
	if err != nil || pair2 == nil || pair2.Counts[0].ID != "c2" {
		t.Fatalf("survivor must pair next: %+v err=%v", pair2, err)
	}
}

// Test item: 米国初期額面$6.50×2、最低P≥$20（$19.99不可/$20.00可）であること
func TestUSCouponFaceAndMinimum(t *testing.T) {
	terms, err := USCouponTerms(160_000_000) // initial rate 160
	if err != nil {
		t.Fatal(err)
	}
	if terms.FaceMinor != 650 || terms.MinPriceMinor != 2000 || terms.ExpiryMonths != 6 {
		t.Fatalf("initial US terms wrong: %+v", terms)
	}
	// Rate extremes clamp the pair total to $2..$20.
	weak, _ := USCouponTerms(2_000_000_000) // ¥2000/$2000 -> $1 -> clamp $2
	if weak.FaceMinor != 100 {
		t.Fatalf("floor clamp wrong: %+v", weak)
	}
	strong, _ := USCouponTerms(90_000_000) // 2000/90=22.2 -> $22 -> clamp $20
	if strong.FaceMinor != 1000 {
		t.Fatalf("cap clamp wrong: %+v", strong)
	}
	// Half-up boundary: rate 2000/12.5=160 exactly gives $13 (above);
	// rate where 2000/rate = 12.49 rounds down to $12.
	down, _ := USCouponTerms(160_128_102)
	if down.FaceMinor != 600 {
		t.Fatalf("half-up rounding wrong: %+v", down)
	}
	if _, err := USCouponTerms(0); err == nil {
		t.Fatal("non-positive rate must be rejected")
	}

	coupon := Coupon{ID: "cp1", OwnerID: "r1", Terms: terms, BalanceMinor: 650,
		Status: CouponAvailable, AvailableAt: couponT0, ExpiresAt: AddCalendarMonths(couponT0, 6)}
	if _, err := coupon.EstimateUse("r1", CurrencyUSD, 1999, false, couponT0); err == nil {
		t.Fatal("$19.99 must be below the minimum")
	}
	est, err := coupon.EstimateUse("r1", CurrencyUSD, 2000, false, couponT0)
	if err != nil || est.DiscountMinor != 650 {
		t.Fatalf("$20.00 must be usable with $6.50 discount: %+v err=%v", est, err)
	}
}

// Test item: 1注文1枚・本人のみ・同通貨のみ使用できること
func TestCouponUseRestrictions(t *testing.T) {
	terms, _ := USCouponTerms(160_000_000)
	coupon := Coupon{ID: "cp1", OwnerID: "r1", Terms: terms, BalanceMinor: 650,
		Status: CouponAvailable, AvailableAt: couponT0, ExpiresAt: AddCalendarMonths(couponT0, 6)}
	if _, err := coupon.EstimateUse("r1", CurrencyUSD, 5000, true, couponT0); err == nil {
		t.Fatal("second coupon on one order must be rejected")
	}
	if _, err := coupon.EstimateUse("someone-else", CurrencyUSD, 5000, false, couponT0); err == nil {
		t.Fatal("non-owner use must be rejected")
	}
	if _, err := coupon.EstimateUse("r1", CurrencyJPY, 5000, false, couponT0); err == nil {
		t.Fatal("cross-currency use must be rejected")
	}
	pending := coupon
	pending.Status = CouponPending
	if _, err := pending.EstimateUse("r1", CurrencyUSD, 5000, false, couponT0); err == nil {
		t.Fatal("pending coupon must not be usable")
	}
	expiredAt := coupon.ExpiresAt.Add(time.Second)
	if _, err := coupon.EstimateUse("r1", CurrencyUSD, 5000, false, expiredAt); err == nil {
		t.Fatal("expired coupon must not be usable")
	}
	// Discount never exceeds the price; the excess stays in the balance.
	big := Coupon{ID: "cp2", OwnerID: "r1", Terms: LegacyJapanCouponTerms(), BalanceMinor: 2000,
		Status: CouponAvailable, AvailableAt: couponT0, ExpiresAt: AddCalendarMonths(couponT0, 6)}
	est, err := big.EstimateUse("r1", CurrencyJPY, 3000, false, couponT0)
	if err != nil || est.DiscountMinor != 2000 {
		t.Fatalf("legacy discount wrong: %+v err=%v", est, err)
	}
}

// Test item: 仮確保30分の確保・消費・解放が正しいこと
func TestReservationHoldCommitRelease(t *testing.T) {
	terms, _ := USCouponTerms(160_000_000)
	newCoupon := func() Coupon {
		return Coupon{ID: "cp1", OwnerID: "r1", Terms: terms, BalanceMinor: 650,
			Status: CouponAvailable, AvailableAt: couponT0, ExpiresAt: AddCalendarMonths(couponT0, 6)}
	}
	// Reserve -> commit consumes; replayed reserve/commit are idempotent.
	c := newCoupon()
	est, _ := c.EstimateUse("r1", CurrencyUSD, 5000, false, couponT0)
	if err := c.Reserve("res1", "order1", est, couponT0); err != nil {
		t.Fatal(err)
	}
	if c.Status != CouponReserved || c.BalanceMinor != 0 || !c.ReservationEndsAt.Equal(couponT0.Add(ReservationHold)) {
		t.Fatalf("hold wrong: %+v", c)
	}
	if err := c.Reserve("res1", "order1", est, couponT0); err != nil {
		t.Fatalf("reserve replay must be idempotent: %v", err)
	}
	if err := c.Reserve("res2", "order2", est, couponT0); err == nil {
		t.Fatal("competing hold must conflict")
	}
	if c.ExpireReservation(couponT0.Add(ReservationHold)) {
		t.Fatal("hold boundary instant is still held")
	}
	if err := c.Commit("res1", couponT0.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if c.Status != CouponUsed || c.BalanceMinor != 0 {
		t.Fatalf("commit wrong: %+v", c)
	}
	if err := c.Commit("res1", couponT0.Add(11*time.Minute)); err != nil {
		t.Fatalf("commit replay must be idempotent: %v", err)
	}
	// Reserve -> release returns the full amount.
	c = newCoupon()
	est, _ = c.EstimateUse("r1", CurrencyUSD, 5000, false, couponT0)
	if err := c.Reserve("res1", "order1", est, couponT0); err != nil {
		t.Fatal(err)
	}
	if err := c.Release("res1", couponT0.Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if c.Status != CouponAvailable || c.BalanceMinor != 650 {
		t.Fatalf("release wrong: %+v", c)
	}
	// Hold lapses after 30 minutes and releases automatically.
	c = newCoupon()
	est, _ = c.EstimateUse("r1", CurrencyUSD, 5000, false, couponT0)
	if err := c.Reserve("res1", "order1", est, couponT0); err != nil {
		t.Fatal(err)
	}
	if !c.ExpireReservation(couponT0.Add(ReservationHold + time.Second)) {
		t.Fatal("lapsed hold must release")
	}
	if c.Status != CouponAvailable || c.BalanceMinor != 650 {
		t.Fatalf("lapsed hold release wrong: %+v", c)
	}
	// Partial consumption: price below face leaves the remainder available.
	legacy := Coupon{ID: "cp9", OwnerID: "r1", Terms: CouponTerms{Currency: CurrencyJPY, FaceMinor: 2000, MinPriceMinor: 1000, ExpiryMonths: 6},
		BalanceMinor: 2000, Status: CouponAvailable, AvailableAt: couponT0, ExpiresAt: AddCalendarMonths(couponT0, 6)}
	est, err := legacy.EstimateUse("r1", CurrencyJPY, 1500, false, couponT0)
	if err != nil || est.DiscountMinor != 1500 {
		t.Fatalf("partial estimate wrong: %+v err=%v", est, err)
	}
	if err := legacy.Reserve("res9", "order9", est, couponT0); err != nil {
		t.Fatal(err)
	}
	if err := legacy.Commit("res9", couponT0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if legacy.Status != CouponAvailable || legacy.BalanceMinor != 500 {
		t.Fatalf("remainder must stay available: %+v", legacy)
	}
}

// Test item: 居住国変更時の時計停止が通算12か月上限で止まること
func TestResidenceChangeClockStopCap(t *testing.T) {
	terms, _ := USCouponTerms(160_000_000)
	c := Coupon{ID: "cp1", OwnerID: "r1", Terms: terms, BalanceMinor: 650,
		Status: CouponAvailable, AvailableAt: couponT0, ExpiresAt: AddCalendarMonths(couponT0, 6)}
	original := c.ExpiresAt
	// Move to a JPY residence one month in; stay 18 months. The stop is
	// capped at 12 months, so expiry lands at original + 12 months and the
	// coupon expires then even while still abroad.
	move := couponT0.AddDate(0, 1, 0)
	c.StartClockStop(move)
	c.StartClockStop(move.Add(time.Hour)) // replay: no second interval
	if len(c.ClockStops) != 1 {
		t.Fatalf("stop replay must not add intervals: %d", len(c.ClockStops))
	}
	cap := AddCalendarMonths(move, ClockStopCapMonths).Sub(move)
	want := original.Add(cap)
	stillAbroad := move.AddDate(0, 18, 0)
	if got := c.EffectiveExpiry(stillAbroad); !got.Equal(want) {
		t.Fatalf("effective expiry = %v, want capped %v", got, want)
	}
	if c.IsExpiredAt(want) {
		t.Fatal("expiry instant itself is still valid")
	}
	if !c.IsExpiredAt(want.Add(time.Second)) {
		t.Fatal("coupon must expire after the 12-month cap even while abroad")
	}
	// A short stop shifts expiry by exactly the stopped duration, and round
	// trips accumulate toward the same cap.
	c2 := Coupon{ID: "cp2", OwnerID: "r1", Terms: terms, BalanceMinor: 650,
		Status: CouponAvailable, AvailableAt: couponT0, ExpiresAt: AddCalendarMonths(couponT0, 6)}
	c2.StartClockStop(couponT0.AddDate(0, 1, 0))
	c2.EndClockStop(couponT0.AddDate(0, 3, 0)) // 2 months stopped
	c2.StartClockStop(couponT0.AddDate(0, 4, 0))
	c2.EndClockStop(couponT0.AddDate(0, 5, 0)) // 1 more month
	stopped := couponT0.AddDate(0, 3, 0).Sub(couponT0.AddDate(0, 1, 0)) +
		couponT0.AddDate(0, 5, 0).Sub(couponT0.AddDate(0, 4, 0))
	if got, want := c2.EffectiveExpiry(couponT0.AddDate(0, 6, 0)), c2.ExpiresAt.Add(stopped); !got.Equal(want) {
		t.Fatalf("accumulated stop wrong: got %v want %v", got, want)
	}
	// State-restricted expiry suspension holds expiry entirely.
	c3 := c
	c3.ExpirySuspended = true
	if c3.IsExpiredAt(stillAbroad.AddDate(1, 0, 0)) {
		t.Fatal("suspended expiry must not expire")
	}
}

// Test item: 既存¥2,000クーポンがそのまま有効であること
func TestLegacyCouponRemainsValid(t *testing.T) {
	legacy := Coupon{ID: "legacy1", OwnerID: "r1", Terms: LegacyJapanCouponTerms(), BalanceMinor: 2000,
		Status: CouponAvailable, AvailableAt: couponT0, ExpiresAt: AddCalendarMonths(couponT0, 6)}
	if legacy.Terms.FaceMinor != 2000 || legacy.Terms.MinPriceMinor != 3000 {
		t.Fatalf("legacy terms wrong: %+v", legacy.Terms)
	}
	if _, err := legacy.EstimateUse("r1", CurrencyJPY, 2999, false, couponT0); err == nil {
		t.Fatal("legacy coupon below ¥3,000 must be unusable")
	}
	est, err := legacy.EstimateUse("r1", CurrencyJPY, 3000, false, couponT0)
	if err != nil || est.DiscountMinor != 2000 {
		t.Fatalf("legacy coupon must discount the full ¥2,000: %+v err=%v", est, err)
	}
	// Restore never reduces or inflates the face.
	used := legacy
	used.Status = CouponUsed
	used.BalanceMinor = 0
	if err := used.RestoreOffset(2000, couponT0); err != nil {
		t.Fatal(err)
	}
	if used.Status != CouponAvailable || used.BalanceMinor != 2000 {
		t.Fatalf("restore wrong: %+v", used)
	}
	if err := used.RestoreOffset(500, couponT0); err != nil {
		t.Fatal(err)
	}
	if used.BalanceMinor != 2000 {
		t.Fatalf("restore must cap at face: %d", used.BalanceMinor)
	}
	// Reissue after operator/coach-caused expiry keeps ¥2,000.
	expired := legacy
	expired.Status = CouponExpired
	expired.BalanceMinor = 0
	reissued, err := ReissueExpired(expired, "legacy2", couponT0.AddDate(0, 7, 0))
	if err != nil {
		t.Fatal(err)
	}
	if reissued.BalanceMinor != 2000 || reissued.Terms.FaceMinor != 2000 || reissued.Status != CouponAvailable {
		t.Fatalf("reissue must keep the ¥2,000 face: %+v", reissued)
	}
	// New domestic grants are ¥1,000 × 2 under the same minimum.
	jp := JapanCouponTerms()
	if jp.FaceMinor != 1000 || jp.MinPriceMinor != 3000 {
		t.Fatalf("domestic new-grant terms wrong: %+v", jp)
	}
}

// Expiry calendar handling: month-end clamp and JST 23:59:59 (§11.2).
func TestCouponExpiryCalendar(t *testing.T) {
	jan31 := time.Date(2026, 1, 31, 10, 0, 0, 0, jst)
	got := AddCalendarMonths(jan31, 6)
	want := time.Date(2026, 7, 31, 23, 59, 59, 0, jst)
	if !got.Equal(want) {
		t.Fatalf("expiry = %v, want %v", got, want)
	}
	aug31 := time.Date(2026, 8, 31, 10, 0, 0, 0, jst)
	got = AddCalendarMonths(aug31, 6) // Feb 2027 has 28 days
	want = time.Date(2027, 2, 28, 23, 59, 59, 0, jst)
	if !got.Equal(want) {
		t.Fatalf("month-end clamp wrong: got %v want %v", got, want)
	}
	c := Coupon{ID: "cp1", OwnerID: "r1", Terms: JapanCouponTerms(), BalanceMinor: 1000,
		Status: CouponAvailable, AvailableAt: jan31, ExpiresAt: AddCalendarMonths(jan31, 6)}
	if c.Expire(c.ExpiresAt) {
		t.Fatal("expiry instant itself must not expire")
	}
	if !c.Expire(c.ExpiresAt.Add(time.Second)) || c.Status != CouponExpired || c.BalanceMinor != 0 {
		t.Fatalf("coupon must expire after the instant: %+v", c)
	}
}

func TestBothReferralOrdersCanceled(t *testing.T) {
	p := NewReferralProgram("r", PercentageReferralTerms(CurrencyUSD))
	if _, err := p.AddCount(count("a", "one", couponT0), couponT0); err != nil {
		t.Fatal(err)
	}
	pair, err := p.AddCount(count("b", "two", couponT0), couponT0)
	if err != nil {
		t.Fatal(err)
	}
	dissolved, err := p.EvaluatePair(pair, [2]OrderOutcome{{OrderID: "one", Canceled: true}, {OrderID: "two", Canceled: true}}, couponT0)
	if err != nil || !dissolved || len(p.Unpaired()) != 0 {
		t.Fatalf("dissolved=%v carryover=%v err=%v", dissolved, p.Unpaired(), err)
	}
}

// #2088/#2121: 割合クーポンは発行時の率で計算する（新規20%・発行済み25%）。
func TestPercentageCouponUsesIssuedPercent(t *testing.T) {
	for _, tc := range []struct {
		percent int16
		want    int64
	}{{20, 1999}, {25, 2499}} {
		pct := tc.percent
		c := Coupon{ID: "pct", OwnerID: "r1",
			Terms:  CouponTerms{Currency: CurrencyUSD, DiscountPercent: &pct, ExpiryMonths: 6},
			Status: CouponAvailable, AvailableAt: couponT0, ExpiresAt: AddCalendarMonths(couponT0, 6)}
		est, err := c.EstimateUse("r1", CurrencyUSD, 9999, false, couponT0)
		if err != nil || est.DiscountMinor != tc.want {
			t.Fatalf("percent %d estimate %+v err=%v, want %d", tc.percent, est, err, tc.want)
		}
		if err := c.Reserve("res", "order", est, couponT0); err != nil {
			t.Fatalf("percent %d reserve: %v", tc.percent, err)
		}
	}
}
