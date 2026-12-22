package httpx_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/jackc/pgx/v5"
)

// 運営者通知の宛先。公開ページ掲載のサポート用アドレスで、実装側の定数と同じ。
const operatorNoticeTo = testOperatorNoticeTo

// operatorMailCount は、そのテストまでに運営者宛てに届いたメールの数。
// testOutbox はテスト全体で共有されるため、差分で数える。
func operatorMailCount() int {
	testOutboxMu.Lock()
	defer testOutboxMu.Unlock()
	n := 0
	for _, m := range testOutbox {
		if len(m.To) == 1 && m.To[0] == operatorNoticeTo {
			n++
		}
	}
	return n
}

func lastOperatorMail(t *testing.T) sentMail {
	t.Helper()
	testOutboxMu.Lock()
	defer testOutboxMu.Unlock()
	for i := len(testOutbox) - 1; i >= 0; i-- {
		if m := testOutbox[i]; len(m.To) == 1 && m.To[0] == operatorNoticeTo {
			return m
		}
	}
	t.Fatal("no mail to operator")
	return sentMail{}
}

func captureOperatorLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

// コーチの自力応募は閉じた（本体 #1202）。POST /v1/coach/applications は 409 を返し、運営者通知も送らない。
func TestCoachApplicationClosedSendsNoOperatorNotice(t *testing.T) {
	h := setup(t)
	applicant := uuid.New()
	ta := token(t, applicant)
	before := operatorMailCount()

	rec := doJSON(t, h, http.MethodPost, "/v1/coach/applications", ta, coachApplicationBody())
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"coach_applications_closed"`) {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	if got := operatorMailCount() - before; got != 0 {
		t.Fatalf("mails after closed apply = %d, want 0", got)
	}
}

// 問い合わせは送信元3種で各1通。本文に問い合わせ本文を含まず、連絡先は入力がある場合だけ載る。
// 運営者通知は15分集約される（本体 #1963）ため、送信元ごとに新しいサーバーで確かめる。
func TestInquiryNotifiesOperator(t *testing.T) {
	cases := []struct {
		source    string
		category  string
		subject   string
		body      string
		email     string
		wantEmail bool
	}{
		{source: "contact", category: "bug", subject: "不具合の件名", body: "問い合わせ本文その1-含めてはいけない", email: "contact-user@example.com", wantEmail: true},
		{source: "feedback", category: "request", subject: "要望の件名", body: "問い合わせ本文その2-含めてはいけない"},
		{source: "product_request", category: "other", subject: "相談の件名", body: "問い合わせ本文その3-含めてはいけない"},
	}
	for _, tc := range cases {
		h := setup(t)
		user := uuid.New()
		tu := tokenWithProfile(t, user, "合成利用者", true)
		before := operatorMailCount()
		req := map[string]string{
			"category": tc.category, "subject": tc.subject, "body": tc.body, "source": tc.source,
		}
		if tc.email != "" {
			req["email"] = tc.email
		}
		rec := doJSON(t, h, http.MethodPost, "/v1/me/inquiries", tu, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create %s %d %s", tc.source, rec.Code, rec.Body.String())
		}
		if got := operatorMailCount() - before; got != 1 {
			t.Fatalf("source %s mails = %d, want 1", tc.source, got)
		}
		m := lastOperatorMail(t)
		if m.Subject != "お問い合わせがありました" {
			t.Fatalf("source %s subject %q", tc.source, m.Subject)
		}
		for _, want := range []string{tc.source, tc.category, tc.subject, "ユーザーID：" + user.String(), "JST", "/admin"} {
			if !strings.Contains(m.Text, want) {
				t.Fatalf("source %s mail missing %q: %q", tc.source, want, m.Text)
			}
		}
		if strings.Contains(m.Text, tc.body) {
			t.Fatalf("source %s mail contains inquiry body: %q", tc.source, m.Text)
		}
		if tc.wantEmail {
			if !strings.Contains(m.Text, tc.email) {
				t.Fatalf("contact mail missing email: %q", m.Text)
			}
		} else if strings.Contains(m.Text, "@") {
			t.Fatalf("source %s mail has unexpected email: %q", tc.source, m.Text)
		}
	}
}

// メール未設定・送信失敗でも応募・問い合わせは成功し、ログに本文・連絡先が出ない。
func TestOperatorNoticeFailureKeepsSaveWithoutLeak(t *testing.T) {
	const contactEmail = "leak-check-624@example.com"
	const inquiryBody = "漏えい確認の問い合わせ本文624"
	const achievements = "漏えい確認の実績文624"

	run := func(t *testing.T, h http.Handler) *bytes.Buffer {
		t.Helper()
		logs := captureOperatorLogs(t)
		before := operatorMailCount()
		applicant := uuid.New()
		ta := token(t, applicant)
		apply := coachApplicationBody()
		apply["achievements"] = achievements
		if rec := applyCoach(t, h, ta, apply); rec.Code != http.StatusOK {
			t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
		}
		user := uuid.New()
		tu := tokenWithProfile(t, user, "漏えい確認利用者", true)
		rec := doJSON(t, h, http.MethodPost, "/v1/me/inquiries", tu, map[string]string{
			"category": "account", "subject": "漏えい確認の件名", "body": inquiryBody, "source": "contact", "email": contactEmail,
		})
		if rec.Code != http.StatusCreated {
			t.Fatalf("create %d %s", rec.Code, rec.Body.String())
		}
		if got := operatorMailCount() - before; got != 0 {
			t.Fatalf("mails = %d, want 0", got)
		}
		if !strings.Contains(logs.String(), "operator notice mail failed") {
			t.Fatalf("no failure warn in logs: %q", logs.String())
		}
		for _, leak := range []string{inquiryBody, achievements, contactEmail} {
			if strings.Contains(logs.String(), leak) {
				t.Fatalf("log leaks %q: %q", leak, logs.String())
			}
		}
		return logs
	}

	// メール未設定でも保存は成功する。
	h := setupConfig(t, func(cfg *config.Config) { cfg.ResendAPIKey = "" })
	run(t, h)

	// 送信に失敗しても保存は成功する。
	h = setup(t)
	testMailDown.Store(true)
	defer testMailDown.Store(false)
	run(t, h)
	testMailDown.Store(false)

	// 宛先（OPERATOR_NOTICE_EMAIL）が未設定・設定例のままでも保存は成功し、送らずに失敗としてログに残す（本体 #2180）。
	for _, to := range []string{"", "your-address@gmail.com"} {
		h = setupConfig(t, func(cfg *config.Config) { cfg.OperatorNoticeEmail = to })
		run(t, h)
	}
}

// 本体 #2180: 運営者通知の宛先は設定値で、コードの固定値ではない。設定した宛先にだけ届き、
// 送信失敗のログ・応答に宛先の値は出ない。
func TestOperatorNoticeRecipientFromConfig(t *testing.T) {
	to := "operator-" + uuid.NewString() + "@example.com"
	h := setupConfig(t, func(cfg *config.Config) { cfg.OperatorNoticeEmail = "  " + to + " " })
	user := uuid.New()
	tu := tokenWithProfile(t, user, "合成利用者", true)
	countTo := func(addr string) int {
		testOutboxMu.Lock()
		defer testOutboxMu.Unlock()
		n := 0
		for _, m := range testOutbox {
			if len(m.To) == 1 && m.To[0] == addr {
				n++
			}
		}
		return n
	}
	beforeDefault := countTo(testOperatorNoticeTo)
	rec := doJSON(t, h, http.MethodPost, "/v1/me/inquiries", tu, map[string]string{
		"category": "bug", "subject": "宛先確認", "body": "本文", "source": "feedback",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	if n := countTo(to); n != 1 {
		t.Fatalf("mails to configured recipient = %d, want 1", n)
	}
	if n := countTo(testOperatorNoticeTo) - beforeDefault; n != 0 {
		t.Fatalf("mails to other recipient = %d, want 0", n)
	}

	logs := captureOperatorLogs(t)
	testMailDown.Store(true)
	// 問い合わせは集約窓に入るので、失敗の確認は新しいサーバー（集約窓が空）で行う。
	h = setupConfig(t, func(cfg *config.Config) { cfg.OperatorNoticeEmail = to })
	tu = tokenWithProfile(t, uuid.New(), "合成利用者2", true)
	rec = doJSON(t, h, http.MethodPost, "/v1/me/inquiries", tu, map[string]string{
		"category": "bug", "subject": "宛先確認2", "body": "本文", "source": "feedback",
	})
	testMailDown.Store(false)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create on failure %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(logs.String(), "operator notice mail failed") {
		t.Fatalf("no failure log: %q", logs.String())
	}
	if strings.Contains(logs.String(), to) || strings.Contains(rec.Body.String(), to) {
		t.Fatalf("recipient leaked: log=%q body=%q", logs.String(), rec.Body.String())
	}
}

// tickOperatorNotice は tick を1回回し、成功を確かめる。
func tickOperatorNotice(t *testing.T, h http.Handler) {
	t.Helper()
	if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK {
		t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
	}
}

// 価格申請は申請から10分後に運営者へ1通送る。上書きでタイマーはリセットされ、
// 承認・取下げ済みは送らない。非JPYは基準額と円換算を併記する。
func TestCoachPriceOperatorNoticeAfter10Minutes(t *testing.T) {
	h, _ := setupStripeConfig(t, func(cfg *config.Config) { cfg.CoachingTickSecret = "tick-secret" })
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	before := operatorMailCount()

	apply := func(plan string, body map[string]any) {
		t.Helper()
		if rec := doJSON(t, h, http.MethodPut, "/v1/coach/me/prices/"+plan, tc, body); rec.Code != http.StatusOK {
			t.Fatalf("apply %s %d %s", plan, rec.Code, rec.Body.String())
		}
	}
	backdate := func(plan string) {
		t.Helper()
		execSQLArgs(t, `UPDATE coach_price_applications SET updated_at = now() - interval '11 minutes'
			WHERE coach_id = $1 AND plan = $2 AND status = 'pending'`, coach, plan)
	}

	// 申請直後は送られない。10分経過後のtickで1通、再tickで増えない。
	apply("standard", map[string]any{"price_yen": 1500})
	tickOperatorNotice(t, h)
	if got := operatorMailCount() - before; got != 0 {
		t.Fatalf("mails right after apply = %d, want 0", got)
	}
	backdate("standard")
	tickOperatorNotice(t, h)
	if got := operatorMailCount() - before; got != 1 {
		t.Fatalf("mails after 10 minutes = %d, want 1", got)
	}
	m := lastOperatorMail(t)
	if m.Subject != "コーチから価格申請がありました" {
		t.Fatalf("subject %q", m.Subject)
	}
	for _, want := range []string{"テストコーチ", "スタンダード", "¥1,500", "/admin/coaching/prices", "JST"} {
		if !strings.Contains(m.Text, want) {
			t.Fatalf("mail missing %q: %q", want, m.Text)
		}
	}
	tickOperatorNotice(t, h)
	if got := operatorMailCount() - before; got != 1 {
		t.Fatalf("mails after second tick = %d, want 1", got)
	}

	// 上書き申請で印がリセットされ、再度10分たつと新しい金額でもう1通送る。
	apply("standard", map[string]any{"price_yen": 2000})
	tickOperatorNotice(t, h)
	if got := operatorMailCount() - before; got != 1 {
		t.Fatalf("mails right after overwrite = %d, want 1", got)
	}
	backdate("standard")
	tickOperatorNotice(t, h)
	if got := operatorMailCount() - before; got != 2 {
		t.Fatalf("mails after overwrite + 10 minutes = %d, want 2", got)
	}
	if m := lastOperatorMail(t); !strings.Contains(m.Text, "¥2,000") {
		t.Fatalf("overwrite mail missing new amount: %q", m.Text)
	}

	// 承認済み（pendingでない）申請は送らない。
	approveCoachPrice(t, h, admin, pendingPriceID(t, h, admin, coach, "standard"))
	execSQLArgs(t, `UPDATE coach_price_applications SET updated_at = now() - interval '11 minutes',
		operator_notice_sent_at = NULL WHERE coach_id = $1 AND plan = 'standard'`, coach)
	tickOperatorNotice(t, h)
	if got := operatorMailCount() - before; got != 2 {
		t.Fatalf("mails after approved application due = %d, want 2", got)
	}

	// 取下げ済みも送らない。
	apply("standard", map[string]any{"price_yen": 2500})
	if rec := doJSON(t, h, http.MethodPost, "/v1/coach/me/prices/standard/withdraw", tc, nil); rec.Code != http.StatusOK {
		t.Fatalf("withdraw %d %s", rec.Code, rec.Body.String())
	}
	execSQLArgs(t, `UPDATE coach_price_applications SET updated_at = now() - interval '11 minutes'
		WHERE coach_id = $1 AND plan = 'standard' AND status = 'withdrawn'`, coach)
	tickOperatorNotice(t, h)
	if got := operatorMailCount() - before; got != 2 {
		t.Fatalf("mails after withdrawn application due = %d, want 2", got)
	}

	// 非JPY（USD）は基準額と円換算（申請時）を併記する。
	execSQL(t, `UPDATE monthly_price_rate_state SET usd_jpy_micros=160000000,gbp_jpy_micros=210000000`)
	apply("premium", map[string]any{"base_currency": "USD", "base_amount": "50"})
	backdate("premium")
	tickOperatorNotice(t, h)
	if got := operatorMailCount() - before; got != 3 {
		t.Fatalf("mails after USD application due = %d, want 3", got)
	}
	m = lastOperatorMail(t)
	for _, want := range []string{"プレミアム", "$50.00", "円換算（申請時）¥8,000"} {
		if !strings.Contains(m.Text, want) {
			t.Fatalf("USD mail missing %q: %q", want, m.Text)
		}
	}
}

// 支払い完了は申込から1時間後、30分ごとの判定（分が00/30のtick）で運営者へ1通送る。
// 未払いの申込は送らず、相談文は入れない（運営者決定 2026-12-22）。
func TestReviewOperatorNoticeAfter1HourEvery30Minutes(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 15, 0, 0, time.UTC)
	h := setupConfig(t, func(cfg *config.Config) {
		cfg.CoachingTickSecret = "tick-secret"
		cfg.Clock = func() time.Time { return now }
	})
	before := operatorMailCount()
	created := time.Now().Add(-61 * time.Minute)
	due := time.Now().Add(47 * time.Hour)
	// premium: 指名あり・クーポン割引あり・返却済み。standard: 指名なし・未払い。
	premiumID := uuid.New()
	actionSeed(t, `INSERT INTO review_requests
		(id, requester_id, tier, event, focus, question, due_at, status, created_at,
		 plan, base_price_yen, coupon_discount_yen, requested_coach_name)
		VALUES ($4, $1, 'coach', '100m', '{}', '相談文-入れてはいけない', $2, 'returned', $3,
		 'premium', 5000, 1000, '指名コーチ')`, uuid.New(), due, created, premiumID)
	// premium は支払い完了（captured）、standard は未払い（pending のみ）。
	actionSeed(t, `INSERT INTO review_payments
		(id, request_id, method, amount_yen, checkout_session_id, checkout_url, session_expires_at, payment_intent_id, status, authorized_at, captured_at)
		VALUES (gen_random_uuid(), $1, 'card', 4000, 'cs_paid_notice', 'https://test.invalid', now() + interval '1 hour', 'pi_paid_notice', 'captured', $2, $2)`, premiumID, created)
	actionSeed(t, `INSERT INTO review_requests
		(id, requester_id, tier, event, focus, question, due_at, status, created_at,
		 plan, base_price_yen, coupon_discount_yen, requested_coach_name)
		VALUES (gen_random_uuid(), $1, 'coach', '100m', '{}', '相談文-入れてはいけない', $2, 'awaiting_payment', $3,
		 'standard', 1500, 0, '')`, uuid.New(), due, created)

	// 判定分（00/30）でないtickでは、1時間たっていても送らない。
	tickOperatorNotice(t, h)
	if got := operatorMailCount() - before; got != 0 {
		t.Fatalf("mails at minute 15 = %d, want 0", got)
	}
	// 判定分のtickで支払い完了の1件だけ送る。未払いは送らない。再tickで増えない。
	now = time.Date(2026, 12, 17, 12, 30, 0, 0, time.UTC)
	tickOperatorNotice(t, h)
	if got := operatorMailCount() - before; got != 1 {
		t.Fatalf("mails at minute 30 = %d, want 1", got)
	}
	tickOperatorNotice(t, h)
	if got := operatorMailCount() - before; got != 1 {
		t.Fatalf("mails after second tick = %d, want 1", got)
	}

	testOutboxMu.Lock()
	var recent []sentMail
	for i := len(testOutbox) - 1; i >= 0 && len(recent) < 1; i-- {
		if m := testOutbox[i]; len(m.To) == 1 && m.To[0] == operatorNoticeTo {
			recent = append([]sentMail{m}, recent...)
		}
	}
	testOutboxMu.Unlock()
	joined := ""
	for _, m := range recent {
		if m.Subject != "支払いが完了しました" {
			t.Fatalf("subject %q", m.Subject)
		}
		joined += m.Text + "\n"
	}
	for _, want := range []string{
		"支払いが完了しました。", "プレミアム", "指名コーチ", "¥4,000", "価格 ¥5,000", "クーポン割引 -¥1,000", "状態：支払い完了",
		"JST", "/admin",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("mails missing %q: %q", want, joined)
		}
	}
	if strings.Contains(joined, "相談文-入れてはいけない") {
		t.Fatalf("mail contains question text: %q", joined)
	}
	if strings.Contains(joined, "スタンダード") || strings.Contains(joined, "awaiting_payment") {
		t.Fatalf("mail contains unpaid request: %q", joined)
	}
}

// 招待受諾時の希望価格はコーチ応募メールに載り、価格申請メールは別に送られない。
func TestCoachInviteDesiredPricesInApplicationNotice(t *testing.T) {
	var deleted []string
	fakeInviteCloud(t, &deleted)
	h := setupConfig(t, func(cfg *config.Config) { cfg.CoachingTickSecret = "tick-secret" })
	tadmin := adminToken(t, h)
	body := inviteBody(signInvitePhoto(t, h, tadmin))
	body["desired_standard_price_yen"] = 3000
	body["desired_premium_price_yen"] = 5000
	code := createInvite(t, h, tadmin, body)

	before := operatorMailCount()
	user := uuid.New()
	if rec := useInvite(t, h, token(t, user), code); rec.Code != http.StatusOK {
		t.Fatalf("use invite %d %s", rec.Code, rec.Body.String())
	}
	if got := operatorMailCount() - before; got != 1 {
		t.Fatalf("mails after invite use = %d, want 1", got)
	}
	m := lastOperatorMail(t)
	if m.Subject != "コーチ応募がありました" {
		t.Fatalf("subject %q", m.Subject)
	}
	for _, want := range []string{"希望価格（スタンダード）：¥3,000", "希望価格（プレミアム）：¥5,000"} {
		if !strings.Contains(m.Text, want) {
			t.Fatalf("mail missing %q: %q", want, m.Text)
		}
	}
	// 希望価格の申請（source='coach_apply'）は10分たっても別メールを送らない。
	execSQLArgs(t, `UPDATE coach_price_applications SET updated_at = now() - interval '11 minutes'
		WHERE coach_id = $1`, user)
	tickOperatorNotice(t, h)
	if got := operatorMailCount() - before; got != 1 {
		t.Fatalf("mails after coach_apply due = %d, want 1", got)
	}
}

// migration 000274 の backfill: 適用時点で既に期限を過ぎた既存行は通知済みとして埋まり、
// 期限前の既存行は NULL のまま残る。down / up をトランザクションの中で試して戻す。
func TestOperatorNoticeMigrationBackfill(t *testing.T) {
	h, _ := setupStripeConfig(t, nil)
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("exec %q: %v", sql, err)
		}
	}
	file := func(direction string) string {
		t.Helper()
		src, err := os.ReadFile("../../migrations/000274_operator_notice_sent_at." + direction + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		return string(src)
	}
	oldPrice, newPrice := uuid.New(), uuid.New()
	exec(`INSERT INTO coach_price_applications (id, coach_id, plan, price_yen, source, status, updated_at)
		VALUES ($1, $2, 'standard', 1000, 'price', 'pending', now() - interval '11 minutes'),
		       ($3, $2, 'premium', 5000, 'price', 'pending', now() - interval '5 minutes')`,
		oldPrice, coach, newPrice)
	oldReview, newReview := uuid.New(), uuid.New()
	exec(`INSERT INTO review_requests (id, requester_id, tier, event, focus, question, due_at, status, created_at)
		VALUES ($1, $3, 'coach', '100m', '{}', 'q', now() + interval '47 hours', 'queued', now() - interval '61 minutes'),
		       ($2, $3, 'coach', '100m', '{}', 'q', now() + interval '47 hours', 'queued', now() - interval '30 minutes')`,
		oldReview, newReview, coach)

	exec(file("down"))
	exec(file("up"))

	sentAt := func(table string, id uuid.UUID) *time.Time {
		t.Helper()
		var at *time.Time
		if err := tx.QueryRow(ctx, "SELECT operator_notice_sent_at FROM "+table+" WHERE id = $1", id).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	if sentAt("coach_price_applications", oldPrice) == nil {
		t.Fatal("old price application not backfilled")
	}
	if sentAt("coach_price_applications", newPrice) != nil {
		t.Fatal("new price application backfilled, want NULL")
	}
	if sentAt("review_requests", oldReview) == nil {
		t.Fatal("old review request not backfilled")
	}
	if sentAt("review_requests", newReview) != nil {
		t.Fatal("new review request backfilled, want NULL")
	}
}

// チャージバックは運営者へメールでも知らせる。再送では二重に送らず、
// カード情報・個人情報（payment_intent 等）は本文に入れない。期限が読めなければ不明と書く。
func TestDisputeNotifiesOperatorByMail(t *testing.T) {
	h, _ := setupStripe(t)
	before := operatorMailCount()
	due := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC).Unix()
	dispute := func(id string, withDue bool) {
		t.Helper()
		obj := map[string]any{
			"id": id, "amount": 5000, "currency": "jpy", "reason": "fraudulent",
			"payment_intent": "pi_notice_secret", "created": time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC).Unix(),
		}
		if withDue {
			obj["evidence_details"] = map[string]any{"due_by": due, "has_evidence": false}
		}
		if rec := stripeWebhook(t, h, testWebhookSecret, "charge.dispute.created", obj); rec.Code != http.StatusOK {
			t.Fatalf("dispute %s %d %s", id, rec.Code, rec.Body.String())
		}
	}
	// 異議の記録はテスト間で残るため、ID は実行ごとに変える。
	suffix := uuid.NewString()[:8]
	dispute("dp_notice_1_"+suffix, true)
	if got := operatorMailCount() - before; got != 1 {
		t.Fatalf("mails after dispute = %d, want 1", got)
	}
	mail := lastOperatorMail(t)
	if mail.Subject != "支払いに異議が申し立てられました" {
		t.Fatalf("subject %q", mail.Subject)
	}
	body := mail.Text
	for _, want := range []string{"¥5,000", "fraudulent", "2026-12-20 09:00:00 JST", "2026-12-17 09:00:00 JST", "/admin"} {
		if !strings.Contains(body, want) {
			t.Fatalf("body missing %q: %s", want, body)
		}
	}
	if strings.Contains(body, "pi_notice_secret") || strings.Contains(body, "dp_notice_1_"+suffix) {
		t.Fatalf("body leaks identifiers: %s", body)
	}
	// webhook 再送では増えない。
	dispute("dp_notice_1_"+suffix, true)
	if got := operatorMailCount() - before; got != 1 {
		t.Fatalf("mails after dispute retry = %d, want 1", got)
	}
	// 期限が読めない異議は不明と明記して送る。
	dispute("dp_notice_2_"+suffix, false)
	if got := operatorMailCount() - before; got != 2 {
		t.Fatalf("mails after second dispute = %d, want 2", got)
	}
	if body := lastOperatorMail(t).Text; !strings.Contains(body, "証拠の提出期限：不明") {
		t.Fatalf("body without due: %s", body)
	}
}

// 通報は運営者へメールで知らせる。通報本文・対象の中身は入れない。
func TestReportNotifiesOperatorByMail(t *testing.T) {
	h := setup(t)
	author := tokenWithProfile(t, uuid.New(), "通報者", true)
	other := tokenWithProfile(t, uuid.New(), "投稿者", true)
	rec := doJSON(t, h, http.MethodPost, "/v1/posts", other, map[string]any{
		"title": "対象の投稿タイトル", "body": "対象の投稿本文です",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("post %d %s", rec.Code, rec.Body.String())
	}
	var post struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &post); err != nil {
		t.Fatal(err)
	}
	before := operatorMailCount()
	rec = doJSON(t, h, http.MethodPost, "/v1/reports", author, map[string]any{
		"target_type": "post", "target_id": post.ID, "reason": "spam", "detail": "通報の詳細本文シークレット",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("report %d %s", rec.Code, rec.Body.String())
	}
	if got := operatorMailCount() - before; got != 1 {
		t.Fatalf("mails after report = %d, want 1", got)
	}
	mail := lastOperatorMail(t)
	if mail.Subject != "通報がありました" {
		t.Fatalf("subject %q", mail.Subject)
	}
	for _, want := range []string{"対象：投稿", "理由：spam", "/admin"} {
		if !strings.Contains(mail.Text, want) {
			t.Fatalf("body missing %q: %s", want, mail.Text)
		}
	}
	for _, leak := range []string{"通報の詳細本文シークレット", "対象の投稿タイトル", "対象の投稿本文です", "通報者", "投稿者"} {
		if strings.Contains(mail.Text, leak) {
			t.Fatalf("body leaks %q: %s", leak, mail.Text)
		}
	}
}

// 受け取り口座登録の完了は運営者へメールで知らせる。account.updated と
// 画面側の確認（refresh）のどちらで遷移を拾っても1通だけ。再び受け取れなく
// なってから完了し直したら、改めて1通送る。
func TestCoachPayoutReadyNotifiesOperatorByMail(t *testing.T) {
	h, f := setupStripe(t)
	tadmin := adminToken(t, h)
	id := uuid.New()
	tc := token(t, id)
	if rec := applyCoach(t, h, tc, coachApplicationBody()); rec.Code != http.StatusOK {
		t.Fatalf("apply %d", rec.Code)
	}
	withCoachPhoto(t, id)
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coach-applications/"+id.String()+"/approve", tadmin, nil); rec.Code != http.StatusOK {
		t.Fatalf("approve %d", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coach/stripe/onboarding", tc, nil); rec.Code != http.StatusOK {
		t.Fatalf("onboarding %d", rec.Code)
	}
	account := "acct_" + id.String()
	update := func(payouts bool) {
		t.Helper()
		if rec := stripeWebhook(t, h, testConnectWebhookSecret, "account.updated", map[string]any{"id": account, "payouts_enabled": payouts}); rec.Code != http.StatusOK {
			t.Fatalf("account.updated %v %d %s", payouts, rec.Code, rec.Body.String())
		}
	}

	before := operatorMailCount()
	f.setEnabled(account, true)
	update(true)
	if got := operatorMailCount() - before; got != 1 {
		t.Fatalf("mails after payout ready = %d, want 1", got)
	}
	mail := lastOperatorMail(t)
	if mail.Subject != "コーチの受け取り口座登録が完了しました" {
		t.Fatalf("subject %q", mail.Subject)
	}
	if !strings.Contains(mail.Text, "テストコーチ") || strings.Contains(mail.Text, account) {
		t.Fatalf("body %s", mail.Text)
	}
	// 再送・画面側の確認では増えない。
	update(true)
	_ = coachEarnings(t, h, tc)
	if got := operatorMailCount() - before; got != 1 {
		t.Fatalf("mails after retry/refresh = %d, want 1", got)
	}
	// 受け取れなくなってから、画面側の確認で完了を拾ったら改めて1通。
	f.setEnabled(account, false)
	update(false)
	f.setEnabled(account, true)
	_ = coachEarnings(t, h, tc)
	if got := operatorMailCount() - before; got != 2 {
		t.Fatalf("mails after re-enable via refresh = %d, want 2", got)
	}
	_ = coachEarnings(t, h, tc)
	update(true)
	if got := operatorMailCount() - before; got != 2 {
		t.Fatalf("mails after re-enable retry = %d, want 2", got)
	}
}

func TestNYOperatorNoticeCycle(t *testing.T) {
	h, _ := setupStripe(t)
	id, _ := settlementCoach(t, h, "suspended", "US")
	execSQLArgs(t, `INSERT INTO coach_matrix_records(coach_id,work_country,work_state,work_city,tax_status,ny_payment_aggregate_cents) VALUES ($1,'US','NY','Albany','us_person',60000)`, id)
	baseline := operatorMailCount()
	check := func(n int) {
		t.Helper()
		tickOperatorNotice(t, h)
		if got := operatorMailCount() - baseline; got != n {
			t.Fatalf("operator notices %d want %d", got, n)
		}
	}
	check(0)
	execSQLArgs(t, `UPDATE coach_matrix_records SET ny_payment_aggregate_cents=60001 WHERE coach_id=$1`, id)
	check(1)
	check(1)
	execSQLArgs(t, `UPDATE coach_matrix_records SET ny_payment_aggregate_cents=0 WHERE coach_id=$1`, id)
	check(1)
	execSQLArgs(t, `UPDATE coach_matrix_records SET ny_payment_aggregate_cents=80000 WHERE coach_id=$1`, id)
	check(2)
	execSQLArgs(t, `UPDATE coach_matrix_records SET ny_written_contract_done=true WHERE coach_id=$1`, id)
	check(2)
}
