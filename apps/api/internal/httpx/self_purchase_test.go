package httpx_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/internal/httpx"
)

// prepareCoachAsBuyer は、コーチ本人を申込みの入口（購入同意・生年月）まで通す。
func prepareCoachAsBuyer(t *testing.T, h http.Handler, id uuid.UUID, tok string) {
	t.Helper()
	acceptPurchaseConsents(t, h, tok)
	httpx.OpenCoachingForTest(id)
	if rec := doJSON(t, h, http.MethodPut, "/v1/me/birth-month", tok, map[string]any{"birth_month": "1995-04"}); rec.Code != http.StatusOK {
		t.Fatalf("birth month %d %s", rec.Code, rec.Body.String())
	}
}

func countReviewRequestsBy(t *testing.T, id uuid.UUID) int {
	t.Helper()
	var n int
	queryRowArgs(t, `SELECT count(*) FROM review_requests WHERE requester_id = $1`, []any{id}, &n)
	return n
}

// 本体 #2194: コーチ本人が自分を指名すると、国内スタンダード・プレミアムとも申込みが止まる。他人への申込みは従来どおり通る。
func TestCoachSelfPurchaseBlockedDomestic(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupCoachChoice(t)
	admin := adminToken(t, h)
	coach, coachTok := onDutyCoach(t, h, admin)
	setPremiumPrice(t, coach, 500)
	other, _ := onDutyCoach(t, h, admin)
	prepareCoachAsBuyer(t, h, coach, coachTok)

	for name, body := range map[string]map[string]any{
		"standard": standardBodyFor(t, h, coachTok, coach),
		"premium":  premiumBody(t, h, coachTok, coach, g("race", 3), g("start", 2)),
	} {
		rec := createReviewWith(t, h, coachTok, "card", body)
		if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "self_purchase_not_allowed") {
			t.Fatalf("%s self = %d %s", name, rec.Code, rec.Body.String())
		}
	}
	if n := countReviewRequestsBy(t, coach); n != 0 {
		t.Fatalf("self requests created = %d", n)
	}

	// コーチでも、他のコーチへの申込みは従来どおり通る。
	if rec := createReviewWith(t, h, coachTok, "card", standardBodyFor(t, h, coachTok, other)); rec.Code != http.StatusCreated {
		t.Fatalf("coach to other = %d %s", rec.Code, rec.Body.String())
	}
	// 選手からそのコーチへの申込みも従来どおり通る。
	_, athlete := demoRequester(t, h, admin)
	if rec := createReviewWith(t, h, athlete, "card", standardBodyFor(t, h, athlete, coach)); rec.Code != http.StatusCreated {
		t.Fatalf("athlete to coach = %d %s", rec.Code, rec.Body.String())
	}
}

// 本体 #2194: 米国居住のコーチ本人が自分を指名した USD 申込みも、支払い画面を作る前に止まる。
func TestCoachSelfPurchaseBlockedUSD(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, f := setupStripeConfigWithSalesTax(t, func(cfg *config.Config) { cfg.USPurchaseEnabled = true }, syntheticUSRates{})
	admin := adminToken(t, h)
	coach, coachTok := onDutyCoach(t, h, admin)
	seedUSDCheckoutPrices(t, coach)
	prepareCoachAsBuyer(t, h, coach, coachTok)
	setTestResidence(t, coach, "US", "PA")
	setTestAdultAssessment(t, coach, "PA")
	seedUSConsents(t, coach)

	body := reviewBodyFor(t, h, coachTok)
	body["method"] = "card"
	body["requested_coach_id"] = coach.String()
	body = addUSConsentBody(body)
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", coachTok, body)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "self_purchase_not_allowed") {
		t.Fatalf("usd self = %d %s", rec.Code, rec.Body.String())
	}
	f.mu.Lock()
	sessions := len(f.sessions)
	f.mu.Unlock()
	if sessions != 0 {
		t.Fatalf("checkout sessions created = %d", sessions)
	}
	var intents int
	queryRowArgs(t, `SELECT count(*) FROM us_exposure_intents`, nil, &intents)
	if intents != 0 {
		t.Fatalf("exposure intents = %d", intents)
	}
}
