package httpx_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"
)

// 本体 #2448：管理画面「利用状況」のコーチングの需要と供給から、テスト分（テスト用コーチ is_test・
// Stripe テストモードの注文）を除く。実分だけのときの数え方は変えない。
type coachingStatsRow struct {
	Event      string `json:"event"`
	Coaches    int64  `json:"coaches"`
	OnDuty     int64  `json:"on_duty"`
	Requests   int64  `json:"requests"`
	Returned   int64  `json:"returned"`
	Applied    int64  `json:"applied"`
	Started    int64  `json:"started"`
	Lost       int64  `json:"lost"`
	StartedYen int64  `json:"started_yen"`
}

func fetchCoachingStats(t *testing.T, h http.Handler, admin, event string) coachingStatsRow {
	t.Helper()
	rec := doJSON(t, h, http.MethodGet, "/v1/admin/stats/coaching", admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("coaching stats %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Events []coachingStatsRow `json:"events"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	for _, row := range out.Events {
		if row.Event == event {
			return row
		}
	}
	return coachingStatsRow{Event: event}
}

func seedStatsCoach(t *testing.T, id uuid.UUID, isTest bool) {
	t.Helper()
	actionSeed(t, `INSERT INTO coach_profiles (profile_id, tier, events, best_record, achievements, years, status, reviewed_at, on_duty, is_test)
		VALUES ($1, 'coach', ARRAY['javelin'], '-', '-', 1, 'approved', now(), true, $2)`, id, isTest)
}

// seedStatsReview は添削依頼を1件入れる。coach か requested のどちらかに担当・指名先を入れる。
func seedStatsReview(t *testing.T, id uuid.UUID, coach, requested *uuid.UUID, returned bool) {
	t.Helper()
	actionSeed(t, `INSERT INTO review_requests (id, requester_id, coach_id, requested_coach_id, tier, event, focus, question, due_at, status, returned_at)
		VALUES ($1, gen_random_uuid(), $2, $3, 'coach', 'javelin', '{}', '投げを見てください', now() + interval '1 day',
			CASE WHEN $4 THEN 'returned' ELSE 'queued' END, CASE WHEN $4 THEN now() END)`, id, coach, requested, returned)
}

func seedStatsContract(t *testing.T, coach uuid.UUID, status string, price int) {
	t.Helper()
	actionSeed(t, `INSERT INTO coaching_contracts (id, plan_id, coach_id, requester_id, plan_kind, plan_title, duration_days, price_yen,
			event, goal, current_record, message, minor, respond_by, status, starts_at, ends_at)
		VALUES (gen_random_uuid(), gen_random_uuid(), $1, gen_random_uuid(), 'period', 'プラン', 30, $3,
			'javelin', '目標', '60m', 'よろしくお願いします', false, now() + interval '1 day', $2,
			CASE WHEN $2 IN ('active', 'ended') THEN now() END,
			CASE WHEN $2 IN ('active', 'ended') THEN now() + interval '30 days' END)`, coach, status, price)
}

func TestAdminCoachingStatsExcludeTest(t *testing.T) {
	h := setup(t)
	adminID := uuid.New()
	admin := token(t, adminID)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", admin, nil); rec.Code != http.StatusOK {
		t.Fatalf("admin profile %d", rec.Code)
	}
	setAdmin(t, adminID)
	base := fetchCoachingStats(t, h, admin, "javelin")

	// 実分だけ：承認済みコーチ1人、その人の依頼2件（1件返却済み）、開始した申し込み1件・断られた1件。
	real := uuid.New()
	seedStatsCoach(t, real, false)
	seedStatsReview(t, uuid.New(), &real, nil, true)
	seedStatsReview(t, uuid.New(), nil, &real, false)
	seedStatsContract(t, real, "active", 10000)
	seedStatsContract(t, real, "declined", 8000)

	got := fetchCoachingStats(t, h, admin, "javelin")
	want := coachingStatsRow{
		Event:   "javelin",
		Coaches: base.Coaches + 1, OnDuty: base.OnDuty + 1,
		Requests: base.Requests + 2, Returned: base.Returned + 1,
		Applied: base.Applied + 2, Started: base.Started + 1, Lost: base.Lost + 1,
		StartedYen: base.StartedYen + 10000,
	}
	if got != want {
		t.Fatalf("real only: got %+v want %+v", got, want)
	}

	// テスト分：テスト用コーチ、その人が担当・指名先の依頼、その人への申し込み、
	// 実コーチ宛てでも Stripe テストモードの注文になっている依頼。どれも数えない。
	testCoach := uuid.New()
	seedStatsCoach(t, testCoach, true)
	seedStatsReview(t, uuid.New(), &testCoach, nil, true)
	seedStatsReview(t, uuid.New(), nil, &testCoach, false)
	seedStatsReview(t, uuid.New(), &real, &testCoach, true)
	stripeTest := uuid.New()
	seedStatsReview(t, stripeTest, &real, &real, true)
	actionSeed(t, `INSERT INTO commerce_orders (order_id, user_id, coach_id, product, state, is_test, paid_at)
		VALUES ($1, gen_random_uuid(), $2, 'standard', 'in_progress', true, now())`, stripeTest.String(), real)
	seedStatsContract(t, testCoach, "active", 500)
	seedStatsContract(t, testCoach, "expired", 500)

	if got := fetchCoachingStats(t, h, admin, "javelin"); got != want {
		t.Fatalf("with test rows: got %+v want %+v", got, want)
	}

	// 実コーチ宛ての本番（ライブ）注文は従来どおり数える。
	live := uuid.New()
	seedStatsReview(t, live, nil, &real, false)
	actionSeed(t, `INSERT INTO commerce_orders (order_id, user_id, coach_id, product, state, is_test, paid_at)
		VALUES ($1, gen_random_uuid(), $2, 'standard', 'in_progress', false, now())`, live.String(), real)
	want.Requests++
	if got := fetchCoachingStats(t, h, admin, "javelin"); got != want {
		t.Fatalf("live order: got %+v want %+v", got, want)
	}
}
