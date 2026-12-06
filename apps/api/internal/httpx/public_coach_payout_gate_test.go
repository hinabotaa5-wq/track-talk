package httpx_test

import (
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

// Stripe 設定時も、運営が Wise で送金する海外コーチは公開・指名できる。
func TestPublicCoachesAndNomineesPayoutGate(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripeConfig(t, func(c *config.Config) { c.CoachingCoachList = true })
	admin := adminToken(t, h)
	ready, _ := onDutyCoach(t, h, admin)
	notReady, _ := onDutyCoach(t, h, admin)
	setCoachPayoutsEnabled(t, notReady, false)
	overseas, _ := onDutyCoach(t, h, admin)
	execSQLArgs(t, `UPDATE coach_profiles SET country_code = 'US', stripe_account_id = NULL, payouts_enabled = false WHERE profile_id = $1`, overseas)

	for _, path := range []string{"/v1/coaches", "/v1/coaching/featured-coaches"} {
		r := doJSON(t, h, http.MethodGet, path, "", nil)
		body := r.Body.String()
		if r.Code != http.StatusOK || !strings.Contains(body, ready.String()) ||
			!strings.Contains(body, overseas.String()) || strings.Contains(body, notReady.String()) {
			t.Fatalf("%s %d %s", path, r.Code, body)
		}
	}
	if r := doJSON(t, h, http.MethodGet, "/v1/coaches/"+notReady.String(), "", nil); r.Code != http.StatusNotFound || !strings.Contains(r.Body.String(), "coach_not_public") {
		t.Fatalf("not ready detail %d %s", r.Code, r.Body.String())
	}
	for _, coach := range []uuid.UUID{ready, overseas} {
		if r := doJSON(t, h, http.MethodGet, "/v1/coaches/"+coach.String(), "", nil); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), coach.String()) {
			t.Fatalf("detail for %s: %d %s", coach, r.Code, r.Body.String())
		}
	}
	_, tu := demoRequester(t, h, admin)
	r := doJSON(t, h, http.MethodGet, "/v1/coaching/nominees?event=100m", tu, nil)
	body := r.Body.String()
	if r.Code != http.StatusOK || !strings.Contains(body, ready.String()) ||
		!strings.Contains(body, overseas.String()) || strings.Contains(body, notReady.String()) {
		t.Fatalf("nominees %d %s", r.Code, body)
	}
	// 口座の手続きが済めば（webhook で payouts_enabled が立てば）次から出る。
	setCoachPayoutsEnabled(t, notReady, true)
	if r := doJSON(t, h, http.MethodGet, "/v1/coaches/"+notReady.String(), "", nil); r.Code != http.StatusOK {
		t.Fatalf("detail after payouts %d %s", r.Code, r.Body.String())
	}
}

// A3：Stripe 未設定（デモ・ローカル）では、payouts_enabled = false でも従来どおり出る。
func TestPublicCoachesWithoutStripeIgnorePayouts(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setupConfig(t, func(c *config.Config) { c.CoachingCoachList = true })
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	setCoachPayoutsEnabled(t, coach, false)
	if r := doJSON(t, h, http.MethodGet, "/v1/coaches", "", nil); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), coach.String()) {
		t.Fatalf("coaches %d %s", r.Code, r.Body.String())
	}
	if r := doJSON(t, h, http.MethodGet, "/v1/coaches/"+coach.String(), "", nil); r.Code != http.StatusOK {
		t.Fatalf("detail %d %s", r.Code, r.Body.String())
	}
}

// A7：継続プランの一覧（support-plan）でも、口座未完了のコーチは出ない。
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
