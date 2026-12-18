package httpx_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

const adminPayoutsPath = "/v1/admin/coaching/payouts"
const coachOnboardingPath = "/v1/coach/stripe/onboarding"
const currentMonthJST = `date_trunc('month', now() AT TIME ZONE 'Asia/Tokyo')`

func settlementCoach(t *testing.T, h http.Handler, status, country string) (uuid.UUID, string) {
	t.Helper()
	id, tok := demoUser(t, h, time.Date(1995, 4, 1, 0, 0, 0, 0, time.UTC))
	execSQLArgs(t, `INSERT INTO coach_profiles (profile_id,tier,events,best_record,achievements,years,status,reviewed_at,country_code)
		VALUES ($1,'coach',ARRAY['100m'],'12.00','test',4,$2,now(),$3)`, id, status, country)
	return id, tok
}

func settlementEarning(t *testing.T, coachID uuid.UUID, amount int) uuid.UUID {
	t.Helper()
	id := uuid.New()
	execSQLArgs(t, `INSERT INTO coach_earnings (id,coach_id,source,gross_yen,share_percent,amount_yen,confirmed_at)
		VALUES ($1,$2,'refund_compensation',$3,100,$3,now())`, id, coachID, amount)
	return id
}

func settlementRefund(t *testing.T, earning uuid.UUID, status string) uuid.UUID {
	t.Helper()
	id, consultation := uuid.New(), uuid.New()
	execSQLArgs(t, `UPDATE coach_earnings SET source='consultation',consultation_id=$2 WHERE id=$1`, earning, consultation)
	execSQLArgs(t, `INSERT INTO captured_payment_refunds (id,source,payment_id,payment_intent_id,amount_yen,reason,origin,status)
		VALUES ($1,'consultation',$2,$3,1000,'test','admin',$4)`, id, consultation, "pi_"+id.String(), status)
	return id
}

func deleteSettlementAccount(t *testing.T, h http.Handler, tok string) *httptest.ResponseRecorder {
	t.Helper()
	return doJSON(t, h, http.MethodDelete, "/v1/me", tok, map[string]string{"confirm": "退会する"})
}

func TestPayoutSettlementAdminVisibility(t *testing.T) {
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	withdrawn, _ := settlementCoach(t, h, "withdrawn", "US")
	ended, _ := settlementCoach(t, h, "ended", "JP")
	suspended, _ := settlementCoach(t, h, "suspended", "JP")
	empty, _ := settlementCoach(t, h, "withdrawn", "JP")
	pendingOnly, _ := settlementCoach(t, h, "withdrawn", "JP")
	failedOnly, _ := settlementCoach(t, h, "rejected", "JP")
	settlementEarning(t, withdrawn, 1200)
	held := settlementEarning(t, withdrawn, 300)
	settlementRefund(t, held, "pending")
	settlementEarning(t, ended, 700)
	settlementEarning(t, suspended, 500)
	execSQLArgs(t, `INSERT INTO coach_payouts (id,coach_id,month,amount_yen,status) VALUES
		(gen_random_uuid(),$1,CURRENT_DATE,100,'pending'),(gen_random_uuid(),$2,CURRENT_DATE,100,'failed')`, pendingOnly, failedOnly)
	type row struct {
		ID         uuid.UUID `json:"profile_id"`
		Status     string    `json:"status"`
		Country    string    `json:"country_code"`
		Unpaid     int       `json:"unpaid_yen"`
		Settleable *int      `json:"settleable_yen"`
	}
	load := func() []row {
		rec := doJSON(t, h, http.MethodGet, adminPayoutsPath, admin, nil)
		var out struct{ Coaches []row }
		if err := json.Unmarshal(rec.Body.Bytes(), &out); rec.Code != http.StatusOK || err != nil {
			t.Fatalf("admin payouts %d %s (%v)", rec.Code, rec.Body.String(), err)
		}
		return out.Coaches
	}
	byID := make(map[uuid.UUID]row)
	for _, coach := range load() {
		byID[coach.ID] = coach
	}
	for _, want := range []struct {
		id                 uuid.UUID
		status, country    string
		unpaid, settleable int
	}{
		{withdrawn, "withdrawn", "US", 1500, 1200},
		{ended, "ended", "JP", 700, 700},
		{suspended, "suspended", "JP", 500, 500},
		{pendingOnly, "withdrawn", "JP", 0, 0},
		{failedOnly, "rejected", "JP", 0, 0},
	} {
		got := byID[want.id]
		if got.Status != want.status || got.Country != want.country || got.Unpaid != want.unpaid || got.Settleable == nil || *got.Settleable != want.settleable {
			t.Fatalf("coach %s: got %+v, want %+v", want.id, got, want)
		}
	}
	if _, found := byID[empty]; found {
		t.Fatal("withdrawn coach with no balance or open payout was listed")
	}
	execSQLArgs(t, `WITH added AS (
		INSERT INTO profiles (id) SELECT gen_random_uuid() FROM generate_series(1,205) RETURNING id
	) INSERT INTO coach_profiles (profile_id,tier,events,best_record,achievements,years,status,reviewed_at)
	  SELECT id,'coach',ARRAY['100m'],'12.00','test',4,'approved',now()-interval '1 day' FROM added`)
	got := load()
	if len(got) != 200 || got[0].ID != withdrawn || got[1].ID != ended || got[2].ID != suspended {
		t.Fatalf("unpaid-first order or cap changed: count=%d", len(got))
	}
	again := load()
	for i, coach := range got {
		if again[i].ID != coach.ID {
			t.Fatalf("order changed at index %d", i)
		}
	}
}

func TestPayoutSettlementCoachEarnings(t *testing.T) {
	h, stripe := setupStripe(t)
	id, tok := settlementCoach(t, h, "withdrawn", "JP")
	account := "acct_" + id.String()
	execSQLArgs(t, `UPDATE coach_profiles SET stripe_account_id=$2 WHERE profile_id=$1`, id, account)
	stripe.enable(account)
	settlementEarning(t, id, 800)
	execSQLArgs(t, `INSERT INTO coach_payouts (id,coach_id,month,amount_yen,status,stripe_transfer_id,paid_at)
		VALUES (gen_random_uuid(),$1,CURRENT_DATE,100,'paid','tr_settlement',now())`, id)
	got := coachEarnings(t, h, tok)
	if got.Status != "withdrawn" || !got.OnboardingAllowed || !got.PayoutsEnabled || got.UnpaidYen != 800 || len(got.Payouts) != 1 || got.Payouts[0].AmountYen != 100 {
		t.Fatalf("withdrawn earnings %+v", got)
	}
	_, other := demoUser(t, h, time.Date(1995, 4, 1, 0, 0, 0, 0, time.UTC))
	if rec := doJSON(t, h, http.MethodGet, "/v1/coach/me/earnings", other, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("no coach profile %d %s", rec.Code, rec.Body)
	}
}

func TestPayoutSettlementOnboardingEligibility(t *testing.T) {
	h, _ := setupStripe(t)
	for _, tc := range []struct {
		name, status, country, reason string
		code                          int
		wantsButton                   bool
	}{
		{"withdrawn", "withdrawn", "JP", "earning", 200, true},
		{"ended", "ended", "JP", "earning", 200, true},
		{"suspended", "suspended", "JP", "earning", 200, true},
		{"open payout only", "withdrawn", "JP", "payout", 200, true},
		{"existing account only", "withdrawn", "JP", "linked", 200, true},
		{"empty", "withdrawn", "JP", "", 403, false},
		{"pending", "pending", "JP", "earning", 403, false},
		{"rejected", "rejected", "JP", "linked", 403, false},
		{"overseas unlinked", "withdrawn", "US", "earning", 409, false},
		{"overseas linked", "withdrawn", "GB", "linked", 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id, tok := settlementCoach(t, h, tc.status, tc.country)
			switch tc.reason {
			case "earning":
				settlementEarning(t, id, 100)
			case "payout":
				execSQLArgs(t, `INSERT INTO coach_payouts (id,coach_id,month,amount_yen,status)
					VALUES (gen_random_uuid(),$1,CURRENT_DATE,100,'failed')`, id)
			case "linked":
				execSQLArgs(t, `UPDATE coach_profiles SET stripe_account_id=$2 WHERE profile_id=$1`, id, "acct_"+id.String())
			}
			if got := coachEarnings(t, h, tok).OnboardingAllowed; got != tc.wantsButton {
				t.Fatalf("onboarding_allowed=%t want %t", got, tc.wantsButton)
			}
			rec := doJSON(t, h, http.MethodPost, coachOnboardingPath, tok, nil)
			if rec.Code != tc.code || tc.code == 200 && !strings.Contains(rec.Body.String(), "https://") ||
				tc.code == 409 && !strings.Contains(rec.Body.String(), "海外コーチの報酬は運営が Wise で送金するため、Stripe の口座登録は不要です") {
				t.Fatalf("onboarding %d %s", rec.Code, rec.Body)
			}
			if tc.code == 409 {
				var account *string
				queryRowArgs(t, `SELECT stripe_account_id FROM coach_profiles WHERE profile_id=$1`, []any{id}, &account)
				if account != nil {
					t.Fatalf("Stripe account unexpectedly created: %s", *account)
				}
			}
		})
	}
}

func TestPayoutSettlementWiseRecording(t *testing.T) {
	h, stripe := setupStripe(t)
	admin := adminToken(t, h)
	for _, tc := range []struct {
		status string
		hold   bool
	}{
		{"withdrawn", true},
		{"ended", false},
		{"suspended", false},
	} {
		t.Run(tc.status, func(t *testing.T) {
			coachID, tok := settlementCoach(t, h, tc.status, "GB")
			readyWiseSettlement(t, coachID)
			old := settlementEarning(t, coachID, 200)
			execSQLArgs(t, `UPDATE coach_earnings SET confirmed_at=`+lastMonthJST+`,created_at=now()-interval '1 day' WHERE id=$1`, old)
			current := settlementEarning(t, coachID, 1000)
			excluded := settlementEarning(t, coachID, 500)
			refund := settlementRefund(t, excluded, "succeeded")
			execSQLArgs(t, `INSERT INTO captured_refund_earnings (earning_id,refund_id,excluded) VALUES ($1,$2,true)`, excluded, refund)
			execSQLArgs(t, `INSERT INTO coach_refund_adjustments (id,refund_id,earning_id,coach_id,amount_yen,applied_yen)
				VALUES (gen_random_uuid(),$1,$2,$3,300,200)`, refund, excluded, coachID)
			execSQLArgs(t, `INSERT INTO coach_refund_applications (id,adjustment_id,earning_id,amount_yen)
				SELECT gen_random_uuid(),id,$2,200 FROM coach_refund_adjustments WHERE refund_id=$1`, refund, old)
			var held uuid.UUID
			if tc.hold {
				held = settlementEarning(t, coachID, 400)
				settlementRefund(t, held, "pending")
			}
			rec := doJSON(t, h, http.MethodGet, adminPayoutsPath, admin, nil)
			if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"settleable_yen":900`) {
				t.Fatalf("balance after projected offsets %d %s", rec.Code, rec.Body)
			}
			body := map[string]any{"coach_id": coachID, "expected_unpaid_yen": 1000, "external_reference": "wise-test"}
			if rec := doJSON(t, h, http.MethodPost, adminPayoutsPath+"/manual", admin, body); rec.Code != 409 {
				t.Fatalf("stale balance %d %s", rec.Code, rec.Body)
			}
			var applied int
			queryRowArgs(t, `SELECT applied_yen FROM coach_refund_adjustments WHERE refund_id=$1`, []any{refund}, &applied)
			if applied != 200 {
				t.Fatalf("conflict did not roll back offset: applied=%d", applied)
			}
			body["expected_unpaid_yen"] = 900
			rec = doJSON(t, h, http.MethodPost, adminPayoutsPath+"/manual", admin, body)
			if rec.Code != 201 {
				t.Fatalf("record Wise %d %s", rec.Code, rec.Body)
			}
			var payout struct{ ID uuid.UUID }
			if err := json.Unmarshal(rec.Body.Bytes(), &payout); err != nil || payout.ID == uuid.Nil {
				t.Fatalf("payout response %s (%v)", rec.Body, err)
			}
			var valid bool
			queryRowArgs(t, `SELECT method='wise' AND status='paid' AND month=(`+currentMonthJST+`)::date
				AND paid_at IS NOT NULL AND stripe_transfer_id IS NULL AND external_reference='wise-test' AND amount_yen=900
				FROM coach_payouts WHERE id=$1`, []any{payout.ID}, &valid)
			if !valid {
				t.Fatal("invalid Wise payout record")
			}
			var count int
			queryRowArgs(t, `SELECT count(*) FROM coach_earnings WHERE id IN ($1,$2) AND payout_id=$3`, []any{old, current, payout.ID}, &count)
			if count != 2 {
				t.Fatalf("earning links=%d", count)
			}
			queryRowArgs(t, `SELECT count(*) FROM coach_refund_applications WHERE payout_id=$1`, []any{payout.ID}, &count)
			if count != 2 {
				t.Fatalf("refund application links=%d", count)
			}
			queryRowArgs(t, `SELECT count(*) FROM admin_actions WHERE target_id=$1 AND source='handler'
				AND action='record_wise_coach_payout' AND after_state->>'amount_yen'='900' AND after_state->>'method'='wise'`, []any{coachID.String()}, &count)
			if count != 1 {
				t.Fatalf("audit rows=%d", count)
			}
			queryRowArgs(t, `SELECT count(*) FROM coach_earnings WHERE id IN ($1,$2) AND payout_id IS NOT NULL`, []any{excluded, held}, &count)
			if count != 0 {
				t.Fatalf("excluded or held earnings were attached: %d", count)
			}
			wantUnpaid, wantDelete := 0, http.StatusOK
			if tc.hold {
				wantUnpaid, wantDelete = 400, http.StatusConflict
			}
			if out := coachEarnings(t, h, tok); out.UnpaidYen != wantUnpaid {
				t.Fatalf("unpaid=%d want %d", out.UnpaidYen, wantUnpaid)
			}
			if rec := doJSON(t, h, http.MethodPost, adminPayoutsPath+"/manual", admin, body); rec.Code != 409 {
				t.Fatalf("duplicate %d %s", rec.Code, rec.Body)
			}
			if rec := deleteSettlementAccount(t, h, tok); rec.Code != wantDelete || tc.hold && !strings.Contains(rec.Body.String(), "coach_earnings_unpaid") {
				t.Fatalf("delete after Wise record %d %s", rec.Code, rec.Body)
			}
		})
	}
	if got := stripe.transferList(); len(got) != 0 {
		t.Fatalf("manual recording triggered unexpected transfers: %v", got)
	}
}

func TestPayoutSettlementWiseValidation(t *testing.T) {
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	jp, _ := settlementCoach(t, h, "withdrawn", "JP")
	overseas, owner := settlementCoach(t, h, "withdrawn", "US")
	empty, _ := settlementCoach(t, h, "withdrawn", "GB")
	settlementEarning(t, jp, 500)
	settlementEarning(t, overseas, 500)
	for _, tc := range []struct {
		coach        uuid.UUID
		tok          string
		amount, code int
		ref          string
	}{
		{overseas, owner, 500, 403, "wise-ref"},
		{jp, admin, 500, 409, "wise-ref"},
		{overseas, admin, 499, 409, "wise-ref"},
		{empty, admin, 1, 409, "wise-ref"},
		{overseas, admin, 0, 400, "wise-ref"},
		{overseas, admin, 500, 400, strings.Repeat("参", 201)},
		// 送金番号は必須（穴調査 4-7）。空・空白だけは受け付けない。
		{overseas, admin, 500, 400, ""},
		{overseas, admin, 500, 400, "   "},
	} {
		body := map[string]any{"coach_id": tc.coach, "expected_unpaid_yen": tc.amount, "external_reference": tc.ref}
		if rec := doJSON(t, h, http.MethodPost, adminPayoutsPath+"/manual", tc.tok, body); rec.Code != tc.code {
			t.Fatalf("expected %d, received %d %s", tc.code, rec.Code, rec.Body)
		}
	}
	if n := scalar(t, `SELECT count(*) FROM coach_payouts WHERE method='wise'`); n != 0 {
		t.Fatalf("unexpected payout records: %d", n)
	}
	if n := scalar(t, `SELECT count(*) FROM coach_earnings WHERE payout_id IS NOT NULL`); n != 0 {
		t.Fatalf("unexpected earning links: %d", n)
	}
}

func TestPayoutSettlementWiseDoesNotInterfereWithStripe(t *testing.T) {
	h, stripe := setupStripe(t)
	admin := adminToken(t, h)
	id, _ := settlementCoach(t, h, "withdrawn", "US")
	readyWiseSettlement(t, id)
	execSQLArgs(t, `UPDATE coach_profiles SET stripe_account_id=$2,payouts_enabled=true WHERE profile_id=$1`, id, "acct_"+id.String())
	settlementEarning(t, id, 100)
	if rec := doJSON(t, h, http.MethodPost, adminPayoutsPath+"/manual", admin, map[string]any{"coach_id": id, "expected_unpaid_yen": 100, "external_reference": "wise-ref-1"}); rec.Code != 201 {
		t.Fatalf("record Wise %d %s", rec.Code, rec.Body)
	}
	execSQLArgs(t, `UPDATE coach_payouts SET month=(`+currentMonthJST+`-interval '1 month')::date WHERE coach_id=$1`, id)
	run := func(expected string) {
		t.Helper()
		if rec := doJSON(t, h, http.MethodPost, adminPayoutsPath+"/run", admin, nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), expected) {
			t.Fatalf("run %d %s", rec.Code, rec.Body)
		}
	}
	run(`"created":0,"paid":0,"failed":0`)
	if got := stripe.transferList(); len(got) != 0 {
		t.Fatalf("Wise payout was resent: %v", got)
	}
	addPreviousEarning := func(amount int) {
		t.Helper()
		earning := settlementEarning(t, id, amount)
		execSQLArgs(t, `UPDATE coach_earnings SET confirmed_at=`+lastMonthJST+` WHERE id=$1`, earning)
	}
	addPreviousEarning(200)
	stripe.failNextTransfers(1)
	run(`"created":1,"paid":0,"failed":1`)
	addPreviousEarning(300)
	run(`"created":1,"paid":1,"failed":0`)
	if got := stripe.transferList(); len(got) != 1 || got[0].Get("amount") != "500" {
		t.Fatalf("Stripe monthly upsert transfers: %v", got)
	}
	var wise, stripeRows int
	queryRowArgs(t, `SELECT count(*) FILTER (WHERE method='wise' AND amount_yen=100 AND status='paid'),
		count(*) FILTER (WHERE method='stripe' AND amount_yen=500 AND status='paid') FROM coach_payouts WHERE coach_id=$1`,
		[]any{id}, &wise, &stripeRows)
	if wise != 1 || stripeRows != 1 {
		t.Fatalf("payout rows Wise=%d Stripe=%d", wise, stripeRows)
	}
}

func TestPayoutSettlementWithdrawalMessages(t *testing.T) {
	h, _ := setupStripe(t)
	for _, tc := range []struct {
		name, status, country, message string
		linked                         bool
	}{
		{"approved", "approved", "JP", "まだ送金していないコーチの報酬があります。コーチとして活動中なら先に「コーチをやめる」を手続きしてください。残りの報酬は最低額に届かなくても次の月次の送金でお送りします。送金が済んでから退会してください", false},
		{"withdrawn linked", "withdrawn", "JP", "まだ送金していないコーチの報酬があります。コーチの手続きは終わっているので、残りの報酬は最低額に届かなくても次の月次の送金でお送りします。送金が済んでから退会してください", true},
		{"withdrawn unlinked", "withdrawn", "JP", "まだ送金していないコーチの報酬がありますが、受け取り口座の登録が済んでいません。報酬・口座の画面から受け取り口座を登録してください。登録が済めば、残りの報酬は最低額に届かなくても次の月次の送金でお送りします。送金が済んでから退会してください", false},
		{"withdrawn overseas", "withdrawn", "US", "まだ送金していないコーチの報酬があります。残りの報酬は運営が Wise で送金します。送金が済んでから退会してください。期限を過ぎても届かない場合はお問い合わせください", false},
		{"suspended domestic", "suspended", "JP", "まだ送金していないコーチの報酬があります。コーチの活動を停止しているあいだは送金と退会ができません。詳しくはお問い合わせください", true},
		{"suspended overseas", "suspended", "GB", "まだ送金していないコーチの報酬があります。コーチの活動を停止していますが、成立済みの依頼の報酬は運営が Wise で送金します。送金が済んでから退会してください。期限を過ぎても届かない場合はお問い合わせください", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id, tok := settlementCoach(t, h, tc.status, tc.country)
			if tc.linked {
				execSQLArgs(t, `UPDATE coach_profiles SET stripe_account_id=$2,payouts_enabled=true WHERE profile_id=$1`, id, "acct_"+id.String())
			}
			settlementEarning(t, id, 500)
			rec := deleteSettlementAccount(t, h, tok)
			var got struct {
				Error struct{ Code, Message string }
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &got); rec.Code != 409 || err != nil ||
				got.Error.Code != "coach_earnings_unpaid" || got.Error.Message != tc.message {
				t.Fatalf("withdrawal response %d %s (%v)", rec.Code, rec.Body, err)
			}
		})
	}
}

func TestPayoutSettlementAfterLateDomesticEarning(t *testing.T) {
	h, stripe := setupStripe(t)
	admin := adminToken(t, h)
	coach, tok := settlementCoach(t, h, "approved", "JP")
	if rec := doJSON(t, h, http.MethodPost, coachWithdrawPath, tok, withdrawCoachBody()); rec.Code != 200 {
		t.Fatalf("leave coaching %d %s", rec.Code, rec.Body)
	}
	late := settlementEarning(t, coach, 450)
	execSQLArgs(t, `UPDATE coach_earnings SET confirmed_at=`+lastMonthJST+` WHERE id=$1`, late)
	if rec := deleteSettlementAccount(t, h, tok); rec.Code != 409 {
		t.Fatalf("delete before payout %d %s", rec.Code, rec.Body)
	}
	if rec := doJSON(t, h, http.MethodPost, coachOnboardingPath, tok, nil); rec.Code != 200 {
		t.Fatalf("onboarding %d %s", rec.Code, rec.Body)
	}
	stripe.enable("acct_" + coach.String())
	if out := coachEarnings(t, h, tok); !out.PayoutsEnabled || out.NextPayoutYen == nil || *out.NextPayoutYen != 450 {
		t.Fatalf("late earnings preview %+v", out)
	}
	// 国内の停止中報酬は留保されたまま。
	suspended, _ := settlementCoach(t, h, "suspended", "JP")
	execSQLArgs(t, `UPDATE coach_profiles SET stripe_account_id=$2,payouts_enabled=true WHERE profile_id=$1`, suspended, "acct_"+suspended.String())
	held := settlementEarning(t, suspended, 900)
	execSQLArgs(t, `UPDATE coach_earnings SET confirmed_at=`+lastMonthJST+` WHERE id=$1`, held)
	if rec := doJSON(t, h, http.MethodPost, adminPayoutsPath+"/run", admin, nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"created":1,"paid":1,"failed":0`) {
		t.Fatalf("payout after onboarding %d %s", rec.Code, rec.Body)
	}
	if got := stripe.transferList(); len(got) != 1 || got[0].Get("amount") != "450" {
		t.Fatalf("unexpected transfers: %v", got)
	}
	if rec := deleteSettlementAccount(t, h, tok); rec.Code != 200 {
		t.Fatalf("delete after late payout %d %s", rec.Code, rec.Body)
	}
}

func readyWiseSettlement(t *testing.T, id uuid.UUID) {
	t.Helper()
	execSQLArgs(t, `INSERT INTO coach_matrix_records(coach_id,work_country,work_state,work_city,tax_status) VALUES ($1,'US','FL','Orlando','us_person')`, id)
	execSQLArgs(t, `UPDATE coach_profiles SET wise_identity_verified_at=now() WHERE profile_id=$1`, id)
}

func TestWisePayoutBlockers(t *testing.T) {
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	id, _ := settlementCoach(t, h, "ended", "GB")
	settlementEarning(t, id, 100)
	body := map[string]any{"coach_id": id, "expected_unpaid_yen": 100, "external_reference": "wise-ref-2"}
	check := func(reason string) {
		t.Helper()
		list := doJSON(t, h, http.MethodGet, adminPayoutsPath, admin, nil)
		if list.Code != 200 || !strings.Contains(list.Body.String(), reason) {
			t.Fatalf("list missing %s status %d", reason, list.Code)
		}
		rec := doJSON(t, h, http.MethodPost, adminPayoutsPath+"/manual", admin, body)
		if rec.Code != 409 || !strings.Contains(rec.Body.String(), "payout_confirmation_required") || !strings.Contains(rec.Body.String(), reason) {
			t.Fatalf("expected %s got %d %s", reason, rec.Code, rec.Body)
		}
		if scalar(t, `SELECT count(*) FROM coach_payouts WHERE method='wise'`) != 0 {
			t.Fatal("unexpected payment")
		}
	}
	check("coach_matrix_missing")
	execSQLArgs(t, `INSERT INTO coach_matrix_records(coach_id) VALUES ($1)`, id)
	check("work_location_unconfirmed")
	check("tax_status_unconfirmed")
	execSQLArgs(t, `UPDATE coach_matrix_records SET work_country='US',work_state='FL',work_city='Orlando',tax_status='foreign' WHERE coach_id=$1`, id)
	check("withholding_setup_incomplete")
	execSQLArgs(t, `UPDATE coach_matrix_records SET tax_status='us_person' WHERE coach_id=$1`, id)
	check("wise_identity_unverified")
}
