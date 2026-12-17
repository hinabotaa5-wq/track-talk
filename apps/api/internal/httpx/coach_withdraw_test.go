package httpx_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/cloudinary"
)

const coachWithdrawPath = "/v1/coach/me/withdraw"

func withdrawCoachBody() map[string]any {
	return map[string]any{"confirm": "コーチをやめる"}
}

// コーチだけをやめても、アカウントは残る。コーチ一覧から外れ、もう一度応募すれば審査からやり直す。
func TestCoachWithdrawKeepsAccount(t *testing.T) {
	_, deleted := retentionCloud(t)
	h := setup(t)
	tadmin := adminToken(t, h)
	id, tc := onDutyCoach(t, h, tadmin)
	pics := setWithdrawPhotos(t, id)

	if rec := doJSON(t, h, http.MethodPost, coachWithdrawPath, tc, map[string]any{"confirm": "退会する"}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("wrong confirm %d %s", rec.Code, rec.Body.String())
	}
	rec := doJSON(t, h, http.MethodPost, coachWithdrawPath, tc, withdrawCoachBody())
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"withdrawn"`) {
		t.Fatalf("withdraw %d %s", rec.Code, rec.Body.String())
	}
	gotPhotos := map[string]bool{}
	for _, id := range deleted() {
		gotPhotos[id] = true
	}
	for _, pic := range pics {
		if !gotPhotos[pic] {
			t.Fatal("missing photo deletion")
		}
	}
	var onDuty bool
	var photo *string
	queryRowArgs(t, `SELECT on_duty, photo_public_id FROM coach_profiles WHERE profile_id = $1`, []any{id}, &onDuty, &photo)
	if onDuty || photo != nil {
		t.Fatalf("after withdraw on_duty=%v photo=%v", onDuty, photo)
	}
	if body := doJSON(t, h, http.MethodGet, "/v1/coaches", "", nil).Body.String(); strings.Contains(body, id.String()) {
		t.Fatalf("withdrawn coach still listed %s", body)
	}
	// アカウントは残り、ふつうに使える。
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tc, nil); rec.Code != http.StatusOK {
		t.Fatalf("me after withdraw %d", rec.Code)
	}
	// コーチの機能は使えなくなる。
	if rec := doJSON(t, h, http.MethodPatch, "/v1/coach/me", tc, map[string]any{"on_duty": true}); rec.Code == http.StatusOK {
		t.Fatalf("withdrawn coach turned on duty %s", rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, coachWithdrawPath, tc, withdrawCoachBody()); rec.Code != http.StatusConflict {
		t.Fatalf("withdraw twice %d %s", rec.Code, rec.Body.String())
	}
	// もう一度応募すると、審査待ちに戻る。
	rec = applyCoach(t, h, tc, coachApplicationBody())
	var me coachMeView
	_ = json.Unmarshal(rec.Body.Bytes(), &me)
	if rec.Code != http.StatusOK || me.Application == nil || me.Application.Status != "pending" || me.Application.ReviewedAt != nil {
		t.Fatalf("reapply %d %s", rec.Code, rec.Body.String())
	}
	var clear bool
	queryRowArgs(t, `SELECT proof_image_public_id IS NULL AND cardinality(profile_photo_public_ids)=0 FROM coach_profiles WHERE profile_id=$1`, []any{id}, &clear)
	if !clear {
		t.Fatal("photos retained after reapplication")
	}
}

// 審査待ちの応募も取り下げられる。応募していなければ何もしない。
func TestCoachWithdrawPendingApplication(t *testing.T) {
	h := setup(t)
	_, tu := demoUser(t, h, time.Date(1995, 4, 1, 0, 0, 0, 0, time.UTC))
	if rec := doJSON(t, h, http.MethodPost, coachWithdrawPath, tu, withdrawCoachBody()); rec.Code != http.StatusConflict {
		t.Fatalf("no application %d %s", rec.Code, rec.Body.String())
	}
	if rec := applyCoach(t, h, tu, coachApplicationBody()); rec.Code != http.StatusOK {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, coachWithdrawPath, tu, withdrawCoachBody()); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"withdrawn"`) {
		t.Fatalf("withdraw pending %d %s", rec.Code, rec.Body.String())
	}
}

// 進行中のパーソナル指導があるあいだは、コーチをやめられない。
func TestCoachWithdrawBlockedByOpenContract(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	tc, _, _ := activeContract(t, h)
	rec := doJSON(t, h, http.MethodPost, coachWithdrawPath, tc, withdrawCoachBody())
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "coaching_in_progress") {
		t.Fatalf("withdraw with contract %d %s", rec.Code, rec.Body.String())
	}
	if body := doJSON(t, h, http.MethodGet, "/v1/coach/me", tc, nil).Body.String(); !strings.Contains(body, `"status":"approved"`) {
		t.Fatalf("status changed %s", body)
	}
}

// 添削を引き受けたあとは、返却するまでコーチをやめられない。
func TestCoachWithdrawBlockedByReviewing(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	tadmin := adminToken(t, h)
	_, tc := onDutyCoach(t, h, tadmin)
	_, tu := demoRequester(t, h, tadmin)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, reviewBodyFor(t, h, tu)); rec.Code != http.StatusCreated {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	offers := coachRequests(t, h, tc).Reviewing
	if len(offers) != 1 {
		t.Fatalf("offers %+v", offers)
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coach/requests/"+offers[0].ID+"/start", tc, nil); rec.Code != http.StatusOK {
		t.Fatalf("accept %d %s", rec.Code, rec.Body.String())
	}
	rec := doJSON(t, h, http.MethodPost, coachWithdrawPath, tc, withdrawCoachBody())
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "review_in_progress") {
		t.Fatalf("withdraw while reviewing %d %s", rec.Code, rec.Body.String())
	}
}

// 未送金の報酬があるのに受け取り口座がなければ、先に口座を登録してもらう。
func TestCoachWithdrawNeedsPayoutAccountForUnpaidEarnings(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	tadmin := adminToken(t, h)
	id, tc := onDutyCoach(t, h, tadmin)
	execSQLArgs(t, `UPDATE coach_profiles SET payouts_enabled = false, stripe_account_id = NULL WHERE profile_id = $1`, id)
	execSQLArgs(t, `INSERT INTO coach_earnings (id, coach_id, source, gross_yen, share_percent, amount_yen, confirmed_at) VALUES (gen_random_uuid(), $1, 'review', 1000, 70, 700, now())`, id)
	rec := doJSON(t, h, http.MethodPost, coachWithdrawPath, tc, withdrawCoachBody())
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "payouts_not_ready") {
		t.Fatalf("withdraw without payout account %d %s", rec.Code, rec.Body.String())
	}
}

// 最低額に届かない報酬は、承認済みのあいだは繰り越すが、コーチをやめる（取引が終わる）と次の月次の送金で1回だけ全額を送る。
// 送金が済むまでは退会できず、送金を何度押しても二重には送らない。
func TestCoachWithdrawPaysSmallBalanceOnceBeforeAccountDelete(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, f := setupStripe(t)
	tadmin := adminToken(t, h)
	id, tc := onDutyCoach(t, h, tadmin)
	execSQLArgs(t, `INSERT INTO coach_earnings (id, coach_id, source, gross_yen, share_percent, amount_yen, confirmed_at)
		VALUES (gen_random_uuid(), $1, 'review', 1500, 70, 1050, `+lastMonthJST+`)`, id)
	run := func() string {
		rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/payouts/run", tadmin, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("run %d %s", rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}
	if out := run(); !strings.Contains(out, `"created":0`) || len(f.transferList()) != 0 {
		t.Fatalf("approved coach below minimum should carry over %s", out)
	}
	deleteMe := func() *httptest.ResponseRecorder {
		return doJSON(t, h, http.MethodDelete, "/v1/me", tc, map[string]string{"confirm": "退会する"})
	}
	if rec := deleteMe(); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "coach_earnings_unpaid") {
		t.Fatalf("delete with unpaid earnings %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, coachWithdrawPath, tc, withdrawCoachBody()); rec.Code != http.StatusOK {
		t.Fatalf("withdraw %d %s", rec.Code, rec.Body.String())
	}
	if out := run(); !strings.Contains(out, `"created":1,"paid":1`) {
		t.Fatalf("final payout after withdraw %s", out)
	}
	for i := 0; i < 2; i++ {
		if out := run(); !strings.Contains(out, `"created":0,"paid":0`) {
			t.Fatalf("payout run repeated %s", out)
		}
	}
	if got := f.transferList(); len(got) != 1 || got[0].Get("amount") != "1050" {
		t.Fatalf("transfers %v", got)
	}
	if rec := deleteMe(); rec.Code != http.StatusOK {
		t.Fatalf("delete after final payout %d %s", rec.Code, rec.Body.String())
	}
}

// 送金に失敗して残っている送金があるあいだも退会できない。
func TestAccountDeleteBlockedByFailedCoachPayout(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	tadmin := adminToken(t, h)
	id, tc := onDutyCoach(t, h, tadmin)
	execSQLArgs(t, `INSERT INTO coach_payouts (id, coach_id, month, amount_yen, status) VALUES (gen_random_uuid(), $1, date_trunc('month', now())::date, 3000, 'failed')`, id)
	if rec := doJSON(t, h, http.MethodDelete, "/v1/me", tc, map[string]string{"confirm": "退会する"}); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "coach_earnings_unpaid") {
		t.Fatalf("delete with failed payout %d %s", rec.Code, rec.Body.String())
	}
}

func setWithdrawPhotos(t *testing.T, id any) []string {
	pics := []string{cloudinary.NewPublicID(), cloudinary.NewPublicID(), cloudinary.NewPublicID()}
	execSQLArgs(t, `UPDATE coach_profiles SET profile_photo_public_ids=$2,proof_image_public_id=$3 WHERE profile_id=$1`, id, pics[:2], pics[2])
	return pics
}
func checkMediaRetired(t *testing.T, id string, want bool) {
	t.Helper()
	var got bool
	queryRowArgs(t, `SELECT EXISTS(SELECT FROM cloudinary_retirements WHERE public_id=$1)`, []any{id}, &got)
	if got != want {
		t.Fatalf("media retired=%v want %v", got, want)
	}
}

func TestWithdrawRetiresOtherPartyMessageVideos(t *testing.T) {
	for _, sender := range []string{"coach", "requester"} {
		t.Run(sender, func(t *testing.T) {
			h, _ := setupStripe(t)
			athlete, coach, _, contract := settledCoachFixture(t, h)
			leaver := athlete
			if sender == "requester" {
				leaver = coach
			}
			video := coachingVideoID()
			execSQLArgs(t, `INSERT INTO coaching_messages(id,contract_id,sender_role,video_public_id) VALUES(gen_random_uuid(),$1,$2,$3)`, contract, sender, video)
			withdrawExpect(t, h, leaver, http.StatusOK)
			checkMediaRetired(t, video, true)
		})
	}
}
