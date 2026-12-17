package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/internal/mail"
	"github.com/hinata/track-talk/apps/api/internal/migrate"
	"github.com/jackc/pgx/v5/pgxpool"
)

// 前段が恒久的に失敗しても、後段は順に実行され、失敗段名だけが順に集まる（本体 #1979）。
func TestRunJobStagesIsolatesFailures(t *testing.T) {
	var ran []string
	stage := func(name string, err error) jobStage {
		return jobStage{name, func(context.Context) error {
			ran = append(ran, name)
			return err
		}}
	}
	poison := errors.New("poison row")
	failed := runJobStages(context.Background(), "test stage failed", []jobStage{
		stage("expire_overdue_reviews", poison),
		stage("refund_coaching_payments", nil),
		stage("release_ended_coupons", poison),
		stage("settle_review_payments", nil),
		stage("record_coach_earnings", nil),
	})
	if want := []string{"expire_overdue_reviews", "refund_coaching_payments", "release_ended_coupons", "settle_review_payments", "record_coach_earnings"}; !slices.Equal(ran, want) {
		t.Fatalf("ran %v, want %v", ran, want)
	}
	if want := []string{"expire_overdue_reviews", "release_ended_coupons"}; !slices.Equal(failed, want) {
		t.Fatalf("failed %v, want %v", failed, want)
	}
	if got := runJobStages(context.Background(), "test stage failed", []jobStage{stage("ok", nil)}); got == nil || len(got) != 0 {
		t.Fatalf("all success = %#v, want empty non-nil slice", got)
	}
}

type capturedMail struct {
	Subject string `json:"subject"`
	Text    string `json:"text"`
}

// heartbeatTestServer は、実 DB と、送ったメールを記録する Resend の代わりを持つサーバー。
func heartbeatTestServer(t *testing.T, now *time.Time) (*Server, func() []capturedMail) {
	t.Helper()
	ctx := context.Background()
	dsn := testDBDSN(t)
	if err := config.RequireLocalDatabase(dsn); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(ctx); err != nil {
		t.Skipf("test database unavailable: %v", err)
	}
	if err := migrate.Up(dsn); err != nil {
		t.Fatal(err)
	}
	reset := func() {
		if _, err := pool.Exec(ctx, `UPDATE job_heartbeats SET last_started_at=now(), last_succeeded_at=NULL, last_failed_at=NULL,
consecutive_failures=0, last_failed_stages='{}', last_alerted_at=NULL, alert_active=false, updated_at=now()`); err != nil {
			t.Fatal(err)
		}
	}
	reset()
	t.Cleanup(reset)
	var mu sync.Mutex
	var sent []capturedMail
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m capturedMail
		_ = json.NewDecoder(r.Body).Decode(&m)
		mu.Lock()
		sent = append(sent, m)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"id":"test"}`))
	}))
	t.Cleanup(srv.Close)
	s := &Server{
		pool: pool,
		cfg: config.Config{
			OpsAlertEmail:   "ops@example.com",
			CoachingEnabled: true,
			Clock:           func() time.Time { return *now },
		},
		mail: mail.Client{APIKey: "re_test", From: "TrackTalk <no-reply@example.com>", APIBase: srv.URL},
	}
	return s, func() []capturedMail {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(sent)
	}
}

type heartbeatRow struct {
	succeeded   *time.Time
	failedAt    *time.Time
	failures    int
	stages      []string
	alertedAt   *time.Time
	alertActive bool
}

func readHeartbeat(t *testing.T, s *Server, job string) heartbeatRow {
	t.Helper()
	var hb heartbeatRow
	if err := s.pool.QueryRow(context.Background(), `SELECT last_succeeded_at, last_failed_at, consecutive_failures, last_failed_stages, last_alerted_at, alert_active
FROM job_heartbeats WHERE job=$1`, job).Scan(&hb.succeeded, &hb.failedAt, &hb.failures, &hb.stages, &hb.alertedAt, &hb.alertActive); err != nil {
		t.Fatal(err)
	}
	return hb
}

// migration で2ジョブの初期行が入る。
func TestJobHeartbeatsSeeded(t *testing.T) {
	now := time.Now()
	s, _ := heartbeatTestServer(t, &now)
	var jobs []string
	if err := s.pool.QueryRow(context.Background(), `SELECT array_agg(job ORDER BY job) FROM job_heartbeats`).Scan(&jobs); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(jobs, []string{"coaching_tick", "storage_cleanup"}) {
		t.Fatalf("jobs %v", jobs)
	}
}

// tick: 連続2回では送らず3回目で送る。60分以内の再失敗では再送しない。回復で1通送って alert_active が下がる。
// 成功で consecutive_failures=0・last_succeeded_at、失敗で加算と失敗段名。本文にエラー本文・利用者情報を入れない。
func TestCoachingTickHeartbeatAlertThrottle(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	s, sent := heartbeatTestServer(t, &now)
	ctx := context.Background()

	s.startJobHeartbeat(ctx, jobCoachingTick)
	s.finishJobHeartbeat(ctx, jobCoachingTick, []string{})
	hb := readHeartbeat(t, s, jobCoachingTick)
	if hb.succeeded == nil || !hb.succeeded.Equal(now) || hb.failures != 0 || hb.alertActive {
		t.Fatalf("after success %+v", hb)
	}
	lastSuccess := now

	for i := 1; i <= 2; i++ {
		now = now.Add(time.Minute)
		s.finishJobHeartbeat(ctx, jobCoachingTick, []string{"settle_review_payments"})
		if got := sent(); len(got) != 0 {
			t.Fatalf("failure %d sent %d mails, want 0", i, len(got))
		}
	}
	hb = readHeartbeat(t, s, jobCoachingTick)
	if hb.failures != 2 || !slices.Equal(hb.stages, []string{"settle_review_payments"}) || hb.failedAt == nil || !hb.failedAt.Equal(now) {
		t.Fatalf("after 2 failures %+v", hb)
	}

	now = now.Add(time.Minute)
	s.finishJobHeartbeat(ctx, jobCoachingTick, []string{"settle_review_payments", "record_coach_earnings"})
	got := sent()
	if len(got) != 1 {
		t.Fatalf("3rd failure sent %d mails, want 1", len(got))
	}
	for _, want := range []string{"settle_review_payments, record_coach_earnings", "連続失敗回数: 3", lastSuccess.In(jstZoneForTest()).Format("2006-01-02 15:04")} {
		if !strings.Contains(got[0].Text, want) {
			t.Fatalf("alert text %q lacks %q", got[0].Text, want)
		}
	}
	if !strings.Contains(got[0].Subject, "失敗") {
		t.Fatalf("subject %q", got[0].Subject)
	}

	// 60分以内の再失敗では再送しない。
	for _, step := range []time.Duration{time.Minute, 58 * time.Minute} {
		now = now.Add(step)
		s.finishJobHeartbeat(ctx, jobCoachingTick, []string{"settle_review_payments"})
	}
	if got := sent(); len(got) != 1 {
		t.Fatalf("within 60 minutes sent %d mails, want 1", len(got))
	}
	// 60分たてば再送する。
	now = now.Add(time.Minute)
	s.finishJobHeartbeat(ctx, jobCoachingTick, []string{"settle_review_payments"})
	if got := sent(); len(got) != 2 {
		t.Fatalf("after 60 minutes sent %d mails, want 2", len(got))
	}

	// 回復: 1通送って alert_active を下ろす。次の成功では送らない。
	now = now.Add(time.Minute)
	s.finishJobHeartbeat(ctx, jobCoachingTick, []string{})
	got = sent()
	if len(got) != 3 || !strings.Contains(got[2].Subject, "回復") {
		t.Fatalf("recovery mails %+v", got)
	}
	hb = readHeartbeat(t, s, jobCoachingTick)
	if hb.alertActive || hb.failures != 0 || len(hb.stages) != 0 || !hb.succeeded.Equal(now) {
		t.Fatalf("after recovery %+v", hb)
	}
	now = now.Add(time.Minute)
	s.finishJobHeartbeat(ctx, jobCoachingTick, []string{})
	if got := sent(); len(got) != 3 {
		t.Fatalf("second success sent %d mails, want 3", len(got))
	}
	for _, m := range sent() {
		if strings.Contains(m.Text, "poison") || strings.Contains(m.Text, "@") {
			t.Fatalf("alert text leaks details: %q", m.Text)
		}
	}
}

// cleanup: 1回目の失敗で送り、6時間以内は再送しない。
func TestStorageCleanupHeartbeatAlertsOnFirstFailure(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	s, sent := heartbeatTestServer(t, &now)
	ctx := context.Background()
	s.finishJobHeartbeat(ctx, jobStorageCleanup, []string{"videos"})
	if got := sent(); len(got) != 1 || !strings.Contains(got[0].Text, "失敗した段: videos") || !strings.Contains(got[0].Text, "記録なし") {
		t.Fatalf("first failure mails %+v", got)
	}
	now = now.Add(6*time.Hour - time.Second)
	s.finishJobHeartbeat(ctx, jobStorageCleanup, []string{"videos"})
	if got := sent(); len(got) != 1 {
		t.Fatalf("within 6 hours sent %d, want 1", len(got))
	}
	now = now.Add(time.Second)
	s.finishJobHeartbeat(ctx, jobStorageCleanup, []string{"videos"})
	if got := sent(); len(got) != 2 {
		t.Fatalf("after 6 hours sent %d, want 2", len(got))
	}
	if hb := readHeartbeat(t, s, jobStorageCleanup); hb.failures != 3 || !hb.alertActive {
		t.Fatalf("heartbeat %+v", hb)
	}
}

// 停止の判定: tick は最後の開始から10分超、cleanup は36時間超で知らせる。閾値内と、初期行（投入直後）では知らせない。
func TestCheckJobHeartbeatsStale(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	s, sent := heartbeatTestServer(t, &now)
	ctx := context.Background()
	// 初期行（投入直後）では誤報しない。
	if n, err := s.checkJobHeartbeats(ctx); err != nil || n != 0 {
		t.Fatalf("fresh rows: alerted=%d err=%v", n, err)
	}
	set := func(job string, started time.Time) {
		t.Helper()
		if _, err := s.pool.Exec(ctx, `UPDATE job_heartbeats SET last_started_at=$2 WHERE job=$1`, job, started); err != nil {
			t.Fatal(err)
		}
	}
	set(jobCoachingTick, now.Add(-10*time.Minute))
	set(jobStorageCleanup, now.Add(-36*time.Hour))
	if n, err := s.checkJobHeartbeats(ctx); err != nil || n != 0 || len(sent()) != 0 {
		t.Fatalf("at threshold: alerted=%d err=%v mails=%d", n, err, len(sent()))
	}
	set(jobCoachingTick, now.Add(-10*time.Minute-time.Second))
	if n, err := s.checkJobHeartbeats(ctx); err != nil || n != 1 {
		t.Fatalf("tick stale: alerted=%d err=%v", n, err)
	}
	if got := sent(); len(got) != 1 || !strings.Contains(got[0].Subject, "止まっています") || !strings.Contains(got[0].Text, "コーチングの定期処理") {
		t.Fatalf("stale mails %+v", got)
	}
	// 再送間隔（60分）のうちは送らない。
	now = now.Add(15 * time.Minute)
	set(jobStorageCleanup, now)
	if n, _ := s.checkJobHeartbeats(ctx); n != 0 {
		t.Fatalf("resend within 60 minutes: %d", n)
	}
	set(jobStorageCleanup, now.Add(-36*time.Hour-time.Second))
	if n, err := s.checkJobHeartbeats(ctx); err != nil || n != 1 {
		t.Fatalf("cleanup stale: alerted=%d err=%v", n, err)
	}
	if hb := readHeartbeat(t, s, jobStorageCleanup); !hb.alertActive || hb.alertedAt == nil {
		t.Fatalf("cleanup heartbeat %+v", hb)
	}
	// tick が再開して全段成功したら、回復を1通送る。
	s.startJobHeartbeat(ctx, jobCoachingTick)
	s.finishJobHeartbeat(ctx, jobCoachingTick, []string{})
	if got := sent(); len(got) != 3 || !strings.Contains(got[2].Subject, "回復") {
		t.Fatalf("recovery after stale %+v", got)
	}
	// コーチングを提供していない間は、tick の停止を知らせない。
	s.cfg.CoachingEnabled = false
	set(jobCoachingTick, now.Add(-2*time.Hour))
	now = now.Add(2 * time.Hour)
	set(jobStorageCleanup, now)
	if n, err := s.checkJobHeartbeats(ctx); err != nil || n != 0 {
		t.Fatalf("coaching closed: alerted=%d err=%v", n, err)
	}
}

func jstZoneForTest() *time.Location { return time.FixedZone("Asia/Tokyo", 9*60*60) }
