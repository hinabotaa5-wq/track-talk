package httpx_test

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// 本体 #2121：紹介両方20%OFF（#2088）の受け入れテスト。
// 紹介コードは周で終了せず、友達1人ごとに20%OFFクーポン1枚が pending で付与され、
// 履行完了（返却）時点で有効化する（#2142、有効化から6か月）。

type referralView struct {
	Code           string  `json:"code"`
	Active         bool    `json:"active"`
	FriendCount    int     `json:"friend_count"`
	GrantedAt      *string `json:"granted_at"`
	PendingCount   int     `json:"pending_count"`
	AvailableCount int     `json:"available_count"`
}

func myReferral(t *testing.T, h http.Handler, tok string) *referralView {
	t.Helper()
	rec := doJSON(t, h, http.MethodGet, "/v1/me/coaching/referral", tok, nil)
	var out struct {
		Referral *referralView `json:"referral"`
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
		t.Fatalf("referral %d %s", rec.Code, rec.Body.String())
	}
	return out.Referral
}

func referralCheck(t *testing.T, h http.Handler, tok, code string) bool {
	t.Helper()
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/referrals/check", tok, map[string]any{"code": code})
	var out struct {
		Valid bool `json:"valid"`
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
		t.Fatalf("check %d %s", rec.Code, rec.Body.String())
	}
	return out.Valid
}

// capturedCardReviewWithReferral は、紹介コードを入れてカードで申し込み、返却で
// capture まで済ませて依頼IDを返す（紹介の対象購入は capture 済みカード申込み）。
func capturedCardReviewWithReferral(t *testing.T, h http.Handler, tok, code string) string {
	t.Helper()
	fakeCoachingCloudinary(t)
	admin := adminToken(t, h)
	coachID, coach := onDutyCoach(t, h, admin)
	body := reviewBodyFor(t, h, tok)
	body["method"] = "card"
	body["requested_coach_id"] = coachID
	if code != "" {
		body["referral_code"] = code
	}
	rec := createReviewWith(t, h, tok, "card", body)
	var created reviewRequestView
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &created) != nil || created.ID == "" {
		t.Fatalf("referral review %d %s", rec.Code, rec.Body.String())
	}
	authorizeReview(t, h, created.ID, "pi_card_"+uuid.NewString())
	if rec := doJSON(t, h, http.MethodPost, "/v1/coach/requests/"+created.ID+"/start", coach, nil); rec.Code != 200 {
		t.Fatalf("referral review start %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+created.ID+"/response", coach, responseBody()); rec.Code != 200 {
		t.Fatalf("referral review return %d %s", rec.Code, rec.Body.String())
	}
	return created.ID
}

// useRewardCoupon は、紹介特典クーポンを1枚使ってカード申込みを返却まで済ませる。
func useRewardCoupon(t *testing.T, h http.Handler, admin, tok string) string {
	t.Helper()
	fakeCoachingCloudinary(t)
	coachID, coach := onDutyCoach(t, h, admin)
	execSQLArgs(t, `UPDATE coach_prices SET price_yen=8000 WHERE coach_id=$1 AND plan='standard'`, coachID)
	body := reviewBodyFor(t, h, tok)
	body["method"] = "card"
	body["requested_coach_id"] = coachID
	body["use_coupon"] = true
	rec := createReviewWith(t, h, tok, "card", body)
	var created reviewRequestView
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &created) != nil || created.ID == "" {
		t.Fatalf("coupon review %d %s", rec.Code, rec.Body.String())
	}
	authorizeReview(t, h, created.ID, "pi_card_"+uuid.NewString())
	if rec := doJSON(t, h, http.MethodPost, "/v1/coach/requests/"+created.ID+"/start", coach, nil); rec.Code != 200 {
		t.Fatalf("coupon review start %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+created.ID+"/response", coach, responseBody()); rec.Code != 200 {
		t.Fatalf("coupon review return %d %s", rec.Code, rec.Body.String())
	}
	return created.ID
}

func activeCodeCount(t *testing.T, owner uuid.UUID) int {
	t.Helper()
	var n int
	queryRowArgs(t, `SELECT count(*) FROM coaching_referral_codes WHERE owner_id=$1 AND closed_at IS NULL`, []any{owner}, &n)
	return n
}

// referralGrantCount は、紹介者の付与台帳（referral_grants）の状態別件数を返す。
func referralGrantCount(t *testing.T, owner uuid.UUID, status string) int {
	t.Helper()
	var n int
	queryRowArgs(t, `SELECT count(*) FROM referral_grants WHERE referrer_id=$1 AND status=$2`, []any{owner, status}, &n)
	return n
}

// 友達1人ごとに20%OFFクーポン1枚が付与され（返却時点で有効化、#2142）、紹介コードは終了しない。
// 数えられた購入では購入者自身のコードは発行されず、同じ友達は二重に数えられない。
// 無効なコードでの購入は数えられず、その購入者の起点になる。
func TestCoachingReferralPerFriendGrantsRepeat(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setupIsolatedStripe(t)
	admin := adminToken(t, h)
	ownerID, owner := demoRequester(t, h, admin)
	f1ID, f1 := demoRequester(t, h, admin)
	f2ID, f2 := demoRequester(t, h, admin)

	capturedCardReviewWithReferral(t, h, owner, "")
	first := myReferral(t, h, owner)
	if first == nil || !first.Active || first.FriendCount != 0 || first.PendingCount != 0 {
		t.Fatalf("initial referral %+v", first)
	}
	capturedCardReviewWithReferral(t, h, f1, first.Code)
	if r := myReferral(t, h, owner); r.Code != first.Code || !r.Active || r.FriendCount != 1 || r.AvailableCount != 1 {
		t.Fatalf("first friend: %+v", r)
	}
	capturedCardReviewWithReferral(t, h, f2, first.Code)
	if r := myReferral(t, h, owner); r.Code != first.Code || !r.Active || r.FriendCount != 2 || r.AvailableCount != 2 || r.GrantedAt != nil {
		t.Fatalf("second friend does not close the code: %+v", r)
	}
	if n := referralGrantCount(t, ownerID, "available"); n != 2 {
		t.Fatalf("available grants = %d, want 2 (one per friend)", n)
	}
	var percentOK bool
	queryRowArgs(t, `SELECT bool_and(c.discount_percent=20 AND c.amount_yen=0 AND c.status='unused')
		FROM referral_grants g JOIN coaching_coupons c ON c.id=g.coaching_coupon_id
		WHERE g.referrer_id=$1`, []any{ownerID}, &percentOK)
	if !percentOK {
		t.Fatal("available coupons are not 20%OFF")
	}
	// 数えられた友達は、その購入では自分のコードが発行されない。
	for _, id := range []uuid.UUID{f1ID, f2ID} {
		var n int
		queryRowArgs(t, `SELECT count(*) FROM coaching_referral_codes WHERE owner_id=$1`, []any{id}, &n)
		if n != 0 {
			t.Fatalf("counted purchase became an origin for %s", id)
		}
	}
	// 3人目も同じコードで数えられ、3枚目が付く（上限・周の終了はない）。
	_, f3 := demoRequester(t, h, admin)
	if !referralCheck(t, h, f3, first.Code) {
		t.Fatal("code is not usable for a third friend")
	}
	capturedCardReviewWithReferral(t, h, f3, first.Code)
	if r := myReferral(t, h, owner); r.Code != first.Code || !r.Active || r.FriendCount != 3 || r.AvailableCount != 3 {
		t.Fatalf("third friend: %+v", r)
	}
	// 本人がさらに買ってもコードと進捗はそのまま。
	capturedCardReviewWithReferral(t, h, owner, "")
	if r := myReferral(t, h, owner); r.Code != first.Code || r.FriendCount != 3 {
		t.Fatalf("owner repurchase changed the code: %+v", r)
	}
	// 数え済みの友達は再び数えられない。その購入自体は数えられていないので、
	// 購入者自身の起点になり自分のコードが発行される。
	if referralCheck(t, h, f1, first.Code) {
		t.Fatal("already counted buyer can use the code again")
	}
	capturedCardReviewWithReferral(t, h, f1, first.Code)
	if r := myReferral(t, h, owner); r.FriendCount != 3 || r.AvailableCount != 3 {
		t.Fatalf("already counted buyer was counted again: %+v", r)
	}
	if activeCodeCount(t, f1ID) != 1 {
		t.Fatal("uncounted repurchase did not become f1's origin")
	}
	// 無効なコードでの購入は数えられず、購入者自身の起点になる。
	f4ID, f4 := demoRequester(t, h, admin)
	capturedCardReviewWithReferral(t, h, f4, "INVALID")
	if r := myReferral(t, h, owner); r.FriendCount != 3 {
		t.Fatalf("invalid code was counted: %+v", r)
	}
	if activeCodeCount(t, f4ID) != 1 {
		t.Fatal("uncounted purchase did not issue a code")
	}
	var distinct, total int
	queryRowArgs(t, `SELECT count(DISTINCT code), count(*) FROM coaching_referral_codes`, nil, &distinct, &total)
	if distinct != total {
		t.Fatalf("codes reused: %d distinct of %d", distinct, total)
	}
	if activeCodeCount(t, ownerID) != 1 {
		t.Fatal("owner code is not active")
	}
}

// 受け入れ 3：返金で取り消されたカウントの購入者は、再びカウントされ得る。
func TestCoachingReferralRefundedBuyerCountsAgain(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setupIsolatedStripe(t)
	admin := adminToken(t, h)
	_, owner := demoRequester(t, h, admin)
	_, friend := demoRequester(t, h, admin)
	capturedCardReviewWithReferral(t, h, owner, "")
	code := myReferral(t, h, owner).Code
	counted := capturedCardReviewWithReferral(t, h, friend, code)
	execSQLArgs(t, "UPDATE review_payments SET refunded_yen=amount_yen, status='refunded' WHERE request_id=$1", counted)
	if r := myReferral(t, h, owner); r.FriendCount != 0 {
		t.Fatalf("refunded count still valid: %+v", r)
	}
	// #2088: 返却後の返金は初回を消費するため割引checkはvalidにならないが、カウントは再びされ得る。
	_ = referralCheck(t, h, friend, code)
	capturedCardReviewWithReferral(t, h, friend, code)
	if r := myReferral(t, h, owner); r.FriendCount != 1 {
		t.Fatalf("refunded buyer was not counted again: %+v", r)
	}
}

// チャージバック（charge.dispute.created）では、その友達のカウントと付与
// （pending クーポン）だけが取り消され、他の友達の付与とコードは残る。
// 同じ知らせの再送では何も変わらず、別の友達で改めて付与される。
func TestCoachingReferralDisputeCancelsCountAndReward(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setupIsolatedStripe(t)
	admin := adminToken(t, h)
	ownerID, owner := demoRequester(t, h, admin)
	_, f1 := demoRequester(t, h, admin)
	f2ID, f2 := demoRequester(t, h, admin)
	capturedCardReviewWithReferral(t, h, owner, "")
	code := myReferral(t, h, owner).Code
	capturedCardReviewWithReferral(t, h, f1, code)
	disputed := capturedCardReviewWithReferral(t, h, f2, code)
	if n := referralGrantCount(t, ownerID, "available"); n != 2 {
		t.Fatalf("available grants = %d, want 2", n)
	}
	var disputedIntent string
	queryRowArgs(t, `SELECT payment_intent_id FROM review_payments WHERE request_id=$1`, []any{disputed}, &disputedIntent)
	var coupon uuid.UUID
	queryRowArgs(t, `SELECT coaching_coupon_id FROM referral_grants WHERE referrer_id=$1 AND buyer_id=$2`,
		[]any{ownerID, f2ID}, &coupon)

	if rec := stripeWebhook(t, h, testWebhookSecret, "charge.dispute.created", map[string]any{
		"id": "dp_referral", "amount": 1000, "reason": "fraudulent", "payment_intent": disputedIntent,
	}); rec.Code != 200 {
		t.Fatalf("dispute %d %s", rec.Code, rec.Body.String())
	}
	var status, grantStatus, reason string
	queryRowArgs(t, `SELECT c.status, g.status, g.cancel_reason FROM coaching_coupons c
		JOIN referral_grants g ON g.coaching_coupon_id=c.id WHERE c.id=$1`,
		[]any{coupon}, &status, &grantStatus, &reason)
	if status != "canceled" || grantStatus != "canceled" || reason != "chargeback" {
		t.Fatalf("disputed grant coupon=%s grant=%s reason=%s", status, grantStatus, reason)
	}
	if r := myReferral(t, h, owner); r.Code != code || !r.Active || r.FriendCount != 1 || r.AvailableCount != 1 {
		t.Fatalf("referral after dispute %+v", r)
	}
	// 同じ知らせが再送されても何も変わらない。
	if rec := stripeWebhook(t, h, testWebhookSecret, "charge.dispute.created", map[string]any{
		"id": "dp_referral", "payment_intent": disputedIntent,
	}); rec.Code != 200 {
		t.Fatalf("dispute retry %d", rec.Code)
	}
	if n := referralGrantCount(t, ownerID, "canceled"); n != 1 {
		t.Fatalf("canceled grants after retry = %d, want 1", n)
	}
	_, f3 := demoRequester(t, h, admin)
	capturedCardReviewWithReferral(t, h, f3, code)
	if r := myReferral(t, h, owner); r.FriendCount != 2 || r.AvailableCount != 2 {
		t.Fatalf("another friend was not granted after dispute: %+v", r)
	}
}

// 特典クーポン（20%OFF）の使用は紹介の対象購入ではなく、コードの発行・
// カウントの起点にならない。割引は運営負担で、コーチ報酬は割引前の価格×70%。
func TestCoachingReferralRewardUseIsNotOrigin(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setupIsolatedStripe(t)
	admin := adminToken(t, h)
	referrerID, referrer, _ := grantRewardCoupons(t, h, admin)
	if activeCodeCount(t, referrerID) != 1 {
		t.Fatal("referrer code is not active after the grant")
	}
	usedRequest := useRewardCoupon(t, h, admin, referrer)
	var used, discount int
	queryRowArgs(t, `SELECT count(*) FROM coaching_coupons WHERE owner_id=$1 AND source='referral' AND status='used'`, []any{referrerID}, &used)
	if used != 1 {
		t.Fatalf("reward coupons used=%d", used)
	}
	// ¥8,000 の20%OFF＝¥1,600割引（useRewardCoupon が価格を ¥8,000 に置く）。
	queryRowArgs(t, `SELECT coupon_discount_yen FROM review_requests WHERE id=$1`, []any{usedRequest}, &discount)
	if discount != 1600 {
		t.Fatalf("coupon discount = %d, want 1600", discount)
	}
	var codes, counts int
	queryRowArgs(t, `SELECT count(*) FROM coaching_referral_codes WHERE owner_id=$1`, []any{referrerID}, &codes)
	queryRowArgs(t, `SELECT count(*) FROM coaching_referral_counts WHERE referrer_id=$1 AND canceled_at IS NULL`, []any{referrerID}, &counts)
	if codes != 1 || counts != 1 {
		t.Fatalf("using the reward coupon changed codes=%d counts=%d, want 1/1", codes, counts)
	}
	// 報酬は割引前の ¥8,000×70%＝¥5,600、運営負担は割引額 ¥1,600。
	if rec := tick(t, h, "tick-secret"); rec.Code != 200 {
		t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
	}
	var gross, share, subsidy int
	queryRowArgs(t, `SELECT gross_yen, amount_yen, platform_subsidy_yen FROM coach_earnings WHERE review_request_id=$1`,
		[]any{usedRequest}, &gross, &share, &subsidy)
	if gross != 8000 || share != 5600 || subsidy != 1600 {
		t.Fatalf("gross=%d earnings=%d subsidy=%d", gross, share, subsidy)
	}
}

// insertReviewPayment は、紹介の判定に必要な最小限の動画添削の支払い行を作る。
func insertReviewPayment(t *testing.T, payer uuid.UUID, status string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	captured := "NULL"
	if status == "captured" {
		captured = "now()"
	}
	execSQLArgs(t, `INSERT INTO review_payments(id,request_id,payer_id,method,amount_yen,checkout_session_id,checkout_url,session_expires_at,payment_intent_id,status,authorized_at,captured_at)
		VALUES ($1::uuid,NULL,$2,'card',500,'cs_'||$1::uuid::text,'https://example.test',now(),'pi_'||$1::uuid::text,$3,now(),`+captured+`)`, id, payer, status)
	return id
}

func profileID(t *testing.T, h http.Handler, admin string) uuid.UUID {
	t.Helper()
	id, _ := demoRequester(t, h, admin)
	return id
}

// 受け入れ 6：起点が未確定（単発カードの仮押さえ中）の間は、友達が2人そろっても付与を
// 保留し、確定した時点で付与する。仮押さえが解放されたらその周を無効にし、友達側の
// 重複排除は消費しない。現行の API はIDを支払い確定時に発行するためこの状態は通常
// 起きないが、付与条件として DB 側で担保していることを固定する。
func TestCoachingReferralOriginMustBeConfirmed(t *testing.T) {
	h := setupIsolatedStripe(t)
	admin := adminToken(t, h)

	// 確定で付与される周。
	owner := profileID(t, h, admin)
	origin := insertReviewPayment(t, owner, "authorized")
	execSQLArgs(t, `SELECT coaching_issue_referral_code($1, 'purchase', NULL, $2)`, owner, origin)
	var code string
	queryRowArgs(t, `SELECT code FROM coaching_referral_codes WHERE owner_id=$1`, []any{owner}, &code)
	for i := 0; i < 2; i++ {
		buyer := profileID(t, h, admin)
		execSQLArgs(t, `SELECT coaching_record_referral($1, $2, NULL, $3)`, buyer, code, insertReviewPayment(t, buyer, "captured"))
	}
	var rewards int
	queryRowArgs(t, `SELECT count(*) FROM coaching_referral_rewards WHERE referral_code=$1`, []any{code}, &rewards)
	if rewards != 0 {
		t.Fatal("granted before the origin was captured")
	}
	execSQLArgs(t, `UPDATE review_payments SET status='captured', captured_at=now() WHERE id=$1`, origin)
	var recipient *uuid.UUID
	queryRowArgs(t, `SELECT coaching_record_referral($1, NULL, NULL, $2)`, []any{owner, origin}, &recipient)
	if recipient == nil || *recipient != owner {
		t.Fatalf("held reward was not granted on capture: %v", recipient)
	}

	// 仮押さえが解放されて無効になる周。
	owner2 := profileID(t, h, admin)
	origin2 := insertReviewPayment(t, owner2, "authorized")
	execSQLArgs(t, `SELECT coaching_issue_referral_code($1, 'purchase', NULL, $2)`, owner2, origin2)
	var code2 string
	queryRowArgs(t, `SELECT code FROM coaching_referral_codes WHERE owner_id=$1`, []any{owner2}, &code2)
	friend := profileID(t, h, admin)
	execSQLArgs(t, `SELECT coaching_record_referral($1, $2, NULL, $3)`, friend, code2, insertReviewPayment(t, friend, "captured"))
	execSQLArgs(t, `UPDATE review_payments SET status='canceled', canceled_at=now() WHERE id=$1`, origin2)
	var voided bool
	var valid int
	queryRowArgs(t, `SELECT voided_at IS NOT NULL AND closed_at IS NOT NULL FROM coaching_referral_codes WHERE code=$1`, []any{code2}, &voided)
	queryRowArgs(t, `SELECT count(*) FROM coaching_referral_counts WHERE referral_code=$1 AND canceled_at IS NULL`, []any{code2}, &valid)
	if !voided || valid != 0 {
		t.Fatalf("released origin: voided=%v valid counts=%d", voided, valid)
	}
	// 友達は、本人の次の周で改めて数えられる。
	execSQLArgs(t, `SELECT coaching_record_referral($1, NULL, NULL, $2)`, owner2, insertReviewPayment(t, owner2, "captured"))
	var code3 string
	queryRowArgs(t, `SELECT code FROM coaching_referral_codes WHERE owner_id=$1 AND closed_at IS NULL`, []any{owner2}, &code3)
	execSQLArgs(t, `SELECT coaching_record_referral($1, $2, NULL, $3)`, friend, code3, insertReviewPayment(t, friend, "captured"))
	queryRowArgs(t, `SELECT count(*) FROM coaching_referral_counts WHERE referral_code=$1 AND canceled_at IS NULL`, []any{code3}, &valid)
	if valid != 1 {
		t.Fatalf("friend's dedupe was consumed by the voided cycle: %d", valid)
	}
}

// 受け入れ 9：同じ周の2人目のカウントが同時に処理されても、二重付与や進捗の不整合が起きない。
func TestCoachingReferralConcurrentSecondCount(t *testing.T) {
	h := setupIsolatedStripe(t)
	admin := adminToken(t, h)
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	for round := 0; round < 5; round++ {
		owner := profileID(t, h, admin)
		execSQLArgs(t, `SELECT coaching_record_referral($1, NULL, NULL, $2)`, owner, insertReviewPayment(t, owner, "captured"))
		var code string
		queryRowArgs(t, `SELECT code FROM coaching_referral_codes WHERE owner_id=$1`, []any{owner}, &code)
		first := profileID(t, h, admin)
		execSQLArgs(t, `SELECT coaching_record_referral($1, $2, NULL, $3)`, first, code, insertReviewPayment(t, first, "captured"))
		const racers = 4
		payments := make([][2]uuid.UUID, racers)
		for i := range payments {
			buyer := profileID(t, h, admin)
			payments[i] = [2]uuid.UUID{buyer, insertReviewPayment(t, buyer, "captured")}
		}
		var wg sync.WaitGroup
		errs := make(chan error, racers)
		start := make(chan struct{})
		for _, p := range payments {
			wg.Add(1)
			go func(buyer, payment uuid.UUID) {
				defer wg.Done()
				<-start
				_, err := pool.Exec(ctx, `SELECT coaching_record_referral($1, $2, NULL, $3)`, buyer, code, payment)
				errs <- err
			}(p[0], p[1])
		}
		close(start)
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
		var rewards, valid, coupons int
		queryRowArgs(t, `SELECT count(*) FROM coaching_referral_rewards WHERE referral_code=$1`, []any{code}, &rewards)
		queryRowArgs(t, `SELECT count(*) FROM coaching_referral_counts WHERE referral_code=$1 AND canceled_at IS NULL`, []any{code}, &valid)
		queryRowArgs(t, `SELECT count(*) FROM coaching_coupons WHERE owner_id=$1 AND source='referral'`, []any{owner}, &coupons)
		if rewards != 1 || valid != 2 || coupons != 2 {
			t.Fatalf("round %d: rewards=%d valid counts=%d coupons=%d", round, rewards, valid, coupons)
		}
	}
}

// 単発カードは仮押さえ（決済完了）の時点で紹介コードを発行する。友達の購入は
// capture で数えられ友達ごとに pending が付き、起点の capture 後もコードは
// 同じまま有効で、数え済みの購入者には check が already_counted を返す。
func TestCoachingReferralCardOriginIssuedAtAuthorization(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setupIsolatedStripe(t)
	admin := adminToken(t, h)
	_, coach := onDutyCoach(t, h, admin)
	payerID, payer := demoRequester(t, h, admin)

	body := reviewBodyFor(t, h, payer)
	body["method"] = "card"
	rec := createReviewWith(t, h, payer, "card", body)
	var review reviewRequestView
	if rec.Code != 201 || json.Unmarshal(rec.Body.Bytes(), &review) != nil || review.ID == "" {
		t.Fatalf("review checkout %d %s", rec.Code, rec.Body.String())
	}
	var session string
	queryRowArgs(t, "SELECT checkout_session_id FROM review_payments WHERE request_id=$1", []any{review.ID}, &session)
	if rec := stripeWebhook(t, h, testWebhookSecret, "checkout.session.completed", map[string]any{
		"id": session, "payment_status": "unpaid", "payment_intent": "pi_card_origin",
		"metadata": map[string]string{"kind": "review"},
	}); rec.Code != 200 {
		t.Fatalf("authorize %d %s", rec.Code, rec.Body.String())
	}
	r := myReferral(t, h, payer)
	if r == nil || !r.Active || r.FriendCount != 0 {
		t.Fatalf("authorized card did not issue a code: %+v", r)
	}
	var friends []string
	for i := 0; i < 2; i++ {
		_, f := demoRequester(t, h, admin)
		capturedCardReviewWithReferral(t, h, f, r.Code)
		friends = append(friends, f)
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coach/requests/"+review.ID+"/start", coach, nil); rec.Code != 200 {
		t.Fatalf("start %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+review.ID+"/response", coach, responseBody()); rec.Code != 200 {
		t.Fatalf("return %d %s", rec.Code, rec.Body.String())
	}
	if got := myReferral(t, h, payer); got.Code != r.Code || !got.Active || got.FriendCount != 2 || got.AvailableCount != 2 {
		t.Fatalf("referral after origin capture %+v", got)
	}
	if n := referralGrantCount(t, payerID, "available"); n != 2 {
		t.Fatalf("available grants = %d, want 2 (one per friend)", n)
	}
	check := doJSON(t, h, http.MethodPost, "/v1/coaching/referrals/check", friends[0], map[string]any{"code": r.Code})
	var out struct {
		Valid          bool `json:"valid"`
		AlreadyCounted bool `json:"already_counted"`
	}
	if check.Code != 200 || json.Unmarshal(check.Body.Bytes(), &out) != nil || out.Valid || !out.AlreadyCounted {
		t.Fatalf("check for counted buyer %d %s", check.Code, check.Body.String())
	}
}

// 終了したコード（起点の解放・返金等で無効化）の表示窓：終了から7日未満は直近の
// 終了コードを返し、過ぎたら返さない。有効なコードが優先される。コードが終了しても
// 付与済みクーポンは消えない。
func TestCoachingReferralEndedCycleDisplayWindow(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setupIsolatedStripe(t)
	admin := adminToken(t, h)

	t.Run("voided cycles and active priority", func(t *testing.T) {
		ownerID, owner := demoRequester(t, h, admin)
		_, buyer := demoRequester(t, h, admin)
		issue := func() (string, uuid.UUID) {
			payment := insertReviewPayment(t, ownerID, "authorized")
			execSQLArgs(t, `SELECT coaching_issue_referral_code($1, 'purchase', NULL, $2)`, ownerID, payment)
			var code string
			queryRowArgs(t, `SELECT code FROM coaching_referral_codes WHERE origin_review_payment_id=$1`, []any{payment}, &code)
			return code, payment
		}
		void := func(payment uuid.UUID) {
			execSQLArgs(t, `UPDATE review_payments SET status='canceled', canceled_at=now() WHERE id=$1`, payment)
		}

		first, payment := issue()
		execSQLArgs(t, `UPDATE coaching_referral_codes SET issued_at=now() - interval '60 days' WHERE code=$1`, first)
		void(payment)
		execSQLArgs(t, `UPDATE coaching_referral_codes SET closed_at=now() - interval '6 days' WHERE code=$1`, first)
		if got := myReferral(t, h, owner); got == nil || got.Active || got.Code != first || got.GrantedAt != nil {
			t.Fatalf("voided cycle at six days: %+v", got)
		}

		execSQLArgs(t, `UPDATE coaching_referral_codes SET closed_at=now() - interval '8 days' WHERE code=$1`, first)
		var closedBefore, closedAfter time.Time
		queryRowArgs(t, `SELECT closed_at FROM coaching_referral_codes WHERE code=$1`, []any{first}, &closedBefore)
		if got := myReferral(t, h, owner); got != nil {
			t.Fatalf("voided cycle at eight days: %+v", got)
		}
		queryRowArgs(t, `SELECT closed_at FROM coaching_referral_codes WHERE code=$1`, []any{first}, &closedAfter)
		if !closedAfter.Equal(closedBefore) {
			t.Fatalf("closed_at changed from %s to %s", closedBefore, closedAfter)
		}
		if referralCheck(t, h, buyer, first) {
			t.Fatal("hidden closed code is still usable")
		}

		active, payment := issue()
		execSQLArgs(t, `UPDATE coaching_referral_codes SET issued_at=now() - interval '30 days' WHERE code=$1`, active)
		if got := myReferral(t, h, owner); got == nil || !got.Active || got.Code != active {
			t.Fatalf("30-day-old active cycle alongside an expired closed cycle: %+v", got)
		}

		void(payment)
		execSQLArgs(t, `UPDATE coaching_referral_codes SET closed_at=now() - interval '30 days' WHERE code=$1`, first)
		execSQLArgs(t, `UPDATE coaching_referral_codes SET closed_at=now() - interval '6 days' WHERE code=$1`, active)
		if got := myReferral(t, h, owner); got == nil || got.Active || got.Code != active {
			t.Fatalf("most recent closed cycle: %+v", got)
		}
		execSQLArgs(t, `UPDATE coaching_referral_codes SET closed_at=now() - interval '8 days' WHERE code=$1`, active)
		if got := myReferral(t, h, owner); got != nil {
			t.Fatalf("both closed cycles past the display window: %+v", got)
		}
	})

	t.Run("granted coupon is retained after the code closes", func(t *testing.T) {
		ownerID, owner, couponID := grantRewardCoupons(t, h, admin)
		var code string
		queryRowArgs(t, `SELECT code FROM coaching_referral_codes WHERE owner_id=$1`, []any{ownerID}, &code)
		if got := myReferral(t, h, owner); got == nil || !got.Active || got.Code != code || got.AvailableCount != 1 {
			t.Fatalf("active code with an available coupon: %+v", got)
		}
		execSQLArgs(t, `UPDATE coaching_referral_codes SET closed_at=now() - interval '6 days', voided_at=now() - interval '6 days' WHERE code=$1`, code)
		if got := myReferral(t, h, owner); got == nil || got.Active || got.Code != code || got.GrantedAt != nil {
			t.Fatalf("closed code at six days: %+v", got)
		}

		execSQLArgs(t, `UPDATE coaching_referral_codes SET closed_at=now() - interval '8 days' WHERE code=$1`, code)
		if got := myReferral(t, h, owner); got != nil {
			t.Fatalf("closed code at eight days: %+v", got)
		}
		var unused int
		var percentOK bool
		queryRowArgs(t, `SELECT count(*) FROM coaching_coupons WHERE owner_id=$1 AND source='referral' AND status='unused'`, []any{ownerID}, &unused)
		queryRowArgs(t, `SELECT discount_percent=20 FROM coaching_coupons WHERE id=$1`, []any{couponID}, &percentOK)
		if unused != 1 || !percentOK {
			t.Fatalf("granted coupon unused=%d percent20=%v, want 1/true", unused, percentOK)
		}
	})
}
