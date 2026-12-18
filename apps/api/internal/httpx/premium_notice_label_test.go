package httpx_test

import (
	"testing"

	"github.com/hinata/track-talk/apps/api/internal/config"
)

// 本体 #1996：プレミアムの依頼の通知の表題が「スタンダード」にならない。
// 割り当て（到着プッシュ・取引条件ベル）、返却期限のリマインド、期限切れの3経路を、plan=premium の依頼で確かめる。
// plan=standard の表記は既存のテスト（review_single_arrival_test.go ほか）が従来どおりの文面で見ている。
func TestPremiumReviewNoticeTitles(t *testing.T) {
	fakeCoachingCloudinary(t)
	configurePush, endpoint := setupArrivalPush(t)
	h, _ := setupStripeConfig(t, func(cfg *config.Config) {
		configurePush(cfg)
		cfg.ReviewRandomAssign = false
		cfg.CoachingTickSecret = "tick-secret"
	})
	admin := adminToken(t, h)
	coach, coachToken := onDutyCoachTo(t, h, admin, endpoint)
	_, requester := demoRequester(t, h, admin)

	id := chosenReview(t, h, requester, coach.String(), "card")
	execSQLArgs(t, `UPDATE review_requests SET plan='premium' WHERE id=$1`, id)
	payChosenReview(t, h, id, "card")
	if got := coachRequests(t, h, coachToken).Reviewing; len(got) != 1 || got[0].ID != id {
		t.Fatalf("not assigned: %+v", got)
	}

	pushTitle := func(dedup string) string {
		t.Helper()
		var title string
		queryRowArgs(t, `SELECT title FROM push_outbox WHERE dedup_key=$1`, []any{dedup}, &title)
		return title
	}
	if got := pushTitle("review_assigned:" + id); got != "プレミアムの依頼が届きました" {
		t.Fatalf("arrival push title = %q", got)
	}
	assertWorkOrderDelivered(t, h, coachToken, "review_request_id", id, "/coach/requests/"+id+"#work-order", "プレミアムの依頼が届きました")

	// 返却期限の4時間前リマインド。
	execSQLArgs(t, `UPDATE review_requests SET due_at=now() + interval '3 hours' WHERE id=$1`, id)
	if rec := tick(t, h, "tick-secret"); rec.Code != 200 {
		t.Fatalf("tick: %d %s", rec.Code, rec.Body.String())
	}
	var reminder string
	queryRowArgs(t, `SELECT title FROM push_outbox WHERE dedup_key LIKE $1`, []any{"review_due:" + id + ":4:%"}, &reminder)
	if reminder != "プレミアムの返却期限まであと4時間" {
		t.Fatalf("reminder push title = %q", reminder)
	}

	// 期限切れ・指名終了のプッシュは購読先へ直接送る（outbox を通らない）ので、表題は内部テストの
	// TestReviewPlanNoticeTitles で見る。ここでは期限切れまで進めて、コーチ宛てにスタンダード表記が出ないことを見る。
	execSQLArgs(t, `UPDATE review_requests SET due_at=now() - interval '1 minute' WHERE id=$1`, id)
	if rec := tick(t, h, "tick-secret"); rec.Code != 200 {
		t.Fatalf("tick: %d %s", rec.Code, rec.Body.String())
	}
	var coachStandard int
	queryRowArgs(t, `SELECT count(*) FROM push_outbox WHERE profile_id=$1 AND title LIKE 'スタンダード%'`, []any{coach}, &coachStandard)
	if coachStandard != 0 {
		t.Fatalf("coach got %d Standard-titled pushes for a premium request", coachStandard)
	}
}
