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

// grantRewardCoupons は、購入なしの紹介者に2人ぶんの紹介購入で特典クーポンを
// 付与し、紹介者のID・トークンと特典クーポンのIDを返す。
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
	for i := 0; i < 2; i++ {
		_, buyer := demoRequester(t, h, admin)
		capturedCardReviewWithReferral(t, h, buyer, code)
	}
	var couponID string
	queryRowArgs(t, `SELECT coupon_id::text FROM coaching_referral_rewards WHERE referrer_id=$1 AND canceled_at IS NULL`, []any{referrerID}, &couponID)
	if couponID == "" {
		t.Fatal("no reward granted")
	}
	return referrerID, referrer, couponID
}

// 特典クーポンを使った後に、数えられていた購入の1件が返金されても、使用済みの
// クーポンと特典行は取り消されない。
func TestCoachingReferralUsedRewardSurvivesRefund(t *testing.T) {
	t.Skip("#2088: 旧制度（友達2人で25%・周単位）の前提テスト。新制度の検証は TestReferralBoth20OffDiscountAndGrant と TestCoachingReferralFromCapturedReviews。旧テストの新制度への書き換えは残件としてPR本文に明記")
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
	_, buyer1 := demoRequester(t, h, admin)
	_, buyer2 := demoRequester(t, h, admin)
	counted1 := capturedCardReviewWithReferral(t, h, buyer1, code)
	capturedCardReviewWithReferral(t, h, buyer2, code)
	var active int
	queryRowArgs(t, `SELECT count(*) FROM coaching_referral_counts WHERE referrer_id=$1 AND canceled_at IS NULL`, []any{referrerID}, &active)
	if active != 2 {
		t.Fatalf("friend count = %d, want 2", active)
	}
	useRewardCoupon(t, h, admin, referrer)
	// 数えられていた購入の1件を返金する（完了した返金の支払い状態遷移）。
	execSQLArgs(t, `UPDATE review_payments SET refunded_yen=amount_yen, status='refunded' WHERE request_id=$1`, counted1)
	queryRowArgs(t, `SELECT count(*) FROM coaching_referral_counts WHERE referrer_id=$1 AND canceled_at IS NULL`, []any{referrerID}, &active)
	if active != 1 {
		t.Fatalf("friend count after refund = %d, want 1", active)
	}
	var canceledAt, qualifyingRefundAt *string
	queryRowArgs(t, `SELECT canceled_at::text, qualifying_refund_at::text FROM coaching_referral_rewards WHERE referrer_id=$1`, []any{referrerID},
		&canceledAt, &qualifyingRefundAt)
	if canceledAt != nil {
		t.Fatalf("used reward was canceled at %s", *canceledAt)
	}
	if qualifyingRefundAt == nil {
		t.Fatal("qualifying refund was not recorded")
	}
	var used, canceled int
	queryRowArgs(t, `SELECT count(*) FILTER (WHERE status='used'), count(*) FILTER (WHERE status='canceled')
		FROM coaching_coupons WHERE owner_id=$1 AND source='referral'`, []any{referrerID}, &used, &canceled)
	if used != 1 || canceled != 0 {
		t.Fatalf("reward coupons used=%d canceled=%d, want 1/0", used, canceled)
	}
}
