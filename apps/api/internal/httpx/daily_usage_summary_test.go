package httpx_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/internal/jst"
)

// 日次報告用の内部集計。秘密ヘッダーが無い・違う・未設定なら404で、集計値は漏れない。
func TestDailyUsageSummaryRejectsBadSecret(t *testing.T) {
	now := time.Date(2026, 12, 12, 3, 0, 0, 0, jst.Zone)
	h := setupConfig(t, func(cfg *config.Config) {
		cfg.DailyUsageSecret = "test-daily-usage-secret"
		cfg.Clock = func() time.Time { return now }
	})
	for _, header := range []string{"", "wrong"} {
		req := httptest.NewRequest(http.MethodPost, "/internal/daily-usage-summary", nil)
		if header != "" {
			req.Header.Set("X-Daily-Usage-Secret", header)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("header %q: status = %d, want 404 (%s)", header, rec.Code, rec.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if _, ok := body["review_pending"]; ok {
			t.Fatalf("header %q: counts leaked in %s", header, rec.Body.String())
		}
	}
	// GET では成功応答にならない。
	req := httptest.NewRequest(http.MethodGet, "/internal/daily-usage-summary", nil)
	req.Header.Set("X-Daily-Usage-Secret", "test-daily-usage-secret")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code == http.StatusOK {
		t.Fatalf("GET: status = 200, want not 200")
	}

	// 秘密が未設定なら、ヘッダーがあっても使えない。
	h = setupConfig(t, func(cfg *config.Config) {
		cfg.DailyUsageSecret = ""
		cfg.Clock = func() time.Time { return now }
	})
	req = httptest.NewRequest(http.MethodPost, "/internal/daily-usage-summary", nil)
	req.Header.Set("X-Daily-Usage-Secret", "test-daily-usage-secret")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unset secret: status = %d, want 404", rec.Code)
	}
}

func dailyUsageSummaryGet(t *testing.T, h http.Handler, path string) map[string]any {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, nil)
	req.Header.Set("X-Daily-Usage-Secret", "test-daily-usage-secret")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST %s: status = %d (%s)", path, rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body
}

// 前日の境界・未回答の定義・コーチ件数・登録数の3通りを確かめる。
// コーチング提供フラグが閉じていても集計は返る。
func TestDailyUsageSummaryCounts(t *testing.T) {
	now := time.Date(2026, 12, 12, 3, 0, 0, 0, jst.Zone)
	h := setupConfig(t, func(cfg *config.Config) {
		cfg.DailyUsageSecret = "test-daily-usage-secret"
		cfg.CoachingEnabled = false
		cfg.Clock = func() time.Time { return now }
	})

	// daily_usage_* は setupConfig の TRUNCATE 対象外なので、元の値を戻せるよう控える。
	var origStarted time.Time
	queryRowArgs(t, `SELECT started_at FROM daily_usage_collection WHERE singleton`, nil, &origStarted)
	var origSignups *int64
	queryRowArgs(t, `SELECT (SELECT count FROM daily_usage_counts WHERE day = DATE '2026-12-11' AND metric = 'signup')`, nil, &origSignups)
	t.Cleanup(func() {
		actionSeed(t, `UPDATE daily_usage_collection SET started_at = $1 WHERE singleton`, origStarted)
		actionSeed(t, `DELETE FROM daily_usage_counts WHERE day = DATE '2026-12-11' AND metric = 'signup'`)
		if origSignups != nil {
			actionSeed(t, `INSERT INTO daily_usage_counts (day, metric, count) VALUES (DATE '2026-12-11', 'signup', $1)`, *origSignups)
		}
	})
	actionSeed(t, `UPDATE daily_usage_collection SET started_at = $1 WHERE singleton`,
		time.Date(2026, 12, 1, 0, 0, 0, 0, jst.Zone))
	actionSeed(t, `INSERT INTO daily_usage_counts (day, metric, count) VALUES (DATE '2026-12-11', 'signup', 3)
		ON CONFLICT (day, metric) DO UPDATE SET count = 3`)

	seedReview := func(status string, created, due time.Time, returned *time.Time) {
		t.Helper()
		seedDailyUsageReview(t, status, created, due, returned)
	}
	at := func(day, hour, min, sec int) time.Time {
		return time.Date(2026, 12, day, hour, min, sec, 0, jst.Zone)
	}
	returnedLate := at(11, 23, 59, 59)
	returnedNoon := at(11, 12, 0, 0)
	// 前日00:00ちょうどに作成（未回答・期限は先）。
	seedReview("queued", at(11, 0, 0, 0), at(14, 0, 0, 0), nil)
	// 前日23:59:59に作成・返却。
	seedReview("returned", returnedLate, at(13, 0, 0, 0), &returnedLate)
	// 当日00:00ちょうどに作成（前日には入らない。未回答・12時間以内に期限）。
	seedReview("queued", at(12, 0, 0, 0), at(12, 10, 0, 0), nil)
	// 前々日作成・添削中で期限超過。
	seedReview("in_review", at(10, 23, 59, 59), at(12, 2, 0, 0), nil)
	// 打診中・ちょうど12時間後に期限。
	seedReview("offered", at(10, 0, 0, 0), at(12, 15, 0, 0), nil)
	// 返却後の追加質問中（未回答には入らない。前日の返却には入る）。
	seedReview("clarifying", at(10, 0, 0, 0), at(13, 0, 0, 0), &returnedNoon)
	// 前日作成・期限切れ（作成には入り、未回答には入らない）。
	seedReview("expired", at(11, 10, 0, 0), at(11, 20, 0, 0), nil)
	// 内容確認の差し戻し中（未回答・期限超過には入らず、差し戻し中に入る）。
	seedReview("needs_info", at(10, 0, 0, 0), at(11, 0, 0, 0), nil)
	// 支払い待ち（未回答には入らず、支払い待ちに入る）。
	seedReview("awaiting_payment", at(10, 0, 0, 0), at(12, 1, 0, 0), nil)
	// 表示停止中は未回答総数には入るが、期限超過・12時間以内の内訳には入らない。
	seedReview("queued", at(10, 0, 0, 0), at(12, 2, 0, 0), nil)
	seedReview("queued", at(10, 0, 0, 0), at(12, 10, 0, 0), nil)
	actionSeed(t, "UPDATE review_requests SET health_hold_at=now() WHERE status='queued' AND created_at=$1", at(10, 0, 0, 0))

	seedCoach := func(status string, onDuty bool, events string) {
		t.Helper()
		actionSeed(t, `INSERT INTO coach_profiles (profile_id, tier, events, best_record, achievements, years, status, on_duty, reviewed_at)
			VALUES ($1, 'coach', $2::text[], '-', '-', 1, $3, $4, CASE WHEN $3 = 'pending' THEN NULL ELSE now() END)`, uuid.New(), events, status, onDuty)
	}
	seedCoach("pending", false, "{100m}")
	seedCoach("pending", false, "{200m}")
	seedCoach("approved", true, "{100m,200m}") // 複数種目でも人数は1
	seedCoach("approved", false, "{100m}")
	seedCoach("suspended", false, "{100m}") // 承認済みでなければ受付中に入らない（on_duty はDB制約で承認済みのみ）

	body := dailyUsageSummaryGet(t, h, "/internal/daily-usage-summary?date=2020-01-01")
	if len(body) != 16 {
		t.Fatalf("fields = %d, want 16 (%v)", len(body), body)
	}
	want := map[string]any{
		"date":                              "2026-12-11",
		"generated_at":                      "2026-12-12T03:00:00+09:00",
		"signups_yesterday":                 float64(3),
		"review_requests_created_yesterday": float64(3),
		"review_returned_yesterday":         float64(2),
		"review_pending":                    float64(6),
		"review_overdue":                    float64(1),
		"review_due_within_12h":             float64(2),
		"coach_applications_pending":        float64(2),
		"coaches_on_duty":                   float64(1),
		"review_awaiting_payment":           float64(1),
		"review_needs_info":                 float64(1),
		"review_clarifying":                 float64(1),
		"review_closed":                     float64(2),
		"review_status_unclassified":        float64(0),
		"review_requests_total":             float64(11),
	}
	for k, v := range want {
		if body[k] != v {
			t.Errorf("%s = %v, want %v", k, body[k], v)
		}
	}

	// 登録の行が無ければ0。
	actionSeed(t, `DELETE FROM daily_usage_counts WHERE day = DATE '2026-12-11' AND metric = 'signup'`)
	body = dailyUsageSummaryGet(t, h, "/internal/daily-usage-summary")
	if body["signups_yesterday"] != float64(0) {
		t.Errorf("signups without row = %v, want 0", body["signups_yesterday"])
	}

	// 収集開始日より前なら null。
	actionSeed(t, `UPDATE daily_usage_collection SET started_at = $1 WHERE singleton`,
		time.Date(2026, 12, 12, 0, 0, 0, 0, jst.Zone))
	body = dailyUsageSummaryGet(t, h, "/internal/daily-usage-summary")
	if body["signups_yesterday"] != nil {
		t.Errorf("signups before collection = %v, want null", body["signups_yesterday"])
	}
}

// 依頼を1件入れる。needs_info はDB制約どおり差し戻しの列を埋め、returned・clarifying は返却時刻を入れる。
func seedDailyUsageReview(t *testing.T, status string, created, due time.Time, returned *time.Time) {
	t.Helper()
	if returned == nil && (status == "returned" || status == "clarifying") {
		returned = &created
	}
	actionSeed(t, `INSERT INTO review_requests (id, requester_id, tier, event, focus, question, due_at, status, created_at, returned_at,
			info_request, info_requested_at, info_from_status, resubmit_by)
		VALUES (gen_random_uuid(), $1, 'coach', '100m', '{}', 'q', $2, $3::text, $4, $5,
			CASE WHEN $3::text = 'needs_info' THEN '質問' END,
			CASE WHEN $3::text = 'needs_info' THEN $4::timestamptz END,
			CASE WHEN $3::text = 'needs_info' THEN 'in_review' END,
			CASE WHEN $3::text = 'needs_info' THEN $4::timestamptz + interval '24 hours' END)`,
		uuid.New(), due, status, created, returned)
}

// 状態別の区分（依頼の現在の件数）。全状態がどれか1つに入り、合計が総数と一致する。
var dailyUsageReviewBuckets = []string{
	"review_awaiting_payment",
	"review_pending",
	"review_needs_info",
	"review_clarifying",
	"review_closed",
	"review_status_unclassified",
}

func dailyUsageBucketSum(t *testing.T, body map[string]any) (sum, total float64) {
	t.Helper()
	for _, k := range dailyUsageReviewBuckets {
		v, ok := body[k].(float64)
		if !ok {
			t.Fatalf("%s = %v, want number", k, body[k])
		}
		sum += v
	}
	total, ok := body["review_requests_total"].(float64)
	if !ok {
		t.Fatalf("review_requests_total = %v, want number", body["review_requests_total"])
	}
	return sum, total
}

// DB の状態制約に載っている全状態について、1件ずつ足すと区分のどれか1つだけが1増え、
// 区分の合計が総数と一致する（漏れ・二重計上なし）。状態を足して区分を足し忘れると、
// review_status_unclassified が増えるのでここで落ちる。
func TestDailyUsageSummaryStatusBucketsCoverAllStatuses(t *testing.T) {
	now := time.Date(2026, 12, 12, 3, 0, 0, 0, jst.Zone)
	h := setupConfig(t, func(cfg *config.Config) {
		cfg.DailyUsageSecret = "test-daily-usage-secret"
		cfg.Clock = func() time.Time { return now }
	})

	var def string
	queryRowArgs(t, `SELECT pg_get_constraintdef(oid) FROM pg_constraint
		WHERE conrelid = 'review_requests'::regclass AND conname = 'review_requests_status_check'`, nil, &def)
	var statuses []string
	for _, m := range regexp.MustCompile(`'([a-z_]+)'`).FindAllStringSubmatch(def, -1) {
		statuses = append(statuses, m[1])
	}
	if len(statuses) < 8 {
		t.Fatalf("statuses from constraint = %v (%s), want at least 8", statuses, def)
	}
	// 区分の期待値。DB の状態を増やしたら、ここと DailyUsageSummary の区分を一緒に直す。
	wantBucket := map[string]string{
		"awaiting_payment": "review_awaiting_payment",
		"queued":           "review_pending",
		"offered":          "review_pending",
		"in_review":        "review_pending",
		"needs_info":       "review_needs_info",
		"clarifying":       "review_clarifying",
		"returned":         "review_closed",
		"expired":          "review_closed",
	}

	created := time.Date(2026, 12, 10, 9, 0, 0, 0, jst.Zone)
	due := time.Date(2026, 12, 13, 9, 0, 0, 0, jst.Zone)
	prev := dailyUsageSummaryGet(t, h, "/internal/daily-usage-summary")
	for i, status := range statuses {
		want, ok := wantBucket[status]
		if !ok {
			t.Errorf("status %q has no bucket in the daily summary", status)
			continue
		}
		seedDailyUsageReview(t, status, created, due, nil)
		body := dailyUsageSummaryGet(t, h, "/internal/daily-usage-summary")
		for _, k := range dailyUsageReviewBuckets {
			delta := body[k].(float64) - prev[k].(float64)
			wantDelta := 0.0
			if k == want {
				wantDelta = 1
			}
			if delta != wantDelta {
				t.Errorf("status %q: %s changed by %v, want %v", status, k, delta, wantDelta)
			}
		}
		sum, total := dailyUsageBucketSum(t, body)
		if total != float64(i+1) || sum != total {
			t.Errorf("after %q: bucket sum = %v, total = %v, want both %d", status, sum, total, i+1)
		}
		prev = body
	}
	if prev["review_status_unclassified"] != float64(0) {
		t.Errorf("review_status_unclassified = %v, want 0", prev["review_status_unclassified"])
	}
}

// 依頼が1件も無い日でもエラーにならず、区分はすべて0。
func TestDailyUsageSummaryNoReviews(t *testing.T) {
	now := time.Date(2026, 12, 12, 3, 0, 0, 0, jst.Zone)
	h := setupConfig(t, func(cfg *config.Config) {
		cfg.DailyUsageSecret = "test-daily-usage-secret"
		cfg.Clock = func() time.Time { return now }
	})
	body := dailyUsageSummaryGet(t, h, "/internal/daily-usage-summary")
	for _, k := range append([]string{"review_requests_total", "review_requests_created_yesterday",
		"review_returned_yesterday", "review_overdue", "review_due_within_12h"}, dailyUsageReviewBuckets...) {
		if body[k] != float64(0) {
			t.Errorf("%s = %v, want 0", k, body[k])
		}
	}
}
