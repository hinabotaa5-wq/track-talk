package httpx_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

func setCoachPayoutsEnabled(t *testing.T, coach uuid.UUID, enabled bool) {
	t.Helper()
	execSQLArgs(t, `UPDATE coach_profiles SET payouts_enabled = $2 WHERE profile_id = $1`, coach, enabled)
}

type publicCoachView struct {
	ID               string  `json:"id"`
	OnDuty           bool    `json:"on_duty"`
	IdentityVerifier *string `json:"identity_verifier"`
}

func publicCoachDetail(t *testing.T, h http.Handler, coach uuid.UUID) publicCoachView {
	t.Helper()
	r := doJSON(t, h, http.MethodGet, "/v1/coaches/"+coach.String(), "", nil)
	if r.Code != http.StatusOK {
		t.Fatalf("detail for %s: %d %s", coach, r.Code, r.Body.String())
	}
	var out publicCoachView
	if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// 本体 #1895：受け取り口座の登録は表示の条件にしない。国内・口座未登録でも
// 一覧・特集・詳細に出るが、受付停止中（on_duty false）で本人確認ピルは付かず、
// 指名候補と継続プラン一覧には出ない。海外コーチは従来どおり公開・指名できる。
func TestPublicCoachesAndNomineesPayoutGate(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripeConfig(t, func(c *config.Config) { c.CoachingCoachList = true })
	admin := adminToken(t, h)
	ready, _ := onDutyCoach(t, h, admin)
	notReady, _ := onDutyCoach(t, h, admin)
	// 口座未登録の状態にする（on_duty は DB 上 true のまま残す）。
	execSQLArgs(t, `UPDATE coach_profiles SET stripe_account_id = NULL, payouts_enabled = false WHERE profile_id = $1`, notReady)
	overseas, _ := onDutyCoach(t, h, admin)
	execSQLArgs(t, `UPDATE coach_profiles SET country_code = 'US', stripe_account_id = NULL, payouts_enabled = false WHERE profile_id = $1`, overseas)

	for _, path := range []string{"/v1/coaches", "/v1/coaching/featured-coaches"} {
		r := doJSON(t, h, http.MethodGet, path, "", nil)
		body := r.Body.String()
		if r.Code != http.StatusOK || !strings.Contains(body, ready.String()) ||
			!strings.Contains(body, overseas.String()) || !strings.Contains(body, notReady.String()) {
			t.Fatalf("%s %d %s", path, r.Code, body)
		}
	}
	if got := publicCoachDetail(t, h, notReady); got.OnDuty || got.IdentityVerifier != nil {
		t.Fatalf("not ready detail on_duty=%v identity=%v, want false/nil", got.OnDuty, got.IdentityVerifier)
	}
	if got := publicCoachDetail(t, h, ready); !got.OnDuty || got.IdentityVerifier == nil || *got.IdentityVerifier != "stripe" {
		t.Fatalf("ready detail on_duty=%v identity=%v, want true/stripe", got.OnDuty, got.IdentityVerifier)
	}
	if got := publicCoachDetail(t, h, overseas); !got.OnDuty {
		t.Fatalf("overseas detail on_duty=%v, want true", got.OnDuty)
	}
	_, tu := demoRequester(t, h, admin)
	r := doJSON(t, h, http.MethodGet, "/v1/coaching/nominees?event=100m", tu, nil)
	body := r.Body.String()
	if r.Code != http.StatusOK || !strings.Contains(body, ready.String()) ||
		!strings.Contains(body, overseas.String()) || strings.Contains(body, notReady.String()) {
		t.Fatalf("nominees %d %s", r.Code, body)
	}
	if body := doJSON(t, h, http.MethodGet, "/v1/coaches/support-plan", "", nil).Body.String(); strings.Contains(body, notReady.String()) {
		t.Fatalf("support-plan lists coach without payouts: %s", body)
	}
	// 口座の手続きが済めば（webhook で payouts_enabled が立てば）受付中表示と
	// 本人確認ピルが付く。
	execSQLArgs(t, `UPDATE coach_profiles SET stripe_account_id = $2, payouts_enabled = true WHERE profile_id = $1`, notReady, "acct_"+notReady.String())
	if got := publicCoachDetail(t, h, notReady); !got.OnDuty || got.IdentityVerifier == nil || *got.IdentityVerifier != "stripe" {
		t.Fatalf("detail after payouts on_duty=%v identity=%v, want true/stripe", got.OnDuty, got.IdentityVerifier)
	}
}

// A3：Stripe 未設定（デモ・ローカル）では、payouts_enabled = false でも従来どおり出て、
// on_duty も DB 値のまま返る。
func TestPublicCoachesWithoutStripeIgnorePayouts(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setupConfig(t, func(c *config.Config) { c.CoachingCoachList = true })
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	setCoachPayoutsEnabled(t, coach, false)
	if r := doJSON(t, h, http.MethodGet, "/v1/coaches", "", nil); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), coach.String()) {
		t.Fatalf("coaches %d %s", r.Code, r.Body.String())
	}
	if got := publicCoachDetail(t, h, coach); !got.OnDuty {
		t.Fatalf("detail on_duty=%v, want true without Stripe", got.OnDuty)
	}
}

// A7：継続プランの一覧（support-plan）は相談申込みの入口なので、口座未完了の
// 国内コーチは出ない（本体 #1895 でも維持）。
func TestSupportPlanListHidesCoachWithoutPayouts(t *testing.T) {
	h, _ := setupStripeConfig(t, nil)
	coach, _ := consultCoach(t, h)
	if body := doJSON(t, h, http.MethodGet, "/v1/coaches/support-plan", "", nil).Body.String(); !strings.Contains(body, coach.String()) {
		t.Fatalf("ready coach missing: %s", body)
	}
	setCoachPayoutsEnabled(t, coach, false)
	if body := doJSON(t, h, http.MethodGet, "/v1/coaches/support-plan", "", nil).Body.String(); strings.Contains(body, coach.String()) {
		t.Fatalf("coach without payouts listed: %s", body)
	}
}
