package httpx_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

// 本体 #1909：チケット完全廃止。チケット指定の申込みはカード申込みへ黙って
// 変換せず、400 tickets_abolished（日英固定文面）で明示拒否する。

func expectTicketsAbolished(t *testing.T, recCode int, body, message string) {
	t.Helper()
	if recCode != http.StatusBadRequest || !strings.Contains(body, `"tickets_abolished"`) || !strings.Contains(body, message) {
		t.Fatalf("tickets abolished: %d %s, want 400 with %q", recCode, body, message)
	}
}

func TestTicketDesignationRejectedStandardAndPremium(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	setPremiumPrice(t, coach, 8000)
	userID, tu := demoRequester(t, h, admin)

	designations := []map[string]any{
		{"method": "tickets"},
		{"method": "card", "use_tickets": true},
		{"method": "card", "ticket_kind": "normal"},
		{"method": "card", "ticket_kind": "reward"},
	}
	for _, d := range designations {
		body := reviewBodyFor(t, h, tu)
		body["requested_coach_id"] = coach
		for k, v := range d {
			body[k] = v
		}
		rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, body)
		expectTicketsAbolished(t, rec.Code, rec.Body.String(), "チケットでの申込みは終了しました。カードでお支払いください")
	}
	for _, d := range designations {
		body := premiumBody(t, h, tu, coach, g("race", 1))
		for k, v := range d {
			body[k] = v
		}
		rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, body)
		expectTicketsAbolished(t, rec.Code, rec.Body.String(), "チケットでの申込みは終了しました。カードでお支払いください")
	}
	var requests, payments, earnings int
	queryRowArgs(t, `SELECT (SELECT count(*) FROM review_requests WHERE requester_id=$1),
		(SELECT count(*) FROM review_payments WHERE payer_id=$1),
		(SELECT count(*) FROM coach_earnings WHERE coach_id=$2)`, []any{userID, coach}, &requests, &payments, &earnings)
	if requests != 0 || payments != 0 || earnings != 0 {
		t.Fatalf("rejected ticket applications left rows: requests=%d payments=%d earnings=%d", requests, payments, earnings)
	}

	// 英語表示では英語の固定文面になる。
	setLocale(t, userID, "en")
	body := reviewBodyFor(t, h, tu)
	body["method"] = "tickets"
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, body)
	expectTicketsAbolished(t, rec.Code, rec.Body.String(), "Ticket payments have ended. Please pay by card.")
}

func TestTicketDesignationRejectedUSD(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripeConfigWithSalesTax(t, func(cfg *config.Config) { cfg.USPurchaseEnabled = true }, syntheticUSRates{})
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	seedUSDCheckoutPrices(t, coach)
	uid, tok := demoRequester(t, h, admin)
	setTestResidence(t, uid, "US", "KY")
	setTestAdultAssessment(t, uid, "KY")
	seedUSConsents(t, uid)
	setLocale(t, uid, "en")

	for _, d := range []map[string]any{
		{"method": "tickets"},
		{"method": "card", "use_tickets": true},
		{"method": "card", "ticket_kind": "normal"},
	} {
		body := reviewBodyFor(t, h, tok)
		body["requested_coach_id"] = coach
		for k, v := range d {
			body[k] = v
		}
		rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tok, body)
		expectTicketsAbolished(t, rec.Code, rec.Body.String(), "Ticket payments have ended. Please pay by card.")
	}
	var requests int
	queryRowArgs(t, `SELECT count(*) FROM review_requests WHERE requester_id=$1`, []any{uid}, &requests)
	if requests != 0 {
		t.Fatalf("rejected USD ticket applications created %d requests", requests)
	}
}

func TestTicketConsultationDraftRejected(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	owner, _, root := answeredReviewRoom(t, h)
	c := consultationDraft(t, h, owner, "/v1/coaching/requests/"+root+"/consultations", uuid.NewString(), "次の大会ではどこを意識しますか")
	// 廃止前にチケット払いで作られた下書きを再現する。
	execSQLArgs(t, `UPDATE coaching_consultations SET funding='ticket' WHERE id=$1`, c.ID)
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/consultations/"+c.ID+"/submit", owner,
		map[string]any{"guardian_permission": true})
	expectTicketsAbolished(t, rec.Code, rec.Body.String(), "チケットでの申込みは終了しました。カードでお支払いください")
	var status string
	queryRowArgs(t, `SELECT status FROM coaching_consultations WHERE id=$1`, []any{c.ID}, &status)
	if status != "draft" {
		t.Fatalf("ticket consultation status %s, want draft", status)
	}
}

func TestDeletedTicketRoutesReturn404(t *testing.T) {
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	_, tu := demoRequester(t, h, admin)
	id := uuid.NewString()
	for _, tc := range []struct {
		method, path, tok string
	}{
		{http.MethodGet, "/v1/me/coaching/tickets", tu},
		{http.MethodPost, "/v1/coaching/tickets/checkout", tu},
		{http.MethodGet, "/v1/coaching/tickets/purchases/" + id, tu},
		{http.MethodGet, "/v1/admin/coaching/tickets", admin},
		{http.MethodPost, "/v1/admin/coaching/tickets/" + id + "/refund", admin},
		{http.MethodPost, "/v1/admin/coaching/tickets/refunds/" + id + "/manual-complete", admin},
	} {
		if rec := doJSON(t, h, tc.method, tc.path, tc.tok, nil); rec.Code != http.StatusNotFound {
			t.Fatalf("deleted route %s %s: %d %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
	// クーポン残高は新しい入口で読める。
	if rec := doJSON(t, h, http.MethodGet, "/v1/me/coaching/coupons", tu, nil); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"coupons"`) {
		t.Fatalf("coupons %d %s", rec.Code, rec.Body.String())
	}
}

func TestWithdrawNotBlockedByTicketBalance(t *testing.T) {
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	userID, tu := demoRequester(t, h, admin)
	purchaseID := uuid.New()
	execSQLArgs(t, `INSERT INTO coaching_ticket_purchases
		(id, owner_id, request_key, product_id, quantity, amount_yen, status, checkout_session_id,
		 session_expires_at, payment_intent_id, return_path, paid_at)
		VALUES ($1,$2,$3,'six',6,5000,'paid','cs_withdraw_ticket',now(),'pi_withdraw_ticket','/coaching/new',now())`,
		purchaseID, userID, uuid.New())
	execSQLArgs(t, `INSERT INTO coaching_ticket_lots
		(id, purchase_id, owner_id, quantity, available, reserved, consumed, refunded, expired, expires_at, kind)
		VALUES ($1,$1,$2,6,6,0,0,0,0,now() + interval '6 months','purchase')`, purchaseID, userID)
	withdrawExpect(t, h, tu, http.StatusOK)
}

func TestPastTicketRequestDetailAndEarningsJob(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	_, coach := onDutyCoach(t, h, admin)
	_, tu := demoRequester(t, h, admin)
	id := cardReview(t, h, tu)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coach/requests/"+id+"/start", coach, nil); rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", coach, responseBody()); rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	// 廃止前にチケットで申し込まれ返却済みの依頼を再現する。報酬は計上済みとする。
	execSQLArgs(t, `UPDATE review_requests SET use_tickets=true WHERE id=$1`, id)
	if rec := tick(t, h, "tick-secret"); rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	var earnings int
	queryRowArgs(t, `SELECT count(*) FROM coach_earnings WHERE review_request_id=$1`, []any{id}, &earnings)
	rec := doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+id, tu, nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"use_tickets":true`) ||
		strings.Contains(rec.Body.String(), `"tickets":{`) {
		t.Fatalf("past ticket request detail %d %s", rec.Code, rec.Body.String())
	}
	// もう一度 tick しても二重計上・エラーにならない。
	if rec := tick(t, h, "tick-secret"); rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	var after int
	queryRowArgs(t, `SELECT count(*) FROM coach_earnings WHERE review_request_id=$1`, []any{id}, &after)
	if after != earnings {
		t.Fatalf("earnings changed %d -> %d", earnings, after)
	}
}
