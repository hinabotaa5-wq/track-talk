package httpx

// #2088/#2121: USD紹介の新制度（友達1人ごとに20%OFFクーポン1枚 pending、
// 履行完了時点で available）の tick・起点返金経路。
// 旧ペア制度（友達2人で25%）前提だった2テストを新制度へ書き換えた。

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/commerce"
	"github.com/hinata/track-talk/apps/api/internal/db"
)

// usdReferralFixture は起点注文で紹介コードを発行した紹介者を用意する。
type usdReferralFixture struct {
	s       *Server
	ctx     context.Context
	owner   uuid.UUID
	code    string
	origin  string
	exec    func(sql string, args ...any)
	record  func(o db.CommerceOrder, row db.CommerceUsCheckout)
	profile func() uuid.UUID
}

func newUSDReferralFixture(t *testing.T) *usdReferralFixture {
	t.Helper()
	s := commerceTestServer(t)
	ctx := context.Background()
	f := &usdReferralFixture{s: s, ctx: ctx, owner: uuid.New(), origin: uuid.NewString()}
	f.exec = func(sql string, args ...any) {
		t.Helper()
		if _, err := s.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	f.record = func(o db.CommerceOrder, row db.CommerceUsCheckout) {
		t.Helper()
		if err := s.tx(ctx, func(q *db.Queries) error {
			return recordUSDReferral(ctx, q, o, row, time.Now().UTC())
		}); err != nil {
			t.Fatal(err)
		}
	}
	f.profile = func() uuid.UUID {
		t.Helper()
		id := uuid.New()
		f.exec("INSERT INTO profiles(id) VALUES ($1)", id)
		return id
	}
	f.exec("INSERT INTO profiles(id) VALUES ($1)", f.owner)
	// 起点注文は紹介コードに紐付く（#1961）ため、注文行が先に存在するのが本番の形。
	f.exec(`INSERT INTO commerce_orders(order_id,user_id,coach_id,product,state,is_test,paid_at)
		VALUES($1,$2,$2,'standard','in_progress',false,now())`, f.origin, f.owner)
	f.record(db.CommerceOrder{UserID: f.owner, OrderID: f.origin}, db.CommerceUsCheckout{})
	progress, err := s.q.GetCoachingReferralProgress(ctx, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	f.code = progress.Code
	return f
}

// friendPurchase は友達のUSD購入（支払い成立）を記録し、注文IDを返す。
// dueAt は回答期限（48時間期限）。履行完了済みの形にする。
func (f *usdReferralFixture) friendPurchase(t *testing.T, buyer uuid.UUID, dueAt time.Time) string {
	t.Helper()
	orderID := uuid.NewString()
	f.exec(`INSERT INTO commerce_orders(order_id,user_id,coach_id,product,state,is_test,paid_at,provision_completed_at)
		VALUES($1,$2,$3,'standard','in_progress',false,now(),now())`, orderID, buyer, f.owner)
	f.exec(`INSERT INTO review_requests(id,requester_id,tier,event,focus,video_public_id,status,due_at,coach_id,returned_at)
		VALUES($1,$2,'coach','100m',ARRAY['start'],$3,'returned',$4,$5,now())`,
		orderID, buyer, "vid-"+orderID, dueAt, f.owner)
	code := f.code
	f.record(db.CommerceOrder{UserID: buyer, OrderID: orderID},
		db.CommerceUsCheckout{ReferralCode: &code, CouponCents: 2000})
	return orderID
}

func (f *usdReferralFixture) grantStatuses(t *testing.T) map[string]string {
	t.Helper()
	rows, err := f.s.pool.Query(f.ctx,
		`SELECT order_id, status FROM referral_grants WHERE referrer_id=$1`, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var orderID, status string
		if err := rows.Scan(&orderID, &status); err != nil {
			t.Fatal(err)
		}
		out[orderID] = status
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func (f *usdReferralFixture) coupons(t *testing.T) []commerce.Coupon {
	t.Helper()
	cs, err := f.s.listCommerceCoupons(f.ctx, f.owner, commerce.CurrencyUSD)
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

// 友達1人ごとに pending 20%OFF が1枚付き、tick の有効化
// （履行完了時点）で available になる。
func TestUSDReferralTick(t *testing.T) {
	f := newUSDReferralFixture(t)
	now := time.Now().UTC()

	// テスト注文・クーポン利用購入・自己紹介・無効コードでは数えない。
	testBuyer := f.profile()
	code := f.code
	f.record(db.CommerceOrder{UserID: testBuyer, OrderID: uuid.NewString(), IsTest: true},
		db.CommerceUsCheckout{ReferralCode: &code})
	couponID := "some-coupon"
	f.record(db.CommerceOrder{UserID: testBuyer, OrderID: uuid.NewString()},
		db.CommerceUsCheckout{ReferralCode: &code, CouponID: &couponID, CouponCents: 100})
	if got := f.grantStatuses(t); len(got) != 0 {
		t.Fatalf("test/coupon purchase granted: %v", got)
	}
	if c, err := usableUSDReferralCode(f.ctx, f.s.q, f.owner, code); err != nil || c != nil {
		t.Fatalf("self code usable: %v %v", c, err)
	}
	if c, err := usableUSDReferralCode(f.ctx, f.s.q, testBuyer, "!!!!!!"); err != nil || c != nil {
		t.Fatalf("invalid code usable: %v %v", c, err)
	}

	// 友達1人目: 返却済みなら期限が未来でも有効化する（#2142）。
	first := f.profile()
	firstOrder := f.friendPurchase(t, first, now.Add(time.Hour))
	// 同じ友達の再購入・再送では2枚目を作らない。
	f.friendPurchase(t, first, now.Add(-time.Hour))
	if got := f.grantStatuses(t); len(got) != 1 || got[firstOrder] != "available" {
		t.Fatalf("grants after first friend: %v", got)
	}
	if cs := f.coupons(t); len(cs) != 1 || cs[0].Status != commerce.CouponAvailable ||
		cs[0].Terms.DiscountPercent == nil || *cs[0].Terms.DiscountPercent != 20 {
		t.Fatalf("available coupon: %+v", cs)
	}
	if _, err := f.s.runCommerceCouponTick(f.ctx, now); err != nil {
		t.Fatal(err)
	}
	// tick 有効化で available、期限は有効化から約6か月。
	if err := f.s.activateReferralGrants(f.ctx, uuid.Nil); err != nil {
		t.Fatal(err)
	}
	// 再実行しても二重通知・二重有効化にならない。
	if err := f.s.activateReferralGrants(f.ctx, uuid.Nil); err != nil {
		t.Fatal(err)
	}
	if got := f.grantStatuses(t); got[firstOrder] != "available" {
		t.Fatalf("grant after activation: %v", got)
	}
	cs := f.coupons(t)
	if len(cs) != 1 || cs[0].Status != commerce.CouponAvailable {
		t.Fatalf("available coupon: %+v", cs)
	}
	if cs[0].ExpiresAt.Before(now.AddDate(0, 5, 0)) || cs[0].ExpiresAt.After(now.AddDate(0, 7, 0)) {
		t.Fatalf("expiry not ~6 months: %v", cs[0].ExpiresAt)
	}
	var notices int
	if err := f.s.pool.QueryRow(f.ctx,
		`SELECT count(*) FROM notifications WHERE recipient_id=$1 AND title LIKE '%プレゼントしました%'`,
		f.owner).Scan(&notices); err != nil || notices != 1 {
		t.Fatalf("available notices=%d err=%v", notices, err)
	}

	// available な20%クーポンは価格の20%で確保できる（25%ではない）。
	est, _, err := f.s.reserveCommerceCoupon(f.ctx, commerceCouponReserveInput{
		CouponID: cs[0].ID, OwnerID: f.owner, OrderCurrency: commerce.CurrencyUSD,
		PriceMinor: 10000, ReservationID: "claim-2121", OrderID: "discounted-2121", Now: now,
	})
	if err != nil || est.DiscountMinor != 2000 {
		t.Fatalf("20%% coupon estimate %+v err=%v", est, err)
	}

	// 友達2人目でもう1枚付く（ペア成立を待たない。返却済みなので有効化済み）。
	second := f.profile()
	secondOrder := f.friendPurchase(t, second, now.Add(time.Hour))
	if got := f.grantStatuses(t); len(got) != 2 || got[secondOrder] != "available" {
		t.Fatalf("grants after second friend: %v", got)
	}
	var countStatus string
	if err := f.s.pool.QueryRow(f.ctx,
		`SELECT status FROM commerce_referral_counts WHERE order_id=$1`, secondOrder).Scan(&countStatus); err != nil || countStatus != "granted" {
		t.Fatalf("count status=%q err=%v", countStatus, err)
	}
}

// 起点注文の全額返金で、周と新制度 grant（pending/available）が取り消される。
// 使用済みクーポンは遡及取り立てなし。冪等。
func TestUSDReferralOriginRefundVoidsCycle(t *testing.T) {
	f := newUSDReferralFixture(t)
	now := time.Now().UTC()

	var linked *string
	if err := f.s.pool.QueryRow(f.ctx,
		"SELECT origin_order_id FROM coaching_referral_codes WHERE code=$1", f.code).Scan(&linked); err != nil ||
		linked == nil || *linked != f.origin {
		t.Fatalf("origin order not linked: %v %v", linked, err)
	}

	pendingOrder := f.friendPurchase(t, f.profile(), now.Add(time.Hour))
	availableOrder := f.friendPurchase(t, f.profile(), now.Add(-time.Hour))
	usedOrder := f.friendPurchase(t, f.profile(), now.Add(-time.Hour))
	if err := f.s.activateReferralGrants(f.ctx, uuid.Nil); err != nil {
		t.Fatal(err)
	}
	// 1枚は使用済みにする。
	f.exec(`UPDATE commerce_coupons SET status='used' WHERE coupon_id=$1`, "referral20:"+usedOrder)

	// 全額返金確定時に finalizeUSDUnitRefund が呼ぶ無効化（冪等に2回）。
	for i := 0; i < 2; i++ {
		if err := f.s.q.VoidReferralOriginOrder(f.ctx, f.origin); err != nil {
			t.Fatal(err)
		}
	}

	var voided bool
	if err := f.s.pool.QueryRow(f.ctx,
		"SELECT voided_at IS NOT NULL AND closed_at IS NOT NULL FROM coaching_referral_codes WHERE code=$1",
		f.code).Scan(&voided); err != nil || !voided {
		t.Fatalf("cycle not voided: %v %v", voided, err)
	}
	got := f.grantStatuses(t)
	if got[pendingOrder] != "canceled" || got[availableOrder] != "canceled" {
		t.Fatalf("grants after origin refund: %v", got)
	}
	if got[usedOrder] == "canceled" {
		t.Fatalf("used grant clawed back: %v", got)
	}
	statusByID := map[string]commerce.CouponStatus{}
	for _, c := range f.coupons(t) {
		statusByID[c.ID] = c.Status
	}
	if statusByID["referral20:"+pendingOrder] != commerce.CouponCanceled ||
		statusByID["referral20:"+availableOrder] != commerce.CouponCanceled ||
		statusByID["referral20:"+usedOrder] != commerce.CouponUsed {
		t.Fatalf("coupons after origin refund: %v", statusByID)
	}
	// 使用済みの相殺記録は作らない（遡及取り立てなし）。
	var offset int64
	if err := f.s.pool.QueryRow(f.ctx,
		`SELECT COALESCE((SELECT balance_minor FROM referral_offsets WHERE owner_id=$1 AND currency='USD'),0)`,
		f.owner).Scan(&offset); err != nil || offset != 0 {
		t.Fatalf("offset after origin refund=%d err=%v", offset, err)
	}
	for _, orderID := range []string{pendingOrder, availableOrder} {
		row, err := f.s.q.GetCommerceReferralCountByOrder(f.ctx, orderID)
		if err != nil || row.Status != "dissolved" || row.PairKey != nil {
			t.Fatalf("count %s after origin refund %+v %v", orderID, row, err)
		}
	}
	if c, err := usableUSDReferralCode(f.ctx, f.s.q, f.profile(), f.code); err != nil || c != nil {
		t.Fatalf("voided code usable: %v %v", c, err)
	}
	if _, reason, err := f.s.q.ReferralDiscountEligibility(f.ctx, f.profile(), f.code); err != nil || reason != "invalid" {
		t.Fatalf("voided code discount reason=%q err=%v", reason, err)
	}
}

// #2500: 旧制度で閉じた古いコードがあとから無効になっても、新しいコードで
// 数えたドル購入の特典は取り消されない。古いコードで数えた分と、コード
// 未記録の既存分（従来の発行以降の範囲）は取り消される。旧ペア制度の
// ペアも、新コードの購入だけで成立したものは解消されない。
func TestUSDReferralOriginRefundVoidScopeByCode(t *testing.T) {
	f := newUSDReferralFixture(t)
	now := time.Now().UTC()
	oldCode, oldOrigin := f.code, f.origin

	oldOrder := f.friendPurchase(t, f.profile(), now.Add(time.Hour))

	// 旧制度で閉じた形（closed・未無効化）にして、次の起点購入で新コードを発行する。
	f.exec(`UPDATE coaching_referral_codes SET closed_at=now() WHERE code=$1`, oldCode)
	newOrigin := uuid.NewString()
	f.exec(`INSERT INTO commerce_orders(order_id,user_id,coach_id,product,state,is_test,paid_at)
		VALUES($1,$2,$2,'standard','in_progress',false,now())`, newOrigin, f.owner)
	f.record(db.CommerceOrder{UserID: f.owner, OrderID: newOrigin}, db.CommerceUsCheckout{})
	var newCode string
	if err := f.s.pool.QueryRow(f.ctx,
		`SELECT code FROM coaching_referral_codes WHERE owner_id=$1 AND closed_at IS NULL`,
		f.owner).Scan(&newCode); err != nil || newCode == "" || newCode == oldCode {
		t.Fatalf("new code=%q old=%q err=%v", newCode, oldCode, err)
	}
	f.code = newCode
	newOrder := f.friendPurchase(t, f.profile(), now.Add(time.Hour))

	// 新規カウントには使われたコードが残る。
	for order, want := range map[string]string{oldOrder: oldCode, newOrder: newCode} {
		row, err := f.s.q.GetCommerceReferralCountByOrder(f.ctx, order)
		if err != nil || row.ReferralCode == nil || *row.ReferralCode != want {
			t.Fatalf("count %s referral_code=%v want %s err=%v", order, row.ReferralCode, want, err)
		}
	}

	// コード未記録の既存分（移行前の形）は従来の発行以降の範囲で扱われる。
	legacyOrder := uuid.NewString()
	legacyReferee := f.profile()
	f.exec(`INSERT INTO commerce_referral_counts(count_id,order_id,referrer_id,referee_id,purchased_at,status)
		VALUES($1,$2,$3,$4,now(),'granted')`, "usd:"+legacyOrder, legacyOrder, f.owner, legacyReferee)
	f.exec(`INSERT INTO commerce_coupons(coupon_id,owner_id,pair_key,currency,face_minor,min_price_minor,discount_percent,expiry_months,balance_minor,status,issued_at)
		VALUES($1,$2,NULL,'USD',0,0,20,6,0,'pending',now())`, "referral20:"+legacyOrder, f.owner)
	f.exec(`INSERT INTO referral_grants(referrer_id,buyer_id,currency,source_kind,source_id,order_id,commerce_coupon_id)
		VALUES($1,$2,'USD','usd_order',$3,$4,$5)`,
		f.owner, legacyReferee, "order:"+legacyOrder, legacyOrder, "referral20:"+legacyOrder)

	// 旧ペア制度: 新コードの購入だけで成立したペアと、旧コードの購入を含むペア。
	pair := func(key string, seq int, codes ...string) {
		f.exec(`INSERT INTO commerce_coupon_pairs(pair_key,referrer_id,seq,currency,face_minor,min_price_minor,discount_percent,expiry_months,formed_at)
			VALUES($1,$2,$3,'USD',0,0,25,6,now())`, key, f.owner, seq)
		f.exec(`INSERT INTO commerce_coupons(coupon_id,owner_id,pair_key,currency,face_minor,min_price_minor,discount_percent,expiry_months,balance_minor,status,issued_at)
			VALUES($1,$2,$3,'USD',0,0,25,6,0,'pending',now())`, key+":coupon", f.owner, key)
		for _, code := range codes {
			order := uuid.NewString()
			f.exec(`INSERT INTO commerce_referral_counts(count_id,order_id,referrer_id,referee_id,purchased_at,status,pair_key,referral_code)
				VALUES($1,$2,$3,$4,now(),'paired',$5,$6)`,
				"pair:"+order, order, f.owner, f.profile(), key, code)
		}
	}
	pair("pair-new-2500", 1, newCode, newCode)
	pair("pair-old-2500", 2, oldCode, newCode)

	// 古いコードの起点全額返金で無効化する（冪等に2回）。
	for i := 0; i < 2; i++ {
		if err := f.s.q.VoidReferralOriginOrder(f.ctx, oldOrigin); err != nil {
			t.Fatal(err)
		}
	}

	got := f.grantStatuses(t)
	if got[oldOrder] != "canceled" || got[legacyOrder] != "canceled" {
		t.Fatalf("old/legacy grants after old-code void: %v", got)
	}
	if got[newOrder] == "canceled" || got[newOrder] == "" {
		t.Fatalf("new-code grant canceled by old-code void: %v", got)
	}
	statusByID := map[string]commerce.CouponStatus{}
	for _, c := range f.coupons(t) {
		statusByID[c.ID] = c.Status
	}
	if statusByID["referral20:"+oldOrder] != commerce.CouponCanceled ||
		statusByID["referral20:"+legacyOrder] != commerce.CouponCanceled ||
		statusByID["pair-old-2500:coupon"] != commerce.CouponCanceled {
		t.Fatalf("coupons after old-code void: %v", statusByID)
	}
	if statusByID["referral20:"+newOrder] == commerce.CouponCanceled ||
		statusByID["pair-new-2500:coupon"] != commerce.CouponPending {
		t.Fatalf("new-code coupons canceled by old-code void: %v", statusByID)
	}
	countStatus := func(order string) string {
		t.Helper()
		row, err := f.s.q.GetCommerceReferralCountByOrder(f.ctx, order)
		if err != nil {
			t.Fatal(err)
		}
		return row.Status
	}
	if countStatus(oldOrder) != "dissolved" || countStatus(legacyOrder) != "dissolved" {
		t.Fatalf("old/legacy counts: %s %s", countStatus(oldOrder), countStatus(legacyOrder))
	}
	if countStatus(newOrder) != "granted" {
		t.Fatalf("new-code count after old-code void: %s", countStatus(newOrder))
	}
	dissolved := func(key string) bool {
		t.Helper()
		var d bool
		if err := f.s.pool.QueryRow(f.ctx,
			`SELECT dissolved FROM commerce_coupon_pairs WHERE pair_key=$1`, key).Scan(&d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	if dissolved("pair-new-2500") || !dissolved("pair-old-2500") {
		t.Fatalf("pairs after old-code void: new dissolved=%v old dissolved=%v",
			dissolved("pair-new-2500"), dissolved("pair-old-2500"))
	}
	var newClosed bool
	if err := f.s.pool.QueryRow(f.ctx,
		`SELECT closed_at IS NOT NULL OR voided_at IS NOT NULL FROM coaching_referral_codes WHERE code=$1`,
		newCode).Scan(&newClosed); err != nil || newClosed {
		t.Fatalf("new code closed/voided by old-code void: %v %v", newClosed, err)
	}
}
