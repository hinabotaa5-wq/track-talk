package httpx_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

// 本体 #2090：未成年（の可能性がある人）は保護者許可チェックを通しても海外コーチに
// 申し込めず、正しい理由で止まる。国内コーチは従来どおり保護者許可で申し込める。
// 成人は海外コーチの両プランに申し込める。
func TestMinorForeignCoachApplicationBlocked(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupCoachChoice(t)
	admin := adminToken(t, h)
	foreignCoach, _ := foreignOnDutyCoach(t, h, admin, "GB")
	setPremiumPrice(t, foreignCoach, 500)
	domesticCoach, _ := onDutyCoach(t, h, admin)
	setPremiumPrice(t, domesticCoach, 500)
	_, minor := demoUser(t, h, time.Date(time.Now().Year()-14, 1, 1, 0, 0, 0, 0, time.UTC))

	// 未成年×海外コーチ（スタンダード）：保護者許可・特定同意があっても不可。
	body := withForeignConsent(standardBodyFor(t, h, minor, foreignCoach))
	body["guardian_permission"] = true
	rec := createReviewWith(t, h, minor, "card", body)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "minor_foreign_coach_not_allowed") {
		t.Fatalf("minor foreign standard %d %s", rec.Code, rec.Body.String())
	}

	// 未成年×海外コーチ（プレミアム）：同じく不可で、13歳未満の文言にはならない。
	pbody := withForeignConsent(premiumBody(t, h, minor, foreignCoach, g("race", 1)))
	rec = doJSON(t, h, http.MethodPost, "/v1/coaching/requests", minor, pbody)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "minor_foreign_coach_not_allowed") ||
		strings.Contains(rec.Body.String(), "under_13_not_allowed") {
		t.Fatalf("minor foreign premium %d %s", rec.Code, rec.Body.String())
	}

	// 未成年×国内コーチ（スタンダード・プレミアム）：保護者許可で従来どおり申し込める。
	body = standardBodyFor(t, h, minor, domesticCoach)
	body["guardian_permission"] = true
	if rec := createReviewWith(t, h, minor, "card", body); rec.Code != http.StatusCreated {
		t.Fatalf("minor domestic standard %d %s", rec.Code, rec.Body.String())
	}
	pbody = premiumBody(t, h, minor, domesticCoach, g("race", 1))
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", minor, pbody); rec.Code != http.StatusCreated {
		t.Fatalf("minor domestic premium %d %s", rec.Code, rec.Body.String())
	}

	// 成人×海外コーチ（プレミアム）：申し込める。
	_, adult := demoRequester(t, h, admin)
	pbody = withForeignConsent(premiumBody(t, h, adult, foreignCoach, g("race", 1)))
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", adult, pbody); rec.Code != http.StatusCreated {
		t.Fatalf("adult foreign premium %d %s", rec.Code, rec.Body.String())
	}
}

// 本体 #2090：13歳未満は入口で止まり、profile にも早期表示用の印が付く。
func TestUnder13ApplicationBlockedAtEntry(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupCoachChoice(t)
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	_, under13 := demoUser(t, h, time.Date(time.Now().Year()-11, 1, 1, 0, 0, 0, 0, time.UTC))

	var me struct {
		Under13 bool `json:"under_13_not_allowed"`
	}
	rec := doJSON(t, h, http.MethodGet, "/v1/me", under13, nil)
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &me) != nil || !me.Under13 {
		t.Fatalf("me under13 %d %s", rec.Code, rec.Body.String())
	}

	body := standardBodyFor(t, h, under13, coach)
	body["guardian_permission"] = true
	rec = createReviewWith(t, h, under13, "card", body)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "under_13_not_allowed") {
		t.Fatalf("under13 standard %d %s", rec.Code, rec.Body.String())
	}
}

// 本体 #2090：指定コーチが候補に入らない理由を返す。管理者・コーチ本人の自己申込みは
// self、プレミアム価格未設定は premium_not_offered、受付停止は not_accepting。
func TestNomineesCoachUnavailableReason(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupCoachChoice(t)
	admin := adminToken(t, h)
	premiumCoach, coachToken := onDutyCoach(t, h, admin)
	setPremiumPrice(t, premiumCoach, 500)
	standardOnlyCoach, _ := onDutyCoach(t, h, admin)
	_, athlete := demoRequester(t, h, admin)

	reason := func(tok, coachID string) string {
		t.Helper()
		rec := doJSON(t, h, http.MethodGet,
			"/v1/coaching/nominees?event=100m&plan=premium&coach="+coachID, tok, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("nominees %d %s", rec.Code, rec.Body.String())
		}
		var out struct {
			Reason *string `json:"coach_unavailable_reason"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Reason == nil {
			t.Fatalf("nominees body %s", rec.Body.String())
		}
		return *out.Reason
	}

	if got := reason(athlete, premiumCoach.String()); got != "" {
		t.Fatalf("available coach reason=%q want empty", got)
	}
	if got := reason(coachToken, premiumCoach.String()); got != "self" {
		t.Fatalf("self reason=%q want self", got)
	}
	if got := reason(athlete, standardOnlyCoach.String()); got != "premium_not_offered" {
		t.Fatalf("standard-only reason=%q want premium_not_offered", got)
	}
	execSQLArgs(t, `UPDATE coach_profiles SET on_duty = false WHERE profile_id = $1`, premiumCoach)
	if got := reason(athlete, premiumCoach.String()); got != "not_accepting" {
		t.Fatalf("off-duty reason=%q want not_accepting", got)
	}
}
