package httpx

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/claude"
	"github.com/hinata/track-talk/apps/api/internal/commerce"
	"github.com/hinata/track-talk/apps/api/internal/openai"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/migrate"
	"github.com/hinata/track-talk/apps/api/internal/stripe"
	"github.com/jackc/pgx/v5/pgxpool"
)

func exposureTestServer(t *testing.T) (*Server, *pgxpool.Pool) {
	t.Helper()
	dsn := testDBDSN(t)
	if err := migrate.Up(dsn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(context.Background()); err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	ctx := context.Background()
	for _, sql := range []string{
		`TRUNCATE us_exposure_intents, cost_events`,
		`UPDATE us_exposure_state SET started_at=NULL, warned_at=NULL, limit_count=10 WHERE id=1`,
		`UPDATE us_auto_cutoff_state SET active=false, trigger_kind='', reason='', activated_at=NULL WHERE id=1`,
	} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatalf("reset: %v", err)
		}
	}
	return &Server{pool: pool, q: db.New(pool)}, pool
}

func TestUSExposureCounter(t *testing.T) {
	s, pool := exposureTestServer(t)
	ctx := context.Background()
	now := time.Now().UTC()

	// 期間未開始（起点未記録）は止める（本体 #2067）。数えもしない。
	if _, err := s.claimUSExposureIntent(ctx, s.q, uuid.New(), "order-pre", now); !errors.Is(err, errUSExposureNotStarted) {
		t.Fatalf("pre-start claim err=%v, want not started", err)
	}
	w := httptest.NewRecorder()
	writeUSDCheckoutError(w, errUSExposureNotStarted)
	if w.Code != 409 || !strings.Contains(w.Body.String(), "us_launch_gate_closed") {
		t.Fatalf("pre-start response %d %s", w.Code, w.Body.String())
	}
	var count int64
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM us_exposure_intents`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("pre-start count=%d err=%v", count, err)
	}

	if _, err := pool.Exec(ctx, `UPDATE us_exposure_state SET started_at=$1 WHERE id=1`, now); err != nil {
		t.Fatal(err)
	}
	warns := 0
	for i := 1; i <= 10; i++ {
		warn, err := s.claimUSExposureIntent(ctx, s.q, uuid.New(), fmt.Sprintf("order-%d", i), now)
		if err != nil {
			t.Fatalf("claim %d: %v", i, err)
		}
		if warn {
			warns++
			if i != 8 {
				t.Fatalf("warn at %d, want 8", i)
			}
		}
	}
	if warns != 1 {
		t.Fatalf("warns=%d, want 1", warns)
	}
	// 11件目は止まる。既に数えた注文のリトライは通る。
	if _, err := s.claimUSExposureIntent(ctx, s.q, uuid.New(), "order-11", now); !errors.Is(err, errUSExposureLimit) {
		t.Fatalf("11th err=%v, want limit", err)
	}
	if _, err := s.claimUSExposureIntent(ctx, s.q, uuid.New(), "order-1", now); err != nil {
		t.Fatalf("retry counted order: %v", err)
	}
	// 168時間経過後は新規を止める。
	if _, err := pool.Exec(ctx, `TRUNCATE us_exposure_intents`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.claimUSExposureIntent(ctx, s.q, uuid.New(), "order-late", now.Add(168*time.Hour)); !errors.Is(err, errUSExposureWindow) {
		t.Fatalf("late err=%v, want window", err)
	}
}

func TestUSAutoCutoffByCost(t *testing.T) {
	s, _ := exposureTestServer(t)
	ctx := context.Background()

	if err := s.requireUSAutoCutoffOpen(ctx, s.q); err != nil {
		t.Fatalf("open before cutoff: %v", err)
	}
	s.recordCostEvent(ctx, "translation", 60)
	if err := s.requireUSAutoCutoffOpen(ctx, s.q); err != nil {
		t.Fatalf("60 yen should not cut off: %v", err)
	}
	s.recordCostEvent(ctx, "mail", 41)
	if err := s.requireUSAutoCutoffOpen(ctx, s.q); !errors.Is(err, errUSAutoCutoff) {
		t.Fatalf("101 yen err=%v, want cutoff", err)
	}
	if !s.translationCutoffActive(ctx) {
		t.Fatal("translation should stop on cost cutoff")
	}
	if _, err := s.q.ReleaseUSAutoCutoff(ctx, "operator"); err != nil {
		t.Fatal(err)
	}
	if err := s.requireUSAutoCutoffOpen(ctx, s.q); err != nil {
		t.Fatalf("after release: %v", err)
	}
}

func TestUSExposurePerUser(t *testing.T) {
	s, pool := exposureTestServer(t)
	ctx := context.Background()
	owner, other := uuid.New(), uuid.New()
	now := time.Now().UTC()
	if _, err := s.q.StartUSExposure(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	claim := func(user, id uuid.UUID) error {
		return s.tx(ctx, func(q *db.Queries) error {
			_, err := s.claimUSExposureIntent(ctx, q, user, id.String(), now)
			if err != nil {
				return err
			}
			_, err = createCommerceOrderQ(ctx, q, commerceOrderInput{OrderID: id.String(), UserID: user, CoachID: uuid.New(), Product: "standard", State: commerce.OrderInProgress, IsTest: commerce.No})
			return err
		})
	}
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{a, b} {
		if err := claim(owner, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := claim(owner, c); !errors.Is(err, errUSExposureUserLimit) {
		t.Fatalf("third %v", err)
	}
	w := httptest.NewRecorder()
	writeUSDCheckoutError(w, errUSExposureUserLimit)
	if w.Code != 409 || !strings.Contains(w.Body.String(), "us_exposure_user_limit") {
		t.Fatal(w.Body.String())
	}
	if n, err := s.q.CountUSExposureIntents(ctx); err != nil || n != 2 {
		t.Fatalf("count=%d %v", n, err)
	}
	if _, err := s.claimUSExposureIntent(ctx, s.q, owner, a.String(), now); err != nil {
		t.Fatal(err)
	}
	if err := claim(other, uuid.New()); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE commerce_orders SET paid_at=now() WHERE order_id=$1", a.String()); err != nil {
		t.Fatal(err)
	}
	if err := claim(owner, c); err != nil {
		t.Fatal(err)
	}
	users, err := s.q.ListUSExposureUsers(ctx)
	if err != nil || len(users) != 2 || users[0].UserID != owner || users[0].Unpaid != 2 || users[0].Paid != 1 {
		t.Fatalf("users %+v %v", users, err)
	}
	if err := s.q.ClearUSExposureIntents(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.q.StartUSExposure(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	if err := claim(owner, uuid.New()); err != nil {
		t.Fatal(err)
	}
}

// 同時に申し込まれても、件数は上限ちょうどで止まり、同じ注文の再送は数えない（本体 #2067）。
func TestUSExposureConcurrentClaims(t *testing.T) {
	s, pool := exposureTestServer(t)
	ctx := context.Background()
	now := time.Now().UTC()
	if _, err := s.q.StartUSExposure(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	other := 0
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			// 40件のうち10件は、先の注文と同じ注文番号の再送。
			order := fmt.Sprintf("order-%d", i%30)
			err := s.tx(ctx, func(q *db.Queries) error {
				_, err := s.claimUSExposureIntent(ctx, q, uuid.New(), order, now)
				return err
			})
			if err != nil && !errors.Is(err, errUSExposureLimit) {
				mu.Lock()
				other++
				mu.Unlock()
				t.Logf("claim %s: %v", order, err)
			}
		}(i)
	}
	wg.Wait()
	var n int64
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM us_exposure_intents`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 10 || other != 0 {
		t.Fatalf("intents=%d unexpected errors=%d, want 10 and 0", n, other)
	}
}

func TestClaudeUsageYen(t *testing.T) {
	cases := []struct {
		usage claude.Usage
		want  float64
	}{
		// Haiku の通常の入力（10万トークン以下）：入力1万 × $0.10、出力（考える分を含む）1万 × $0.50、× 200円（本体 #2073）。
		{claude.Usage{Model: "claude-haiku-5-5", InputTokens: 10_000, OutputTokens: 10_000}, (10_000*0.10 + 10_000*0.50) / 1_000_000 * 200},
		// ちょうど10万トークンまでは通常の単価。
		{claude.Usage{Model: "claude-haiku-5-5", InputTokens: 100_000}, 100_000 * 0.10 / 1_000_000 * 200},
		// 10万トークンを超える入力の呼び出しは、入力・出力とも長い入力の単価。
		{claude.Usage{Model: "claude-haiku-5-5", InputTokens: 1_000_000, OutputTokens: 100_000}, (1_000_000*0.50 + 100_000*2.50) / 1_000_000 * 200},
		{claude.Usage{Model: "claude-opus-5-5", InputTokens: 1000, OutputTokens: 1000}, (1000*4.0 + 1000*20.0) / 1_000_000 * 200},
		// 表にないモデルは最高単価。
		{claude.Usage{Model: "claude-unknown", InputTokens: 1000, OutputTokens: 1000}, (1000*10.0 + 1000*50.0) / 1_000_000 * 200},
	}
	for _, c := range cases {
		if got := claudeUsageYen(c.usage); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("%+v: got %v want %v", c.usage, got, c.want)
		}
	}
}

// 応答が拒否でも、使ったトークン数で費用を記録して遮断する（本体 #2067）。
func TestClaudeUsageRecordedOnRefusal(t *testing.T) {
	s, pool := exposureTestServer(t)
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"msg_1","type":"message","role":"assistant","model":"claude-unknown","content":[],"stop_reason":"refusal","usage":{"input_tokens":100000,"output_tokens":100000}}`))
	}))
	defer srv.Close()
	ai := claude.Client{Key: "test", MaxTokens: 100, Endpoint: srv.URL, OnUsage: s.recordClaudeUsage}
	if _, err := ai.GenerateJSON(ctx, "x", map[string]any{"type": "object"}); !errors.Is(err, claude.ErrRefusal) {
		t.Fatalf("err=%v, want refusal", err)
	}
	var n int64
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM cost_events WHERE kind='translation'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("cost events=%d err=%v", n, err)
	}
	// (0.1×$10 + 0.1×$50) × 200円 = 1,200円 → 上限100円を超えて遮断。
	if err := s.requireUSAutoCutoffOpen(ctx, s.q); !errors.Is(err, errUSAutoCutoff) {
		t.Fatalf("err=%v, want cutoff", err)
	}
}

// 翻訳（OpenAI）の費用換算。Terra は入力 $1・出力 $5（2026-12-23 確認）、× 200円。
// 入力はキャッシュ分も割引なしで数え、推論トークンは出力として数える（過小にしない）。
func TestOpenAIUsageYen(t *testing.T) {
	cases := []struct {
		usage openai.Usage
		want  float64
	}{
		{openai.Usage{Model: "gpt-6.1-terra", InputTokens: 10_000, OutputTokens: 10_000}, (10_000*1.0 + 10_000*5.0) / 1_000_000 * 200},
		// 応答のモデル名は日付付きスナップショットで返ることがある。
		{openai.Usage{Model: "gpt-6.1-terra-2026-12-01", InputTokens: 1000, OutputTokens: 1000}, (1000*1.0 + 1000*5.0) / 1_000_000 * 200},
		// キャッシュ入力も入力の単価で数える（キャッシュ書き込みの別料金を取りこぼさない）。
		{openai.Usage{Model: "gpt-6.1-terra", InputTokens: 10_000, CachedInputTokens: 9_000}, 10_000 * 1.0 / 1_000_000 * 200},
		// 推論トークンが出力の内数を超えて報告されても、多い方で数える。
		{openai.Usage{Model: "gpt-6.1-terra", OutputTokens: 100, ReasoningTokens: 1000}, 1000 * 5.0 / 1_000_000 * 200},
		// 表にないモデル（TRANSLATION_MODEL の上書きなど）は高い単価。
		{openai.Usage{Model: "gpt-unknown", InputTokens: 1000, OutputTokens: 1000}, (1000*10.0 + 1000*50.0) / 1_000_000 * 200},
	}
	for _, c := range cases {
		if got := openaiUsageYen(c.usage); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("%+v: got %v want %v", c.usage, got, c.want)
		}
	}
}

// 翻訳（OpenAI）の応答が拒否でも、使ったトークン数で費用を記録し、上限超えで遮断する。
// 遮断後は翻訳の呼び出し自体が止まる（新しい経路でも自動遮断が効く）。
func TestOpenAIUsageRecordedAndCutoff(t *testing.T) {
	s, pool := exposureTestServer(t)
	ctx := context.Background()
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"gpt-6.1-terra","status":"completed","output":[{"type":"message","content":[{"type":"refusal","refusal":"no"}]}],"usage":{"input_tokens":100000,"output_tokens":100000}}`))
	}))
	defer srv.Close()
	s.cfg.OpenAIAPIKey = "test"
	s.translator = openai.Client{Key: "test", MaxOutputTokens: 100, Endpoint: srv.URL, OnUsage: s.recordOpenAIUsage}
	if _, err := s.callCoachingTranslation(ctx, "x", map[string]any{"type": "object"}); !errors.Is(err, openai.ErrRefusal) {
		t.Fatalf("err=%v, want refusal", err)
	}
	var n int64
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM cost_events WHERE kind='translation'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("cost events=%d err=%v", n, err)
	}
	// (0.1×$1 + 0.1×$5) × 200円 = 120円 → 上限100円を超えて遮断。
	if err := s.requireUSAutoCutoffOpen(ctx, s.q); !errors.Is(err, errUSAutoCutoff) {
		t.Fatalf("err=%v, want cutoff", err)
	}
	if _, err := s.callCoachingTranslation(ctx, "x", map[string]any{"type": "object"}); !errors.Is(err, errTranslationCutoff) || calls != 1 {
		t.Fatalf("after cutoff err=%v calls=%d, want cutoff without calling", err, calls)
	}
}

// 費用を記録できなければ、遮断する側に倒す（本体 #2067）。
func TestCostCutoffWhenRecordFails(t *testing.T) {
	s, _ := exposureTestServer(t)
	ctx := context.Background()
	// 種類の制約に反する記録は失敗する。
	s.recordCostEvent(ctx, "unknown-kind", 1)
	if err := s.requireUSAutoCutoffOpen(ctx, s.q); !errors.Is(err, errUSAutoCutoff) {
		t.Fatalf("err=%v, want cutoff", err)
	}
	state, err := s.q.GetUSAutoCutoffState(ctx)
	if err != nil || state.TriggerKind != "cost_anomaly" || !strings.Contains(state.Reason, "計測できません") {
		t.Fatalf("state=%+v err=%v", state, err)
	}
}

// 支払い画面の失効が確定した未払い注文の意図は解放され、支払済みは残る（本体 #2179）。
func TestUSExposureReleaseOnExpiry(t *testing.T) {
	s, pool := exposureTestServer(t)
	ctx := context.Background()
	owner := uuid.New()
	now := time.Now().UTC()
	if _, err := s.q.StartUSExposure(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	// 注文・Checkout行・意図を1件作る。checkoutID が空なら Session 未作成の形。
	makeOrder := func(checkoutID string, paid bool) string {
		id := uuid.New()
		err := s.tx(ctx, func(q *db.Queries) error {
			if _, err := s.claimUSExposureIntent(ctx, q, owner, id.String(), now); err != nil {
				return err
			}
			if _, err := createCommerceOrderQ(ctx, q, commerceOrderInput{OrderID: id.String(), UserID: owner, CoachID: uuid.New(), Product: "standard", State: commerce.OrderUndeclared, IsTest: commerce.No}); err != nil {
				return err
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		var checkout any
		if checkoutID != "" {
			checkout = checkoutID
		}
		if _, err := pool.Exec(ctx, `INSERT INTO commerce_us_checkouts
				(order_id, request_digest, application, video_public_ids, billing_state, billing_zip,
				 declared_state, price_cents, coupon_cents, tax_cents, total_cents, rate_bps,
				 checkout_id, language, reserved_until, stripe_expires_at)
				VALUES ($1, decode(repeat('00',32),'hex'), '{}', ARRAY['v1'], 'KY', '40201',
				 'KY', 10000, 0, 0, 10000, 0, $2, 'en', now(), now()+interval '32 minutes')`, id.String(), checkout); err != nil {
			t.Fatal(err)
		}
		if paid {
			if _, err := pool.Exec(ctx, `UPDATE commerce_orders SET paid_at=now() WHERE order_id=$1`, id.String()); err != nil {
				t.Fatal(err)
			}
		}
		return id.String()
	}
	count := func() int64 {
		n, err := s.q.CountUSExposureIntents(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	expired := func(orderID, sessionID string) {
		t.Helper()
		sess := stripe.CheckoutSession{ID: sessionID, Status: "expired", PaymentStatus: "unpaid",
			ClientReferenceID: orderID, Metadata: map[string]string{"kind": usdCheckoutKind, "order_id": orderID}}
		if err := s.failUSDCheckout(ctx, sess); err != nil {
			t.Fatal(err)
		}
	}

	// 未払い2件で利用者上限に達する。失効前は数える。
	sessA := "cs_exp_a_" + uuid.NewString()[:8]
	a := makeOrder(sessA, false)
	sessB := "cs_exp_b_" + uuid.NewString()[:8]
	b := makeOrder(sessB, false)
	if err := s.tx(ctx, func(q *db.Queries) error {
		_, err := s.claimUSExposureIntent(ctx, q, owner, uuid.NewString(), now)
		return err
	}); !errors.Is(err, errUSExposureUserLimit) {
		t.Fatalf("third claim err=%v, want user limit", err)
	}
	// 失効Webhookで1件減り、同じ利用者が再度申し込める。
	expired(a, sessA)
	if n := count(); n != 1 {
		t.Fatalf("after expiry count=%d, want 1", n)
	}
	sessC := "cs_exp_c_" + uuid.NewString()[:8]
	c := makeOrder(sessC, false)
	if n := count(); n != 2 {
		t.Fatalf("after re-claim count=%d, want 2", n)
	}
	// 同じ失効イベントの再送では二重に減らない。
	expired(a, sessA)
	if n := count(); n != 2 {
		t.Fatalf("after duplicate expiry count=%d, want 2", n)
	}
	// 遅延解放（Session未作成の失効）でも減る。
	expired(c, sessC)
	d := makeOrder("", false)
	if n := count(); n != 2 {
		t.Fatalf("before delayed release count=%d, want 2", n)
	}
	if ok, err := s.canReleaseExpiredUSDHold(ctx, s.q, d); err != nil || !ok {
		t.Fatalf("canRelease ok=%v err=%v", ok, err)
	}
	if n := count(); n != 1 {
		t.Fatalf("after delayed release count=%d, want 1", n)
	}
	// 支払済み注文の意図は失効イベントでも解放処理でも減らない。
	if _, err := pool.Exec(ctx, `UPDATE commerce_orders SET paid_at=now() WHERE order_id=$1`, b); err != nil {
		t.Fatal(err)
	}
	expired(b, sessB)
	if _, err := pool.Exec(ctx, `UPDATE commerce_us_checkouts SET closed_at=now() WHERE order_id=$1`, b); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.canReleaseExpiredUSDHold(ctx, s.q, b); err != nil || !ok {
		t.Fatalf("canRelease paid ok=%v err=%v", ok, err)
	}
	if n := count(); n != 1 {
		t.Fatalf("paid intent released: count=%d, want 1", n)
	}
}

// 全体上限到達後に未払いが失効すると新規申込みが再び通る（本体 #2179）。
func TestUSExposureReleaseAfterLimit(t *testing.T) {
	s, pool := exposureTestServer(t)
	ctx := context.Background()
	now := time.Now().UTC()
	if _, err := pool.Exec(ctx, `UPDATE us_exposure_state SET started_at=$1, limit_count=2 WHERE id=1`, now); err != nil {
		t.Fatal(err)
	}
	makeOrder := func() string {
		id := uuid.New()
		err := s.tx(ctx, func(q *db.Queries) error {
			if _, err := s.claimUSExposureIntent(ctx, q, uuid.New(), id.String(), now); err != nil {
				return err
			}
			_, err := createCommerceOrderQ(ctx, q, commerceOrderInput{OrderID: id.String(), UserID: uuid.New(), CoachID: uuid.New(), Product: "standard", State: commerce.OrderUndeclared, IsTest: commerce.No})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return id.String()
	}
	first := makeOrder()
	makeOrder()
	if _, err := s.claimUSExposureIntent(ctx, s.q, uuid.New(), uuid.NewString(), now); !errors.Is(err, errUSExposureLimit) {
		t.Fatalf("over limit err=%v, want limit", err)
	}
	// 失効確定（Checkout行なしの注文は解放クエリの対象外のため、行を作って失効させる）。
	sessLimit := "cs_limit_" + uuid.NewString()[:8]
	if _, err := pool.Exec(ctx, `INSERT INTO commerce_us_checkouts
		(order_id, request_digest, application, video_public_ids, billing_state, billing_zip,
		 declared_state, price_cents, coupon_cents, tax_cents, total_cents, rate_bps,
		 checkout_id, language, reserved_until, stripe_expires_at)
		VALUES ($1, decode(repeat('00',32),'hex'), '{}', ARRAY['v1'], 'KY', '40201',
		 'KY', 10000, 0, 0, 10000, 0, $2, 'en', now(), now()+interval '32 minutes')`, first, sessLimit); err != nil {
		t.Fatal(err)
	}
	sess := stripe.CheckoutSession{ID: sessLimit, Status: "expired", PaymentStatus: "unpaid",
		ClientReferenceID: first, Metadata: map[string]string{"kind": usdCheckoutKind, "order_id": first}}
	if err := s.failUSDCheckout(ctx, sess); err != nil {
		t.Fatal(err)
	}
	makeOrder()
}
