package httpx_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

func textRetentionTransition(t *testing.T, age string) {
	t.Helper()
	var original time.Time
	queryRowArgs(t, `SELECT started_at FROM coaching_text_retention_transition`, nil, &original)
	execSQLArgs(t, `UPDATE coaching_text_retention_transition SET started_at=now()-$1::interval`, age)
	t.Cleanup(func() {
		execSQLArgs(t, `UPDATE coaching_text_retention_transition SET started_at=$1`, original)
	})
}

func acceptTextRetentionTerms(t *testing.T, h http.Handler, token string) {
	t.Helper()
	rec := doJSON(t, h, http.MethodPost, "/v1/me/consents/documents", token, map[string]any{"versions": documentVersions(), "language": "ja"})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("reconsent %d %s", rec.Code, rec.Body.String())
	}
}

func TestCoachingTextReconsentRetainsOnlyBothParties(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	textRetentionTransition(t, "1 day")
	create := func() (athlete, coach, contract, consultation string) {
		t.Helper()
		athlete, coach, contract = endedCashRoom(t, h)
		c := consultationDraft(t, h, athlete, "/v1/coaching/contracts/"+contract+"/consultations", uuid.NewString(), "保持対象の質問")
		consultationAction(t, h, athlete, c.ID, "submit", nil)
		if code := payConsultation(t, h, c.ID, 1200); code != http.StatusOK {
			t.Fatalf("pay %d", code)
		}
		consultationAction(t, h, coach, c.ID, "accept", nil)
		consultationAction(t, h, coach, c.ID, "answer", map[string]any{"body": "保持対象の回答"})
		execSQLArgs(t, `INSERT INTO coaching_messages(id,contract_id,sender_id,sender_role,body)
			SELECT gen_random_uuid(),id,coach_id,'coach','保持対象の文章' FROM coaching_contracts WHERE id=$1`, contract)
		// 新規契約・相談の既定は退会まで保持。旧条件（legacy1y）からの再同意を確かめるため明示する。
		execSQLArgs(t, `UPDATE coaching_contracts SET text_retention_policy='legacy1y' WHERE id=$1`, contract)
		execSQLArgs(t, `UPDATE coaching_consultations SET text_retention_policy='legacy1y' WHERE id=$1`, c.ID)
		execSQLArgs(t, `UPDATE coaching_contracts SET starts_at=now()-interval '14 months',ends_at=now()-interval '13 months' WHERE id=$1`, contract)
		execSQLArgs(t, `UPDATE coaching_consultations SET closed_at=now()-interval '13 months' WHERE id=$1`, c.ID)
		return athlete, coach, contract, c.ID
	}
	athlete, coach, contract, consultation := create()
	refused, lateCoach, oldContract, oldConsultation := create()

	check := func(table, id, want string, athleteConsent, coachConsent, purged bool) {
		t.Helper()
		var policy string
		var a, c, p bool
		if table == "consultation" {
			queryRowArgs(t, `SELECT text_retention_policy,text_retention_athlete_consent_at IS NOT NULL,text_retention_coach_consent_at IS NOT NULL,purged_at IS NOT NULL FROM coaching_consultations WHERE id=$1`, []any{id}, &policy, &a, &c, &p)
		} else {
			queryRowArgs(t, `SELECT text_retention_policy,text_retention_athlete_consent_at IS NOT NULL,text_retention_coach_consent_at IS NOT NULL,messages_purged_at IS NOT NULL FROM coaching_contracts WHERE id=$1`, []any{id}, &policy, &a, &c, &p)
		}
		if policy != want || a != athleteConsent || c != coachConsent || p != purged {
			t.Fatalf("%s %s: policy=%s athlete=%t coach=%t purged=%t", table, id, policy, a, c, p)
		}
	}
	acceptTextRetentionTerms(t, h, athlete)
	acceptTextRetentionTerms(t, h, refused)
	if r := tick(t, h, "tick-secret"); r.Code != http.StatusOK {
		t.Fatal(r.Body.String())
	}
	check("contract", contract, "legacy1y", true, false, false)
	check("consultation", consultation, "legacy1y", true, false, false)
	if r := doJSON(t, h, http.MethodGet, "/v1/coaching/contracts/"+contract+"/messages", athlete, nil); strings.Contains(r.Body.String(), "保持対象の文章") {
		t.Fatalf("old text reopened before both participants consented: %s", r.Body.String())
	}
	acceptTextRetentionTerms(t, h, coach)
	check("contract", contract, "until_withdrawal", true, true, false)
	check("consultation", consultation, "until_withdrawal", true, true, false)
	textRetentionTransition(t, "31 days")
	acceptTextRetentionTerms(t, h, lateCoach)
	if r := tick(t, h, "tick-secret"); r.Code != http.StatusOK {
		t.Fatal(r.Body.String())
	}
	check("contract", oldContract, "legacy1y", true, false, true)
	check("consultation", oldConsultation, "legacy1y", true, false, true)
	check("contract", contract, "until_withdrawal", true, true, false)
	check("consultation", consultation, "until_withdrawal", true, true, false)
	for _, tok := range []string{athlete, coach} {
		rec := doJSON(t, h, http.MethodGet, "/v1/coaching/contracts/"+contract+"/messages/export", tok, nil)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "保持対象の文章") || !strings.Contains(rec.Body.String(), "保持対象の回答") {
			t.Fatalf("retained export %d %s", rec.Code, rec.Body.String())
		}
	}
}

func TestArchivedContractTextRemainsWithAthleteAfterCoachWithdrawal(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	coach, athlete, id := activeContract(t, h)
	send := doJSON(t, h, http.MethodPost, "/v1/coaching/contracts/"+id+"/messages", coach, map[string]any{"body": "退会後にも残る助言"})
	if send.Code != http.StatusCreated {
		t.Fatalf("send %d %s", send.Code, send.Body.String())
	}
	menu := map[string]any{"title": "退会後にも残るメニュー", "days": []map[string]string{{"day": "月", "content": "スタート練習"}}}
	send = doJSON(t, h, http.MethodPost, "/v1/coaching/contracts/"+id+"/messages", coach, map[string]any{"menu": menu})
	if send.Code != http.StatusCreated {
		t.Fatalf("send menu %d %s", send.Code, send.Body.String())
	}
	execSQLArgs(t, `UPDATE coaching_contracts SET status='ended', ends_at=now()-interval '1 second' WHERE id=$1`, id)
	acceptTextRetentionTerms(t, h, athlete)
	acceptTextRetentionTerms(t, h, coach)
	withdrawExpect(t, h, coach, http.StatusOK)

	path := "/v1/me/coaching/contract-text-history"
	if r := doJSON(t, h, http.MethodGet, path, athlete, nil); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), id) {
		t.Fatalf("history list %d %s", r.Code, r.Body.String())
	}
	r := doJSON(t, h, http.MethodGet, path+"/"+id+"?format=text", athlete, nil)
	if r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "退会後にも残る助言") || !strings.Contains(r.Body.String(), "退会後にも残るメニュー") {
		t.Fatalf("history export %d %s", r.Code, r.Body.String())
	}
	_, other, _ := activeContract(t, h)
	if r := doJSON(t, h, http.MethodGet, path+"/"+id, other, nil); r.Code != http.StatusNotFound {
		t.Fatalf("other accessed text %d %s", r.Code, r.Body.String())
	}
	withdrawExpect(t, h, athlete, http.StatusOK)
	if r := doJSON(t, h, http.MethodGet, path+"/"+id, athlete, nil); r.Code != http.StatusUnauthorized {
		t.Fatalf("history after athlete withdrawal %d %s", r.Code, r.Body.String())
	}
	var remaining int
	queryRowArgs(t, `SELECT count(*)::int FROM coaching_contract_text_history WHERE id=$1`, []any{id}, &remaining)
	if remaining != 0 {
		t.Fatal("archived text remains after athlete withdrawal")
	}
}

func TestContractConsultationSalesEndedForAllPurchaseEntrypoints(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripeConfig(t, func(cfg *config.Config) { cfg.ContractConsultationSales = false })
	athlete, _, contract := endedCashRoom(t, h)
	path := "/v1/coaching/contracts/" + contract + "/consultations"
	if r := doJSON(t, h, http.MethodGet, path, athlete, nil); r.Code != http.StatusOK ||
		!strings.Contains(r.Body.String(), `"can_purchase":false`) || !strings.Contains(r.Body.String(), "継続プランの追加相談は販売を終了しました") {
		t.Fatalf("room %d %s", r.Code, r.Body.String())
	}
	if r := doJSON(t, h, http.MethodPost, path, athlete, map[string]any{"request_key": uuid.NewString(), "body": "新しい相談"}); r.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(r.Body.String(), "consultation_sales_ended") {
		t.Fatalf("draft %d %s", r.Code, r.Body.String())
	}
	consultation := uuid.NewString()
	execSQLArgs(t, `INSERT INTO coaching_consultations(id,requester_id,coach_id,request_key,contract_id,minor,funding,price_yen,share_percent,question)
		SELECT $2,requester_id,coach_id,gen_random_uuid(),id,false,'cash',1200,75,'旧下書き' FROM coaching_contracts WHERE id=$1`, contract, consultation)
	for _, action := range []string{"submit", "checkout"} {
		if action == "checkout" {
			execSQLArgs(t, `UPDATE coaching_consultations SET status='awaiting_payment' WHERE id=$1`, consultation)
		}
		r := doJSON(t, h, http.MethodPost, "/v1/coaching/consultations/"+consultation+"/"+action, athlete, nil)
		if r.Code != http.StatusUnprocessableEntity || !strings.Contains(r.Body.String(), "consultation_sales_ended") {
			t.Fatalf("%s %d %s", action, r.Code, r.Body.String())
		}
	}
}

func TestOneTimeAndPremiumReviewTextSurvivesLegacyDeadline(t *testing.T) {
	h := setup(t)
	admin := adminToken(t, h)
	athleteID, athlete := demoRequester(t, h, admin)
	coachID, _ := onDutyCoach(t, h, admin)
	for _, plan := range []string{"standard", "premium"} {
		r := seedReview(t, athleteID, coachID, "returned", "13 months", "13 months", "13 months")
		execSQLArgs(t, `UPDATE review_requests SET question='依頼の文章', videos_purged_at=now() WHERE id=$1`, r.id)
		execSQLArgs(t, `UPDATE review_responses SET clarify_body='確認の文章', clarification='補足の文章' WHERE request_id=$1`, r.id)
		wantAnswer := "よいところ"
		if plan == "premium" {
			execSQLArgs(t, `UPDATE review_requests SET plan='premium' WHERE id=$1`, r.id)
			wantAnswer = "プレミアムの回答"
			execSQLArgs(t, `UPDATE review_responses SET summary=$2 WHERE request_id=$1`, r.id, wantAnswer)
		}
		rec := doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+r.id, athlete, nil)
		for _, want := range []string{"依頼の文章", wantAnswer, "確認の文章", "補足の文章"} {
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), want) {
				t.Fatalf("%s response missing %q: %d %s", plan, want, rec.Code, rec.Body.String())
			}
		}
	}
}

func TestCoachingTextReconsentNotRequiredForExistingAthletePurchase(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, f := setupStripe(t)
	admin := adminToken(t, h)
	_, _ = onDutyCoach(t, h, admin)
	athleteID, athlete := demoRequester(t, h, admin)
	execSQLArgs(t, `UPDATE profiles SET created_at=now()-interval '1 year' WHERE id=$1`, athleteID)
	// #1864: 文章保持の再同意が未了でも、初回同意済みなら購入は止まらない。
	execSQLArgs(t, `UPDATE document_consents SET version='privacy-2026-12-13' WHERE user_id=$1 AND document='privacy'`, athleteID)
	body := reviewBodyFor(t, h, athlete)
	body["method"] = "card"
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", athlete, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("purchase before text-retention reconsent: %d %s", rec.Code, rec.Body.String())
	}
	if len(f.sessions) != 1 {
		t.Fatal("checkout not opened")
	}
	// 保持延長の同意は任意で記録できる。
	acceptTextRetentionTerms(t, h, athlete)
}
