package httpx_test

import (
	"encoding/json"
	"net/http"
	"testing"
)

// 本体 #2000：申込みを作った後に指名コーチが受付を止めた（国内コーチの報酬口座が無効になった）ら、
// 支払い画面の作成・開き直しは 409 で止まり、決済完了が届いても割り当てずに仮押さえを取り消す。

func reopenReviewCheckout(t *testing.T, h http.Handler, tok, id string) (int, string) {
	t.Helper()
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/checkout", tok, map[string]any{"method": "card", "guardian_permission": true})
	var out struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out.Error.Code
}

func TestReviewCheckoutStopsWhenCoachStopsAccepting(t *testing.T) {
	for _, tc := range []struct {
		name, stop, resume string
	}{
		{"受付停止", `UPDATE coach_profiles SET on_duty=false WHERE profile_id=$1`, `UPDATE coach_profiles SET on_duty=true WHERE profile_id=$1`},
		{"国内コーチの口座無効", `UPDATE coach_profiles SET payouts_enabled=false WHERE profile_id=$1`, `UPDATE coach_profiles SET payouts_enabled=true WHERE profile_id=$1`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeCoachingCloudinary(t)
			h, f := setupCoachChoice(t)
			admin := adminToken(t, h)
			coach, _ := onDutyCoach(t, h, admin)
			execSQLArgs(t, `UPDATE coach_profiles SET payouts_enabled=true, country_code='JP' WHERE profile_id=$1`, coach)
			_, tu := demoRequester(t, h, admin)

			// スタンダード：作成後に止めると、開き直しは 409 で Checkout を作らない。
			id := chosenReview(t, h, tu, coach.String(), "card")
			execSQLArgs(t, `DELETE FROM review_payments WHERE request_id=$1`, id) // 再利用できる画面が無い状態で開き直す
			execSQLArgs(t, tc.stop, coach)
			before := sessionCount(f)
			if code, errCode := reopenReviewCheckout(t, h, tu, id); code != http.StatusConflict || errCode != "coach_not_accepting" {
				t.Fatalf("standard reopen %d %s", code, errCode)
			}
			if sessionCount(f) != before {
				t.Fatal("checkout session created for a coach who stopped accepting")
			}
			// 再利用できる支払い画面が残っていても返さない。
			execSQLArgs(t, tc.resume, coach)
			if code, _ := reopenReviewCheckout(t, h, tu, id); code != http.StatusOK {
				t.Fatalf("reopen after resume %d", code)
			}
			execSQLArgs(t, tc.stop, coach)
			if code, errCode := reopenReviewCheckout(t, h, tu, id); code != http.StatusConflict || errCode != "coach_not_accepting" {
				t.Fatalf("reusable reopen %d %s", code, errCode)
			}

			// プレミアム：同じく開き直しは 409。
			execSQLArgs(t, tc.resume, coach)
			setPremiumPrice(t, coach, 8000)
			rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, premiumBody(t, h, tu, coach, g("race", 1)))
			if rec.Code != http.StatusCreated {
				t.Fatalf("premium create %d %s", rec.Code, rec.Body.String())
			}
			premium := decodePremium(t, rec.Body.Bytes())
			execSQLArgs(t, `DELETE FROM review_payments WHERE request_id=$1`, premium.ID)
			execSQLArgs(t, tc.stop, coach)
			before = sessionCount(f)
			if code, errCode := reopenReviewCheckout(t, h, tu, premium.ID); code != http.StatusConflict || errCode != "coach_not_accepting" {
				t.Fatalf("premium reopen %d %s", code, errCode)
			}
			if sessionCount(f) != before {
				t.Fatal("premium checkout session created for a coach who stopped accepting")
			}
		})
	}
}

func TestReviewPaymentNotAssignedWhenCoachStoppedAccepting(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, f := setupCoachChoice(t)
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	_, tu := demoRequester(t, h, admin)

	id := chosenReview(t, h, tu, coach.String(), "card")
	// 支払い画面を作った後に受付を止め、そのあと決済（仮押さえ）が完了する。
	execSQLArgs(t, `UPDATE coach_profiles SET on_duty=false WHERE profile_id=$1`, coach)
	payChosenReview(t, h, id, "card")

	if got := coachRequests(t, h, tc).Reviewing; len(got) != 0 {
		t.Fatalf("assigned to a coach who stopped accepting: %+v", got)
	}
	var status, payStatus string
	queryRowArgs(t, `SELECT r.status, p.status FROM review_requests r JOIN review_payments p ON p.request_id=r.id WHERE r.id=$1`, []any{id}, &status, &payStatus)
	if status != "awaiting_payment" || payStatus != "canceled" {
		t.Fatalf("request %s payment %s", status, payStatus)
	}
	if _, canceled := f.calls(); len(canceled) != 1 || canceled[0] != "pi_card_"+id {
		t.Fatalf("canceled %v", canceled)
	}
	if n := titledNotices(t, h, tu, "スタンダードの仮押さえの取り消しが完了しました"); n != 1 {
		t.Fatalf("cancel notices %d", n)
	}
}

// 受付中のコーチなら、従来どおり開き直せて、決済完了で割り当てられる。
func TestReviewCheckoutAcceptingCoachUnchanged(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupCoachChoice(t)
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	_, tu := demoRequester(t, h, admin)
	id := chosenReview(t, h, tu, coach.String(), "card")
	if code, _ := reopenReviewCheckout(t, h, tu, id); code != http.StatusOK {
		t.Fatalf("reopen %d", code)
	}
	payChosenReview(t, h, id, "card")
	if got := coachRequests(t, h, tc).Reviewing; len(got) != 1 || got[0].ID != id {
		t.Fatalf("not assigned: %+v", got)
	}
}
