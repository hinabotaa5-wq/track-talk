package httpx_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

// コーチの「本人確認済み」表示（本体 #1155）。
// 公開コーチ JSON の identity_verifier は、Stripe の口座手続きが済んでいれば "stripe"、
// そうでなく運営が Wise の登録名を確認済みなら "wise"、どちらでもなければ null（キーは常に出す）。

func setCoachIdentityState(t *testing.T, coach uuid.UUID, stripeAccount bool, payouts bool, wise bool) {
	t.Helper()
	var acct any
	if stripeAccount {
		acct = "acct_" + coach.String()
	}
	var wiseAt any
	if wise {
		wiseAt = time.Now()
	}
	execSQLArgs(t, `UPDATE coach_profiles SET stripe_account_id = $2, payouts_enabled = $3, wise_identity_verified_at = $4 WHERE profile_id = $1`,
		coach, acct, payouts, wiseAt)
}

// identityVerifierOf は、一覧と詳細の両方で identity_verifier を読み、キーがあることと両者の一致を確かめる。
func identityVerifierOf(t *testing.T, h http.Handler, coach uuid.UUID) any {
	t.Helper()
	row, ok := publicCoachesByID(t, h)[coach.String()]
	if !ok {
		t.Fatalf("coach %s not listed", coach)
	}
	listed, ok := row["identity_verifier"]
	if !ok {
		t.Fatalf("list: identity_verifier key missing: %v", row)
	}
	detail := publicCoach(t, h, coach)
	got, ok := detail["identity_verifier"]
	if !ok {
		t.Fatalf("detail: identity_verifier key missing: %v", detail)
	}
	if got != listed {
		t.Fatalf("list %v != detail %v", listed, got)
	}
	return got
}

// T1〜T4（Stripe 未設定の環境で列を直接置いて判定だけを見る）。
func TestPublicCoachIdentityVerifier(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setupConfig(t, func(c *config.Config) { c.CoachingCoachList = true })
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)

	cases := []struct {
		name                  string
		stripe, payouts, wise bool
		want                  any
	}{
		{"T1 stripe account + payouts", true, true, false, "stripe"},
		{"T2 nothing", false, false, false, nil},
		{"T3 wise only", false, false, true, "wise"},
		{"T4 both prefers stripe", true, true, true, "stripe"},
		// Stripe 口座はあるが手続き未完了なら Stripe ではない。
		{"stripe account without payouts", true, false, false, nil},
		{"stripe account without payouts + wise", true, false, true, "wise"},
		// 口座 ID が無いのに payouts_enabled だけ立っている（デモ等）なら Stripe としない。
		{"payouts without account", false, true, false, nil},
	}
	for _, c := range cases {
		setCoachIdentityState(t, coach, c.stripe, c.payouts, c.wise)
		if got := identityVerifierOf(t, h, coach); got != c.want {
			t.Fatalf("%s: identity_verifier = %v, want %v", c.name, got, c.want)
		}
	}
}

// T1（Stripe 設定済みの環境）：国内コーチは口座手続きが済むと本人確認に "stripe" が付く。
// 口座手続きが未完了でも公開表示はされ（本体 #1895）、受付停止中（on_duty=false）で出る。
func TestPublicCoachIdentityVerifierWithStripe(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripeConfig(t, func(c *config.Config) { c.CoachingCoachList = true })
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	setCoachIdentityState(t, coach, true, true, false)
	if got := identityVerifierOf(t, h, coach); got != "stripe" {
		t.Fatalf("identity_verifier = %v", got)
	}
	// 国内コーチは口座手続きが未完了でも公開面に出る（本体 #1895）。本人確認は Wise の印で
	// "wise" になるが、受付は開始できず on_duty=false で表示される。
	setCoachIdentityState(t, coach, true, false, true)
	if got := identityVerifierOf(t, h, coach); got != "wise" {
		t.Fatalf("identity_verifier = %v, want wise", got)
	}
	if detail := publicCoach(t, h, coach); detail["on_duty"] != false {
		t.Fatalf("on_duty = %v, want false without payouts", detail["on_duty"])
	}
}

// T5：運営専用の設定エンドポイント。
func TestAdminSetCoachWiseIdentity(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setupConfig(t, func(c *config.Config) { c.CoachingCoachList = true })
	admin := adminToken(t, h)
	coach, tcoach := onDutyCoach(t, h, admin)
	setCoachIdentityState(t, coach, false, false, false)
	_, tplayer := demoRequester(t, h, admin)
	url := "/v1/admin/coaching/coaches/" + coach.String() + "/wise-identity"

	wiseAt := func() *time.Time {
		var at *time.Time
		queryRowArgs(t, `SELECT wise_identity_verified_at FROM coach_profiles WHERE profile_id = $1`, []any{coach}, &at)
		return at
	}

	// 運営以外は設定できない（コーチ本人・選手は 403、未ログインは 401）。
	if rec := doJSON(t, h, http.MethodPost, url, tcoach, map[string]any{"verified": true}); rec.Code != http.StatusForbidden {
		t.Fatalf("coach self %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, url, tplayer, map[string]any{"verified": true}); rec.Code != http.StatusForbidden {
		t.Fatalf("player %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, url, "", map[string]any{"verified": true}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous %d %s", rec.Code, rec.Body.String())
	}
	if wiseAt() != nil {
		t.Fatal("changed by non-admin")
	}
	// verified が無い場合は 422（フィールドエラー）、型が違う場合は 400 で、どちらも変えない。
	if rec := doJSON(t, h, http.MethodPost, url, admin, map[string]any{}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("missing verified %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, url, admin, map[string]any{"verified": "yes"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("string verified %d %s", rec.Code, rec.Body.String())
	}
	if wiseAt() != nil {
		t.Fatal("changed by invalid request")
	}
	// 存在しないコーチは 404。
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+uuid.NewString()+"/wise-identity", admin, map[string]any{"verified": true}); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown coach %d %s", rec.Code, rec.Body.String())
	}

	// 管理者は設定できる（時刻が入り、レスポンスで読み戻せる）。公開面は "wise" になる。
	before := time.Now().Add(-time.Minute)
	rec := doJSON(t, h, http.MethodPost, url, admin, map[string]any{"verified": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("set %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Application map[string]any `json:"application"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	s, ok := body.Application["wise_identity_verified_at"].(string)
	if !ok {
		t.Fatalf("response wise_identity_verified_at: %v", body.Application)
	}
	if at, err := time.Parse(time.RFC3339Nano, s); err != nil || at.Before(before) {
		t.Fatalf("response time %q %v", s, err)
	}
	if at := wiseAt(); at == nil || at.Before(before) {
		t.Fatalf("stored %v", at)
	}
	if got := identityVerifierOf(t, h, coach); got != "wise" {
		t.Fatalf("after set: %v", got)
	}

	// 解除すると NULL に戻り、公開面は null。
	rec = doJSON(t, h, http.MethodPost, url, admin, map[string]any{"verified": false})
	if rec.Code != http.StatusOK {
		t.Fatalf("unset %d %s", rec.Code, rec.Body.String())
	}
	body.Application = nil
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if v, ok := body.Application["wise_identity_verified_at"]; !ok || v != nil {
		t.Fatalf("response after unset: %v", body.Application)
	}
	if wiseAt() != nil {
		t.Fatal("not cleared")
	}
	if got := identityVerifierOf(t, h, coach); got != nil {
		t.Fatalf("after unset: %v", got)
	}
}
