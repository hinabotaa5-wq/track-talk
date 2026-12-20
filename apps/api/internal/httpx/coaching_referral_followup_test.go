package httpx_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/jackc/pgx/v5"
)

// setupIsolatedStripe は、共有の開発DBを使わず、テストごとの独立DBを作って
// その上で動くハンドラを返す。共有DBには競合する旧000167設計が残っているため、
// このファイルのテストでは setup/setupStripe を直接使わない。
func setupIsolatedStripe(t *testing.T) http.Handler {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://tracktalk:tracktalk@127.0.0.1:55432/tracktalk?sslmode=disable"
	}
	if err := config.RequireLocalDatabase(dsn); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	name := "coaching_referral_x_" + uuid.New().String()[:8]
	ident := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+ident); err != nil {
		_ = admin.Close(ctx)
		t.Fatalf("create isolated test database: %v", err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE "+ident+" WITH (FORCE)"); err != nil {
			t.Errorf("drop test database: %v", err)
		}
		_ = admin.Close(ctx)
	})
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Database = name
	isolated, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	// setupConfig がマイグレーションする先を独立DBに向ける。
	// 環境から与えられた接続先（ホスト・ポート）を土台にし、DB名だけ差し替える。
	// ポートの直書きはしない（本体 #795：CI の 5432 で SKIP になる原因だった）。
	t.Setenv("DATABASE_URL", cfg.ConnString())
	_ = isolated.Close(ctx)
	h, _ := setupStripe(t)
	return h
}

// 追加質問の購入は、有効な紹介コードが存在しても正常に完了し、紹介カウント行を
// 作らない。紹介を数えるのは capture 済みのカード申込みだけで、追加質問は
// 別経路で完了して数えない。
func TestCoachingReferralConsultationPurchaseCreatesNoCount(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setupIsolatedStripe(t)
	admin := adminToken(t, h)
	referrerID, referrer := demoRequester(t, h, admin)
	capturedCardReviewWithReferral(t, h, referrer, "")
	var code string
	queryRowArgs(t, `SELECT code FROM coaching_referral_codes WHERE owner_id=$1`, []any{referrerID}, &code)
	if len(code) != 6 {
		t.Fatalf("referrer has no code: %q", code)
	}
	owner, _, root := endedCashRoom(t, h)
	// 買い手がその有効コードを提示しても有効と判定されることを確かめる。
	// 追加質問APIには紹介コード欄がなく、購入経路は kind=consultation で完結する。
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/referrals/check", owner, map[string]any{"code": code})
	var checked struct {
		Valid bool `json:"valid"`
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &checked) != nil || !checked.Valid {
		t.Fatalf("code check %d %s", rec.Code, rec.Body.String())
	}
	c := consultationDraft(t, h, owner, "/v1/coaching/contracts/"+root+"/consultations", uuid.NewString(), "契約終了後の追加質問")
	consultationAction(t, h, owner, c.ID, "submit", nil)
	consultationAction(t, h, owner, c.ID, "checkout", nil)
	if got := payConsultation(t, h, c.ID, 1200); got != 200 {
		t.Fatalf("consultation pay %d", got)
	}
	var state string
	queryRowArgs(t, `SELECT payment_state FROM coaching_consultations WHERE id=$1`, []any{c.ID}, &state)
	if state != "paid" {
		t.Fatalf("consultation payment_state = %q, want paid", state)
	}
	var counts int
	queryRowArgs(t, `SELECT count(*) FROM coaching_referral_counts`, []any{}, &counts)
	if counts != 0 {
		t.Fatalf("consultation purchase created %d referral counts", counts)
	}
}

// activateReferralGrant は、友達の依頼の48時間期限を過ぎた状態にして、
// 紹介者のクーポン読み取りで pending を有効化させる。
func activateReferralGrant(t *testing.T, h http.Handler, referrer string, buyerRequestID string) {
	t.Helper()
	execSQLArgs(t, `UPDATE review_requests SET due_at=now()-interval '1 hour' WHERE id=$1`, buyerRequestID)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me/coaching/coupons", referrer, nil); rec.Code != 200 {
		t.Fatalf("activate referral grant %d %s", rec.Code, rec.Body.String())
	}
}

// grantRewardCoupons は、購入なしの紹介者に友達1人の紹介購入で20%OFFクーポン
// 1枚を付与し、有効化まで済ませて、紹介者のID・トークンとクーポンのIDを返す。
func grantRewardCoupons(t *testing.T, h http.Handler, admin string) (uuid.UUID, string, string) {
	t.Helper()
	referrerID, referrer := demoRequester(t, h, admin)
	// 紹介コードは通常は対象購入の capture 時に発行される。ここでは紹介者を
	// 購入なしのままにしたいため、同じ関数を直接呼ぶ。
	execSQLArgs(t, `SELECT coaching_issue_referral($1::uuid, 'purchase')`, referrerID)
	var code string
	queryRowArgs(t, `SELECT code FROM coaching_referral_codes WHERE owner_id=$1`, []any{referrerID}, &code)
	if len(code) != 6 {
		t.Fatalf("referrer has no code: %q", code)
	}
	_, buyer := demoRequester(t, h, admin)
	buyerRequest := capturedCardReviewWithReferral(t, h, buyer, code)
	var couponID, status string
	var percentOK bool
	queryRowArgs(t, `SELECT c.id::text, c.status, c.discount_percent=20
		FROM referral_grants g JOIN coaching_coupons c ON c.id=g.coaching_coupon_id
		WHERE g.referrer_id=$1`, []any{referrerID}, &couponID, &status, &percentOK)
	if couponID == "" || status != "pending" || !percentOK {
		t.Fatalf("pending grant coupon=%q status=%s percent20=%v", couponID, status, percentOK)
	}
	activateReferralGrant(t, h, referrer, buyerRequest)
	var expiryOK bool
	queryRowArgs(t, `SELECT status, expires_at > now()+interval '5 months' AND expires_at < now()+interval '7 months'
		FROM coaching_coupons WHERE id=$1`, []any{couponID}, &status, &expiryOK)
	if status != "unused" || !expiryOK {
		t.Fatalf("activated coupon status=%s expiry6months=%v", status, expiryOK)
	}
	return referrerID, referrer, couponID
}

// 特典クーポンを使った後に、数えられていた購入が返金されても、使用済み
// クーポンは取り消されず、割引額が相殺残高として記録される。
func TestCoachingReferralUsedRewardSurvivesRefund(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setupIsolatedStripe(t)
	admin := adminToken(t, h)
	referrerID, referrer := demoRequester(t, h, admin)
	capturedCardReviewWithReferral(t, h, referrer, "")
	var code string
	queryRowArgs(t, `SELECT code FROM coaching_referral_codes WHERE owner_id=$1`, []any{referrerID}, &code)
	if len(code) != 6 {
		t.Fatalf("referrer has no code: %q", code)
	}
	_, buyer := demoRequester(t, h, admin)
	counted := capturedCardReviewWithReferral(t, h, buyer, code)
	var active int
	queryRowArgs(t, `SELECT count(*) FROM coaching_referral_counts WHERE referrer_id=$1 AND canceled_at IS NULL`, []any{referrerID}, &active)
	if active != 1 {
		t.Fatalf("friend count = %d, want 1", active)
	}
	activateReferralGrant(t, h, referrer, counted)
	// ¥8,000 の20%OFF＝¥1,600割引で使う（useRewardCoupon が価格を置く）。
	useRewardCoupon(t, h, admin, referrer)
	// 数えられていた購入を返金する（完了した返金の支払い状態遷移）。
	execSQLArgs(t, `UPDATE review_payments SET refunded_yen=amount_yen, status='refunded' WHERE request_id=$1`, counted)
	queryRowArgs(t, `SELECT count(*) FROM coaching_referral_counts WHERE referrer_id=$1 AND canceled_at IS NULL`, []any{referrerID}, &active)
	if active != 0 {
		t.Fatalf("friend count after refund = %d, want 0", active)
	}
	var grantStatus, reason string
	var offset int
	queryRowArgs(t, `SELECT status, cancel_reason, offset_amount_minor FROM referral_grants WHERE referrer_id=$1`,
		[]any{referrerID}, &grantStatus, &reason, &offset)
	if grantStatus != "canceled" || reason != "refund" || offset != 1600 {
		t.Fatalf("grant after refund status=%s reason=%s offset=%d, want canceled/refund/1600", grantStatus, reason, offset)
	}
	var balance int
	queryRowArgs(t, `SELECT balance_minor FROM referral_offsets WHERE owner_id=$1 AND currency='JPY'`, []any{referrerID}, &balance)
	if balance != 1600 {
		t.Fatalf("offset balance = %d, want 1600", balance)
	}
	var used, canceled int
	queryRowArgs(t, `SELECT count(*) FILTER (WHERE status='used'), count(*) FILTER (WHERE status='canceled')
		FROM coaching_coupons WHERE owner_id=$1 AND source='referral'`, []any{referrerID}, &used, &canceled)
	if used != 1 || canceled != 0 {
		t.Fatalf("reward coupons used=%d canceled=%d, want 1/0", used, canceled)
	}
}
