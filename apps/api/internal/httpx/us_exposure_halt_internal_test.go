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

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/mail"
	"github.com/jackc/pgx/v5/pgxpool"
)

// haltTestServer は露出カウンタの実 DB と、運営者宛てメールを記録する Resend の代わりを持つサーバー。
func haltTestServer(t *testing.T) (*Server, *pgxpool.Pool, func() []capturedMail) {
	t.Helper()
	s, pool := exposureTestServer(t)
	if _, err := pool.Exec(context.Background(), `DELETE FROM mail_sends WHERE idempotency_key LIKE 'us-exposure-halt-%'`); err != nil {
		t.Fatal(err)
	}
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
	s.cfg = config.Config{OperatorNoticeEmail: "operator@example.com"}
	s.mail = mail.Client{APIKey: "re_test", From: "TrackTalk <no-reply@example.com>", APIBase: srv.URL}
	return s, pool, func() []capturedMail {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(sent)
	}
}

// brokenQueries は閉じたプールに向けたクエリ。集計が必ず失敗する（集計障害の再現）。
func brokenQueries(t *testing.T) *db.Queries {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), testDBDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	pool.Close()
	return db.New(pool)
}

// 2・4: 集計が失敗する状態では米国注文を止め（fail-closed のまま）、通知は「集計障害」で10件到達と区別する。
// 障害が続いても通知は1回で、集計が回復したあと再び失敗したら新たに送る。
func TestUSExposureAggregationFailureNotifiesOnce(t *testing.T) {
	s, pool, sent := haltTestServer(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `UPDATE us_exposure_state SET started_at=now() WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	broken := brokenQueries(t)

	_, err := s.claimUSExposureIntent(ctx, broken, uuid.New(), "order-agg", time.Now())
	if err == nil {
		t.Fatal("claim with broken DB must fail (fail-closed)")
	}
	if got := usExposureHaltReasonOf(err); got != usExposureHaltAggregation {
		t.Fatalf("reason=%q, want aggregation_error", got)
	}
	if errors.Is(err, errUSExposureLimit) {
		t.Fatal("aggregation failure must not look like the 10-order limit")
	}
	// 利用者への応答は従来と同じ（包んだ中身のエラーで判定される）。
	wrapped, plain := httptest.NewRecorder(), httptest.NewRecorder()
	writeUSDCheckoutError(wrapped, err)
	writeUSDCheckoutError(plain, errors.Unwrap(err))
	if wrapped.Code != plain.Code || wrapped.Body.String() != plain.Body.String() || wrapped.Code < 400 {
		t.Fatalf("response changed: wrapped %d %s / plain %d %s", wrapped.Code, wrapped.Body, plain.Code, plain.Body)
	}

	for range 3 {
		s.noteUSExposureResult(ctx, err)
	}
	mails := sent()
	if len(mails) != 1 {
		t.Fatalf("mails=%d, want 1: %+v", len(mails), mails)
	}
	if !strings.Contains(mails[0].Subject, "集計できず") || !strings.Contains(mails[0].Text, "停止理由：集計障害") ||
		!strings.Contains(mails[0].Text, "10件到達ではありません") || !strings.Contains(mails[0].Text, "解除の条件：") {
		t.Fatalf("aggregation mail %+v", mails[0])
	}
	if since, failing := s.usExposureAgg.failingSince(); !failing || since.IsZero() {
		t.Fatal("aggregation failure should be visible to the admin status")
	}

	// 集計できた注文（成功）で障害の状態が戻り、再び失敗すれば新たに送る。
	s.noteUSExposureResult(ctx, nil)
	if _, failing := s.usExposureAgg.failingSince(); failing {
		t.Fatal("recovered aggregation should clear the failure")
	}
	_, err = s.claimUSExposureIntent(ctx, broken, uuid.New(), "order-agg-2", time.Now())
	s.noteUSExposureResult(ctx, err)
	s.noteUSExposureResult(ctx, err)
	if got := len(sent()); got != 2 {
		t.Fatalf("mails after second failure=%d, want 2", got)
	}

	// 利用者の取り消しは障害として送らない。
	s.usExposureAgg.recover()
	s.noteUSExposureResult(ctx, wrapUSExposureAggregation(context.Canceled))
	if got := len(sent()); got != 2 {
		t.Fatalf("canceled request must not notify: mails=%d", got)
	}
}

// 送信に失敗したら、同じ障害のうちに次の失敗で送り直す。
func TestUSExposureAggregationNoticeRetriesAfterSendFailure(t *testing.T) {
	s, _, sent := haltTestServer(t)
	ctx := context.Background()
	s.cfg.OperatorNoticeEmail = "" // 宛先未設定＝送信失敗
	agg := wrapUSExposureAggregation(errors.New("db down"))
	s.noteUSExposureResult(ctx, agg)
	if len(sent()) != 0 {
		t.Fatal("no recipient: nothing should be sent")
	}
	s.cfg.OperatorNoticeEmail = "operator@example.com"
	s.noteUSExposureResult(ctx, agg)
	s.noteUSExposureResult(ctx, agg)
	if got := len(sent()); got != 1 {
		t.Fatalf("mails=%d, want 1 after the send recovers", got)
	}
}

// 露出期間の終了・未開始でも止まったことを1回だけ知らせ、理由を分ける。カウンタ以外の失敗では送らない。
func TestUSExposureWindowAndNotStartedNotify(t *testing.T) {
	s, pool, sent := haltTestServer(t)
	ctx := context.Background()

	// カウンタ以外の失敗（受付停止など）は通知しない。
	s.noteUSExposureResult(ctx, errCommerceCapacityFull)
	s.noteUSExposureResult(ctx, errUSExposureUserLimit)
	if len(sent()) != 0 {
		t.Fatalf("non-counter errors must not notify: %+v", sent())
	}

	_, err := s.claimUSExposureIntent(ctx, s.q, uuid.New(), "order-pre", time.Now())
	if !errors.Is(err, errUSExposureNotStarted) {
		t.Fatalf("err=%v, want not started", err)
	}
	s.noteUSExposureResult(ctx, err)
	s.noteUSExposureResult(ctx, err)
	if mails := sent(); len(mails) != 1 || !strings.Contains(mails[0].Text, "停止理由：露出期間の起点が未記録") {
		t.Fatalf("not started mails %+v", mails)
	}

	if _, err := pool.Exec(ctx, `UPDATE us_exposure_state SET started_at=now()-interval '169 hours' WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	_, err = s.claimUSExposureIntent(ctx, s.q, uuid.New(), "order-late", time.Now())
	if !errors.Is(err, errUSExposureWindow) {
		t.Fatalf("err=%v, want window", err)
	}
	s.noteUSExposureResult(ctx, err)
	s.noteUSExposureResult(ctx, err)
	mails := sent()
	if len(mails) != 2 || !strings.Contains(mails[1].Text, "停止理由：露出期間（168時間）の終了") ||
		!strings.Contains(mails[1].Text, "自動では再開しません") {
		t.Fatalf("window mails %+v", mails)
	}
}

// 6: 管理画面の表示に使う停止理由と解除の条件。
func TestUSExposureHaltState(t *testing.T) {
	now := time.Now()
	started := now.Add(-time.Hour)
	ended := now.Add(-169 * time.Hour)
	for _, tc := range []struct {
		state db.UsExposureState
		count int64
		want  string
	}{
		{db.UsExposureState{LimitCount: 10}, 0, usExposureHaltNotStarted},
		{db.UsExposureState{StartedAt: &ended, LimitCount: 10}, 0, usExposureHaltWindow},
		{db.UsExposureState{StartedAt: &started, LimitCount: 10}, 10, usExposureHaltLimit},
		{db.UsExposureState{StartedAt: &started, LimitCount: 10}, 9, ""},
		{db.UsExposureState{StartedAt: &started, LimitCount: 10}, 8, ""},
	} {
		if got := usExposureHaltState(tc.state, tc.count, now); got != tc.want {
			t.Fatalf("state %+v count %d: got %q want %q", tc.state, tc.count, got, tc.want)
		}
		if (usExposureReleaseCondition(tc.want) == "") != (tc.want == "") {
			t.Fatalf("release condition for %q", tc.want)
		}
	}
	if usExposureReleaseCondition(usExposureHaltAggregation) == "" {
		t.Fatal("aggregation release condition missing")
	}
}
