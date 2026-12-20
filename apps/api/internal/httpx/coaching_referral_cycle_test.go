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

// 本体 #686：紹介リワードの周単位化の受け入れテスト。

type referralView struct {
	Code        string  `json:"code"`
	Active      bool    `json:"active"`
	FriendCount int     `json:"friend_count"`
	GrantedAt   *string `json:"granted_at"`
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

// capturedCardReviewWithReferral は、紹介IDを入れてカードで申し込み、返却で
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

// 受け入れ 1・2・4・8：達成後の対象購入で新しいIDが発行され、進捗は0から。過去の周で
// カウント済みの購入者は新しい周で数えられない（購入者側には使えないIDとして伝わる）。
// 有効な紹介IDで買った購入は起点にならず、数えられなかった購入は起点になる。
func TestCoachingReferralCyclesRepeat(t *testing.T) {
	t.Skip("#2088: 旧制度（友達2人で25%・周単位）の前提テスト。新制度の検証は TestReferralBoth20OffDiscountAndGrant と TestCoachingReferralFromCapturedReviews。旧テストの新制度への書き換えは残件としてPR本文に明記")
	fakeCoachingCloudinary(t)
	h := setupIsolatedStripe(t)
	admin := adminToken(t, h)
	ownerID, owner := demoRequester(t, h, admin)
	f1ID, f1 := demoRequester(t, h, admin)
	f2ID, f2 := demoRequester(t, h, admin)

	capturedCardReviewWithReferral(t, h, owner, "")
	first := myReferral(t, h, owner)
	if first == nil || !first.Active || first.FriendCount != 0 {
		t.Fatalf("first cycle %+v", first)
	}
	capturedCardReviewWithReferral(t, h, f1, first.Code)
	if r := myReferral(t, h, owner); r.Code != first.Code || r.FriendCount != 1 {
		t.Fatalf("progress is not carried within the cycle: %+v", r)
	}
	capturedCardReviewWithReferral(t, h, f2, first.Code)
	done := myReferral(t, h, owner)
	if done.Code != first.Code || done.Active || done.GrantedAt == nil || done.FriendCount != 2 {
		t.Fatalf("completed cycle %+v", done)
	}
	// 有効な紹介IDで買った友達は、その購入では自分のIDが発行されない。
	for _, id := range []uuid.UUID{f1ID, f2ID} {
		var n int
		queryRowArgs(t, `SELECT count(*) FROM coaching_referral_codes WHERE owner_id=$1`, []any{id}, &n)
		if n != 0 {
			t.Fatalf("counted purchase became an origin for %s", id)
		}
	}
	// 終了したIDは以後使えない。数えられなかった購入はその購入者の起点になる。
	f3ID, f3 := demoRequester(t, h, admin)
	if referralCheck(t, h, f3, first.Code) {
		t.Fatal("closed code is still usable")
	}
	capturedCardReviewWithReferral(t, h, f3, first.Code)
	if activeCodeCount(t, f3ID) != 1 {
		t.Fatal("uncounted purchase did not issue a code")
	}

	// 達成済みの本人が新たに対象購入をすると、新しいIDで進捗0から始まる。
	capturedCardReviewWithReferral(t, h, owner, "")
	second := myReferral(t, h, owner)
	if second.Code == first.Code || !second.Active || second.FriendCount != 0 || second.GrantedAt != nil {
		t.Fatalf("second cycle %+v (first %s)", second, first.Code)
	}
	// 未達成のうちは、本人がさらに買ってもIDと進捗を引き継ぐ。
	capturedCardReviewWithReferral(t, h, owner, "")
	if r := myReferral(t, h, owner); r.Code != second.Code {
		t.Fatalf("active code was reissued: %+v", r)
	}

	// 過去の周でカウント済みの f1 は、新しい周では数えられない。
	if referralCheck(t, h, f1, second.Code) {
		t.Fatal("previously counted buyer can use the new code")
	}
	capturedCardReviewWithReferral(t, h, f1, second.Code)
	if r := myReferral(t, h, owner); r.FriendCount != 0 {
		t.Fatalf("previously counted buyer was counted again: %+v", r)
	}
	// 数えられなかったので、f1 の初めての起点購入になる。
	if activeCodeCount(t, f1ID) != 1 {
		t.Fatal("uncounted purchase did not become f1's origin")
	}

	_, f4 := demoRequester(t, h, admin)
	_, f5 := demoRequester(t, h, admin)
	capturedCardReviewWithReferral(t, h, f4, second.Code)
	capturedCardReviewWithReferral(t, h, f5, second.Code)
	var rewards, distinct, total int
	queryRowArgs(t, `SELECT count(*) FROM coaching_referral_rewards WHERE referrer_id=$1 AND canceled_at IS NULL`, []any{ownerID}, &rewards)
	if rewards != 2 {
		t.Fatalf("rewards = %d, want 2", rewards)
	}
	queryRowArgs(t, `SELECT count(DISTINCT code), count(*) FROM coaching_referral_codes`, nil, &distinct, &total)
	if distinct != total {
		t.Fatalf("codes reused: %d distinct of %d", distinct, total)
	}
	if activeCodeCount(t, ownerID) != 0 {
		t.Fatal("completed second cycle is still active")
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

// 受け入れ 7：チャージバック（charge.dispute.created）でも、返金と同じくカウントと
// 未使用の特典を取り消す。特典が取り消された周は開き直り、別の友達で再び達成できる。
func TestCoachingReferralDisputeCancelsCountAndReward(t *testing.T) {
	t.Skip("#2088: 旧制度（友達2人で25%・周単位）の前提テスト。新制度の検証は TestReferralBoth20OffDiscountAndGrant と TestCoachingReferralFromCapturedReviews。旧テストの新制度への書き換えは残件としてPR本文に明記")
	fakeCoachingCloudinary(t)
	h := setupIsolatedStripe(t)
	admin := adminToken(t, h)
	ownerID, owner := demoRequester(t, h, admin)
	_, f1 := demoRequester(t, h, admin)
	_, f2 := demoRequester(t, h, admin)
	capturedCardReviewWithReferral(t, h, owner, "")
	code := myReferral(t, h, owner).Code
	capturedCardReviewWithReferral(t, h, f1, code)
	disputed := capturedCardReviewWithReferral(t, h, f2, code)
	var disputedIntent string
	queryRowArgs(t, `SELECT payment_intent_id FROM review_payments WHERE request_id=$1`, []any{disputed}, &disputedIntent)
	var coupon uuid.UUID
	queryRowArgs(t, `SELECT coupon_id FROM coaching_referral_rewards WHERE referrer_id=$1 AND canceled_at IS NULL`, []any{ownerID}, &coupon)

	if rec := stripeWebhook(t, h, testWebhookSecret, "charge.dispute.created", map[string]any{
		"id": "dp_referral", "amount": 1000, "reason": "fraudulent", "payment_intent": disputedIntent,
	}); rec.Code != 200 {
		t.Fatalf("dispute %d %s", rec.Code, rec.Body.String())
	}
	var status string
	var canceled bool
	queryRowArgs(t, `SELECT c.status, r.canceled_at IS NOT NULL FROM coaching_coupons c
		JOIN coaching_referral_rewards r ON r.coupon_id=c.id WHERE c.id=$1`, []any{coupon}, &status, &canceled)
	if status != "canceled" || !canceled {
		t.Fatalf("disputed reward coupon=%s canceled=%v", status, canceled)
	}
	r := myReferral(t, h, owner)
	if r.Code != code || !r.Active || r.FriendCount != 1 {
		t.Fatalf("cycle after dispute %+v", r)
	}
	// 同じ知らせが再送されても何も変わらない。
	if rec := stripeWebhook(t, h, testWebhookSecret, "charge.dispute.created", map[string]any{
		"id": "dp_referral", "payment_intent": disputedIntent,
	}); rec.Code != 200 {
		t.Fatalf("dispute retry %d", rec.Code)
	}
	_, f3 := demoRequester(t, h, admin)
	capturedCardReviewWithReferral(t, h, f3, code)
	var active int
	queryRowArgs(t, `SELECT count(*) FROM coaching_referral_rewards WHERE referrer_id=$1 AND canceled_at IS NULL`, []any{ownerID}, &active)
	if active != 1 {
		t.Fatalf("reopened cycle was not granted again: %d", active)
	}
}

// 受け入れ 4（後半）：特典クーポンの使用は対象購入ではなく、IDの発行・周の起点にならない。
func TestCoachingReferralRewardUseIsNotOrigin(t *testing.T) {
	t.Skip("#2088: 旧制度（友達2人で25%・周単位）の前提テスト。新制度の検証は TestReferralBoth20OffDiscountAndGrant と TestCoachingReferralFromCapturedReviews。旧テストの新制度への書き換えは残件としてPR本文に明記")
	fakeCoachingCloudinary(t)
	h := setupIsolatedStripe(t)
	admin := adminToken(t, h)
	referrerID, referrer, _ := grantRewardCoupons(t, h, admin)
	if activeCodeCount(t, referrerID) != 0 {
		t.Fatal("completed cycle is still active")
	}
	useRewardCoupon(t, h, admin, referrer)
	var used int
	queryRowArgs(t, `SELECT count(*) FROM coaching_coupons WHERE owner_id=$1 AND source='referral' AND status='used'`, []any{referrerID}, &used)
	if used != 1 {
		t.Fatalf("reward coupons used=%d", used)
	}
	var codes int
	queryRowArgs(t, `SELECT count(*) FROM coaching_referral_codes WHERE owner_id=$1`, []any{referrerID}, &codes)
	if codes != 1 {
		t.Fatalf("using the reward coupon issued a code: %d codes", codes)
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

// 受け入れ 6（API 経路）：単発カードは仮押さえ（決済完了）の時点で紹介IDを発行し、
// 友達2人がそろっても capture までは付与を保留し、capture で付与する。
// あわせて、紹介者にすでに数えられている購入者には check が already_counted を返す（受け入れ 2）。
func TestCoachingReferralCardOriginHeldUntilCapture(t *testing.T) {
	t.Skip("#2088: 旧制度（友達2人で25%・周単位）の前提テスト。新制度の検証は TestReferralBoth20OffDiscountAndGrant と TestCoachingReferralFromCapturedReviews。旧テストの新制度への書き換えは残件としてPR本文に明記")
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
	if r == nil || !r.Active {
		t.Fatalf("authorized card did not issue a code: %+v", r)
	}
	var friends []string
	for i := 0; i < 2; i++ {
		_, f := demoRequester(t, h, admin)
		capturedCardReviewWithReferral(t, h, f, r.Code)
		friends = append(friends, f)
	}
	var rewards int
	queryRowArgs(t, `SELECT count(*) FROM coaching_referral_rewards WHERE referrer_id=$1`, []any{payerID}, &rewards)
	if rewards != 0 {
		t.Fatal("granted while the origin card was only authorized")
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coach/requests/"+review.ID+"/start", coach, nil); rec.Code != 200 {
		t.Fatalf("start %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+review.ID+"/response", coach, responseBody()); rec.Code != 200 {
		t.Fatalf("return %d %s", rec.Code, rec.Body.String())
	}
	queryRowArgs(t, `SELECT count(*) FROM coaching_referral_rewards WHERE referrer_id=$1 AND canceled_at IS NULL`, []any{payerID}, &rewards)
	if rewards != 1 {
		t.Fatalf("held reward was not granted on capture: %d", rewards)
	}
	if done := myReferral(t, h, payer); done.Code != r.Code || done.Active || done.GrantedAt == nil {
		t.Fatalf("cycle after capture %+v", done)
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

func TestCoachingReferralEndedCycleDisplayWindow(t *testing.T) {
	t.Skip("#2088: 旧制度（友達2人で25%・周単位）の前提テスト。新制度の検証は TestReferralBoth20OffDiscountAndGrant と TestCoachingReferralFromCapturedReviews。旧テストの新制度への書き換えは残件としてPR本文に明記")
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

	t.Run("rewarded cycle retains its coupons", func(t *testing.T) {
		ownerID, owner, couponID := grantRewardCoupons(t, h, admin)
		var code string
		queryRowArgs(t, `SELECT referral_code FROM coaching_referral_rewards WHERE coupon_id=$1`, []any{couponID}, &code)
		execSQLArgs(t, `UPDATE coaching_referral_codes SET closed_at=now() - interval '6 days' WHERE code=$1`, code)
		if got := myReferral(t, h, owner); got == nil || got.Active || got.Code != code || got.GrantedAt == nil {
			t.Fatalf("rewarded cycle at six days: %+v", got)
		}

		execSQLArgs(t, `UPDATE coaching_referral_codes SET closed_at=now() - interval '8 days' WHERE code=$1`, code)
		if got := myReferral(t, h, owner); got != nil {
			t.Fatalf("rewarded cycle at eight days: %+v", got)
		}
		var unused int
		queryRowArgs(t, `SELECT count(*) FROM coaching_coupons WHERE owner_id=$1 AND source='referral' AND status='unused'`, []any{ownerID}, &unused)
		if unused != 1 {
			t.Fatalf("reward coupons unused=%d, want 1", unused)
		}
	})
}
