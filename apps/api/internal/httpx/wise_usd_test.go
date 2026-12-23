package httpx_test

import (
	"github.com/google/uuid"
	"net/http"
	"strings"
	"testing"
)

func TestWiseUSD(t *testing.T) {
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	coach, tok := settlementCoach(t, h, "withdrawn", "US")
	path := "/v1/admin/coaching/remittances/wise"
	rec := doJSON(t, h, http.MethodPut, "/v1/admin/coaching/coaches/"+coach.String()+"/tax-record", admin, map[string]any{
		"work_country": "US", "work_state": "FL", "work_city": "Orlando", "tax_status": "us_person", "identity_verified_at": "2026-12-01T00:00:00Z", "confirmed_at": "2026-12-01T00:00:00Z"})
	if rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body)
	}
	execSQLArgs(t, `INSERT INTO coach_matrix_records(coach_id,work_country,work_state,work_city,tax_status,withholding_setup_done) VALUES($1,'US','FL','Orlando','us_person',true)`, coach)
	first := usdReward(t, coach, "USD", "partially_cancelled", 1000, 100, nil)
	second := usdReward(t, coach, "USD", "accrued", 100, 0, nil)
	ref := uuid.NewString()
	if rec := doJSON(t, h, http.MethodGet, path, admin, nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), first.String()) {
		t.Fatal(rec.Code)
	}
	send := func(token string, want int, amount int, reference string, rem *uuid.UUID, ids ...uuid.UUID) {
		t.Helper()
		rec := doJSON(t, h, http.MethodPost, path, token, map[string]any{"coach_id": coach, "reward_ids": ids, "amount_minor": amount, "external_reference": reference, "remittance_id": rem})
		if rec.Code != want {
			t.Fatalf("expected %d got %d %s", want, rec.Code, rec.Body)
		}
	}
	send(tok, 403, 1000, ref, nil, first, second)
	send(admin, 400, 1000, " ", nil, first, second)
	send(admin, 409, 1100, ref, nil, first, second)
	send(admin, 409, 1800, ref, nil, first, first)
	for _, bad := range []uuid.UUID{
		usdReward(t, coach, "USD", "cancelled", 100, 100, nil),
		usdReward(t, coach, "USD", "accrued", 0, 0, nil),
		usdReward(t, uuid.New(), "USD", "accrued", 100, 0, nil),
		usdReward(t, coach, "JPY", "accrued", 100, 0, nil),
		usdReward(t, coach, "USD", "paid", 100, 0, nil),
	} {
		send(admin, 409, 1000, ref, nil, first, bad)
	}
	assertWithdrawBlocked(t, h, coach, tok, usdUnpaidOverseasMessage)
	send(admin, 200, 1000, ref, nil, first, second)
	send(admin, 409, 1000, ref, nil, first, second)
	for _, status := range []string{"pending", "failed"} {
		rem := usdRemittance(t, coach, status)
		id := usdReward(t, coach, "USD", "accrued", 1000, 0, &rem)
		send(admin, 409, 1000, ref, &rem, id)
		send(admin, 200, 1000, uuid.NewString(), &rem, id)
	}
	if rec := deleteSettlementAccount(t, h, tok); rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body)
	}
	if scalar(t, `SELECT count(*) FROM coach_remittances WHERE coach_id=$1 AND status='sent' AND external_reference IS NOT NULL AND recorded_by IS NOT NULL AND sent_at IS NOT NULL AND amount_minor=1000 AND currency='USD'`, coach) != 3 {
		t.Fatal("remittance history")
	}
	if scalar(t, `SELECT count(*) FROM coach_reward_records r JOIN coach_remittances m ON m.id=r.remittance_id WHERE r.status='paid' AND m.external_reference=$1`, ref) != 2 {
		t.Fatal("paid history")
	}
}
