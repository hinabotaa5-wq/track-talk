package httpx_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/auth"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/internal/httpx"
	"github.com/jackc/pgx/v5/pgxpool"
)

// 同じDBと決済設定のまま、新規受付のみを停止したサーバーに切り替える。
func closedAcceptanceHandler(t *testing.T, cfg config.Config) http.Handler {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	v, err := auth.NewVerifier(cfg.JWTSecret, "", "authenticated")
	if err != nil {
		t.Fatal(err)
	}
	cfg.CoachingNewAcceptance = false
	return httpx.New(cfg, pool, v)
}

func TestAcceptanceClosedPreservesExistingFulfillmentAndLatePayments(t *testing.T) {
	fakeCoachingCloudinary(t)
	var cfg config.Config
	open, _ := setupStripeConfig(t, func(c *config.Config) { cfg = *c })
	admin := adminToken(t, open)
	coachID, coach := onDutyCoach(t, open, admin)
	_, owner := demoRequester(t, open, admin)
	createAwaiting := func() string {
		t.Helper()
		body := reviewBodyFor(t, open, owner)
		body["method"] = "card"
		body["requested_coach_id"] = coachID
		rec := createReviewWith(t, open, owner, "card", body)
		var created reviewRequestView
		if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &created) != nil || created.ID == "" {
			t.Fatalf("create awaiting %d %s", rec.Code, rec.Body.String())
		}
		return created.ID
	}
	request := createAwaiting()
	authorizeReview(t, open, request, "pi_existing_review")
	late := createAwaiting()
	closed := closedAcceptanceHandler(t, cfg)

	id := uuid.NewString()
	for _, path := range []string{
		"/v1/coaching/contracts", "/v1/coaching/requests",
		"/v1/coaching/requests/" + id + "/checkout", "/v1/coaching/consultations/" + id + "/submit",
		"/v1/coaching/consultations/" + id + "/checkout", "/v1/guardian/secret/consultations/" + id + "/checkout",
	} {
		rec := doJSON(t, closed, http.MethodPost, path, owner, nil)
		if rec.Code != 409 || !strings.Contains(rec.Body.String(), "new_acceptance_closed") {
			t.Fatalf("closed %s: %d %s", path, rec.Code, rec.Body.String())
		}
	}
	// チケット購入ルート自体が廃止され、受付停止中でも 404 になる（本体 #1909）。
	if rec := doJSON(t, closed, http.MethodPost, "/v1/coaching/tickets/checkout", owner, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("deleted ticket checkout %d %s", rec.Code, rec.Body.String())
	}
	// 停止前に開いた決済の遅延通知と再送を受け付ける。
	authorizeReview(t, closed, late, "pi_card_late_review")
	authorizeReview(t, closed, late, "pi_card_late_review")
	var lateStatus string
	queryRowArgs(t, `SELECT status FROM review_payments WHERE request_id=$1`, []any{late}, &lateStatus)
	if lateStatus != "authorized" {
		t.Fatalf("late payment status %s", lateStatus)
	}
	if rec := doJSON(t, closed, "POST", "/v1/coach/requests/"+request+"/start", coach, nil); rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	if rec := doJSON(t, closed, "POST", "/v1/coaching/requests/"+request+"/response", coach, responseBody()); rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	if rec := doJSON(t, closed, "GET", "/v1/coaching/requests/"+request, owner, nil); rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	if rec := doJSON(t, closed, "POST", "/v1/admin/coaching/tickets/"+late+"/refund", admin, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("deleted admin ticket refund %d %s", rec.Code, rec.Body.String())
	}
	rec := tick(t, closed, "tick-secret")
	if rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	for _, field := range []string{"tickets_released", "ticket_refunds_processed", "tickets_expired", "ticket_expiry_reminders"} {
		if strings.Contains(rec.Body.String(), field) {
			t.Fatalf("tick still reports %s: %s", field, rec.Body.String())
		}
	}
}

func reconciliation(t *testing.T, h http.Handler, admin string) map[string]int {
	t.Helper()
	rec := doJSON(t, h, "GET", "/v1/admin/coaching/reconciliation", admin, nil)
	if rec.Code != 200 {
		t.Fatalf("reconciliation %d %s", rec.Code, rec.Body.String())
	}
	var result map[string]int
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestReconciliationReportsCountsWithoutTicketsAndProtectsAdminAccess(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	coachID, coach := onDutyCoach(t, h, admin)
	_, owner := demoRequester(t, h, admin)
	path := "/v1/admin/coaching/reconciliation"
	for _, tc := range []struct {
		token string
		code  int
	}{{"", 401}, {owner, 403}} {
		if rec := doJSON(t, h, "GET", path, tc.token, nil); rec.Code != tc.code {
			t.Fatalf("access %d %s", rec.Code, rec.Body.String())
		}
	}
	body := reviewBodyFor(t, h, owner)
	body["method"] = "card"
	body["requested_coach_id"] = coachID
	rec := createReviewWith(t, h, owner, "card", body)
	var created reviewRequestView
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &created) != nil || created.ID == "" {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	authorizeReview(t, h, created.ID, "pi_reconciliation_review")
	if rec := doJSON(t, h, "POST", "/v1/coach/requests/"+created.ID+"/start", coach, nil); rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	if rec := doJSON(t, h, "POST", "/v1/coaching/requests/"+created.ID+"/response", coach, responseBody()); rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	if rec := tick(t, h, "tick-secret"); rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	result := reconciliation(t, h, admin)
	if result["unpaid_coach_earnings"] != 1 {
		t.Fatalf("earnings %+v", result)
	}
	for _, key := range []string{"pending_consultation_refunds", "pending_support_refunds"} {
		if value, ok := result[key]; !ok || value != 0 {
			t.Fatalf("healthy %s: %+v", key, result)
		}
	}
	// チケット廃止（本体 #1909）でチケット系の照合項目は返らない。
	for _, key := range []string{"ticket_lot_ledger_mismatches", "paid_purchases_without_lot", "consumed_ticket_earnings_mismatches", "pending_ticket_refunds"} {
		if _, ok := result[key]; ok {
			t.Fatalf("reconciliation still reports %s: %+v", key, result)
		}
	}
	if len(result) != 3 {
		t.Fatalf("reconciliation keys %+v", result)
	}
}

func TestAcceptanceClosedKeepsExistingContractCheckoutAndMessages(t *testing.T) {
	var cfg config.Config
	open, _ := setupStripeConfig(t, func(c *config.Config) { cfg = *c })
	_, coach, plan := planCoach(t, open, 5)
	_, owner := demoUser(t, open, time.Date(1995, 1, 1, 0, 0, 0, 0, time.UTC))
	rec := doJSON(t, open, "POST", "/v1/coaching/contracts", owner, contractBody(plan))
	if rec.Code != 201 {
		t.Fatal(rec.Body.String())
	}
	root := decodeContract(t, rec.Body.Bytes()).ID
	closed := closedAcceptanceHandler(t, cfg)
	rec = doJSON(t, closed, "POST", "/v1/coach/contracts/"+root+"/accept", coach, map[string]any{"agree_report": true, "agree_detection": true})
	if rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	rec = doJSON(t, closed, "POST", "/v1/coaching/contracts/"+root+"/checkout", owner, map[string]any{"method": "card"})
	if rec.Code != 200 {
		t.Fatalf("existing checkout %d %s", rec.Code, rec.Body.String())
	}
	paidSession(t, closed, sessionIDFor(t, root), "pi_existing_contract", 8000)
	rec = doJSON(t, closed, "GET", "/v1/coaching/contracts/"+root+"/messages", owner, nil)
	if rec.Code != 200 {
		t.Fatalf("messages %d %s", rec.Code, rec.Body.String())
	}
}
