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
	bells := watchOperatorBells(t, h)

	rec := doJSON(t, h, http.MethodPost, "/v1/coach/applications", ta, coachApplicationBody())
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"coach_applications_closed"`) {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	if got := bells.n(); got != 0 {
		t.Fatalf("bells after closed apply = %d, want 0", got)
	}
	bells.assertNoMail()
}

// 問い合わせは送信元3種で各1件、管理者へアプリ内通知で届く（本体 #2385）。メールは送らない。
// 本文には送信元・種類だけを載せ、問い合わせの件名・本文・連絡先メール・送信者のユーザーIDは入れない。
// 運営者通知は15分集約される（本体 #1963）ため、送信元ごとに新しいサーバーで確かめる。
func TestInquiryNotifiesOperator(t *testing.T) {
	cases := []struct {
		source   string
		category string
		subject  string
		body     string
		email    string
	}{
		{source: "contact", category: "bug", subject: "不具合の件名", body: "問い合わせ本文その1-含めてはいけない", email: "contact-user@example.com"},
		{source: "feedback", category: "request", subject: "要望の件名", body: "問い合わせ本文その2-含めてはいけない"},
		{source: "product_request", category: "other", subject: "相談の件名", body: "問い合わせ本文その3-含めてはいけない"},
	}
	for _, tc := range cases {
		h := setup(t)
		bells := watchOperatorBells(t, h)
		user := uuid.New()
		tu := tokenWithProfile(t, user, "合成利用者", true)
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
		if got := bells.n(); got != 1 {
			t.Fatalf("source %s bells = %d, want 1", tc.source, got)
		}
		m := bells.last()
		if m.Title != "お問い合わせがありました" || m.URL != "/admin" {
			t.Fatalf("source %s bell %+v", tc.source, m)
		}
		for _, want := range []string{"送信元：" + tc.source, "種類：" + tc.category, "JST"} {
			if !strings.Contains(m.Body, want) {
				t.Fatalf("source %s bell missing %q: %q", tc.source, want, m.Body)
			}
		}
		for _, leak := range []string{tc.body, tc.subject, user.String(), "@"} {
			if strings.Contains(m.Body, leak) {
				t.Fatalf("source %s bell leaks %q: %q", tc.source, leak, m.Body)
			}
		}
		bells.assertNoMail()
	}
}

// 管理者が1人もいない（アプリ内通知を作れない）ときも応募・問い合わせは成功し、ERROR の定数ログが残る。
// ログに本文・連絡先・実績文は出ず、メールへのフォールバックもしない（本体 #2385）。
// メールの宛先未設定・送信障害は、アプリ内通知へ移した6種には関係しない。
func TestOperatorNoticeFailureKeepsSaveWithoutLeak(t *testing.T) {
	const contactEmail = "leak-check-624@example.com"
	const inquiryBody = "漏えい確認の問い合わせ本文624"
	const achievements = "漏えい確認の実績文624"

	var deleted []string
	fakeInviteCloud(t, &deleted)
	h := setupConfig(t, func(cfg *config.Config) { cfg.OperatorNoticeEmail = "" })
	tadmin := adminToken(t, h)
	invite := inviteBody(signInvitePhoto(t, h, tadmin))
	invite["achievements"] = achievements
	code := createInvite(t, h, tadmin, invite)

	logs := captureOperatorLogs(t)
	before := operatorMailCount()
	withoutAdmins(t)
	if rec := useInvite(t, h, token(t, uuid.New()), code); rec.Code != http.StatusOK {
		t.Fatalf("use invite %d %s", rec.Code, rec.Body.String())
	}
	tu := tokenWithProfile(t, uuid.New(), "漏えい確認利用者", true)
	rec := doJSON(t, h, http.MethodPost, "/v1/me/inquiries", tu, map[string]string{
		"category": "account", "subject": "漏えい確認の件名", "body": inquiryBody, "source": "contact", "email": contactEmail,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	if got := operatorMailCount() - before; got != 0 {
		t.Fatalf("mails = %d, want 0", got)
	}
	if n := strings.Count(logs.String(), "operator notice mail failed"); n < 2 {
		t.Fatalf("failure logs = %d, want 2: %q", n, logs.String())
	}
	for _, leak := range []string{inquiryBody, achievements, contactEmail, "漏えい確認の件名"} {
		if strings.Contains(logs.String(), leak) {
			t.Fatalf("log leaks %q: %q", leak, logs.String())
		}
	}
}

// 本体 #2180: メールに残る運営者通知（チャージバックなど）の宛先は設定値で、コードの固定値ではない。
// 設定した宛先にだけ届き、送信失敗のログ・応答に宛先の値は出ない。
// 問い合わせなどアプリ内通知へ移した6種は、宛先を設定していてもメールにしない（本体 #2385）。
func TestOperatorNoticeRecipientFromConfig(t *testing.T) {
	to := "operator-" + uuid.NewString() + "@example.com"
	h, _ := setupStripeConfig(t, func(cfg *config.Config) { cfg.OperatorNoticeEmail = "  " + to + " " })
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
	dispute := func(id string) {
		t.Helper()
		obj := map[string]any{
			"id": id, "amount": 3000, "currency": "jpy", "reason": "fraudulent",
			"payment_intent": "pi_" + id, "created": time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC).Unix(),
		}
		if rec := stripeWebhook(t, h, testWebhookSecret, "charge.dispute.created", obj); rec.Code != http.StatusOK {
			t.Fatalf("dispute %s %d %s", id, rec.Code, rec.Body.String())
		}
	}
	beforeDefault := countTo(testOperatorNoticeTo)
	suffix := uuid.NewString()[:8]
	dispute("dp_recipient_1_" + suffix)
	if n := countTo(to); n != 1 {
		t.Fatalf("mails to configured recipient = %d, want 1", n)
	}
	if n := countTo(testOperatorNoticeTo) - beforeDefault; n != 0 {
		t.Fatalf("mails to other recipient = %d, want 0", n)
	}
	// アプリ内通知へ移した問い合わせは、設定した宛先にも送らない。
	tu := tokenWithProfile(t, uuid.New(), "合成利用者", true)
	if rec := doJSON(t, h, http.MethodPost, "/v1/me/inquiries", tu, map[string]string{
		"category": "bug", "subject": "宛先確認", "body": "本文", "source": "feedback",
	}); rec.Code != http.StatusCreated {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	if n := countTo(to); n != 1 {
		t.Fatalf("mails to configured recipient after inquiry = %d, want 1", n)
	}

	logs := captureOperatorLogs(t)
	testMailDown.Store(true)
	dispute("dp_recipient_2_" + suffix)
	testMailDown.Store(false)
	if !strings.Contains(logs.String(), "operator notice mail failed") {
		t.Fatalf("no failure log: %q", logs.String())
	}
	if strings.Contains(logs.String(), to) {
		t.Fatalf("recipient leaked: log=%q", logs.String())
	}
	execSQLArgs(t, `DELETE FROM fraud_disputes WHERE dispute_id = ANY($1)`, []string{"dp_recipient_1_" + suffix, "dp_recipient_2_" + suffix})
}

// tickOperatorNotice は tick を1回回し、成功を確かめる。
func tickOperatorNotice(t *testing.T, h http.Handler) {
	t.Helper()
	if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK {
		t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
	}
}

// 価格申請は申請から10分後に管理者へアプリ内通知を1件送る（本体 #2385）。上書きでタイマーはリセットされ、
// 承認・取下げ済みは送らない。非JPYは基準額と円換算を併記する。
func TestCoachPriceOperatorNoticeAfter10Minutes(t *testing.T) {
	h, _ := setupStripeConfig(t, func(cfg *config.Config) { cfg.CoachingTickSecret = "tick-secret" })
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	bells := watchOperatorBells(t, h)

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
	if got := bells.n(); got != 0 {
		t.Fatalf("mails right after apply = %d, want 0", got)
	}
	backdate("standard")
	tickOperatorNotice(t, h)
	if got := bells.n(); got != 1 {
		t.Fatalf("mails after 10 minutes = %d, want 1", got)
	}
	m := bells.last()
	if m.Title != "コーチから価格申請がありました" {
		t.Fatalf("subject %q", m.Title)
	}
	if m.URL != "/admin/coaching/prices" {
		t.Fatalf("url %q", m.URL)
	}
	for _, want := range []string{"テストコーチ", "スタンダード", "¥1,500", "JST"} {
		if !strings.Contains(m.Body, want) {
			t.Fatalf("mail missing %q: %q", want, m.Body)
		}
	}
	tickOperatorNotice(t, h)
	if got := bells.n(); got != 1 {
		t.Fatalf("mails after second tick = %d, want 1", got)
	}

	// 上書き申請で印がリセットされ、再度10分たつと新しい金額でもう1通送る。
	apply("standard", map[string]any{"price_yen": 2000})
	tickOperatorNotice(t, h)
	if got := bells.n(); got != 1 {
		t.Fatalf("mails right after overwrite = %d, want 1", got)
	}
	backdate("standard")
	tickOperatorNotice(t, h)
	if got := bells.n(); got != 2 {
		t.Fatalf("mails after overwrite + 10 minutes = %d, want 2", got)
	}
	if m := bells.last(); !strings.Contains(m.Body, "¥2,000") {
		t.Fatalf("overwrite mail missing new amount: %q", m.Body)
	}

	// 承認済み（pendingでない）申請は送らない。
	approveCoachPrice(t, h, admin, pendingPriceID(t, h, admin, coach, "standard"))
	execSQLArgs(t, `UPDATE coach_price_applications SET updated_at = now() - interval '11 minutes',
		operator_notice_sent_at = NULL WHERE coach_id = $1 AND plan = 'standard'`, coach)
	tickOperatorNotice(t, h)
	if got := bells.n(); got != 2 {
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
	if got := bells.n(); got != 2 {
		t.Fatalf("mails after withdrawn application due = %d, want 2", got)
	}

	// 非JPY（USD）は基準額と円換算（申請時）を併記する。
	execSQL(t, `UPDATE monthly_price_rate_state SET usd_jpy_micros=160000000,gbp_jpy_micros=210000000`)
	apply("premium", map[string]any{"base_currency": "USD", "base_amount": "50"})
	backdate("premium")
	tickOperatorNotice(t, h)
	if got := bells.n(); got != 3 {
		t.Fatalf("mails after USD application due = %d, want 3", got)
	}
	m = bells.last()
	for _, want := range []string{"プレミアム", "$50.00", "円換算（申請時）¥8,000"} {
		if !strings.Contains(m.Body, want) {
			t.Fatalf("USD mail missing %q: %q", want, m.Body)
		}
	}
	bells.assertNoMail()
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

// 米国（USD）の依頼は review_payments を持たない（Webhook で支払い完了後に作る）。
// 注文の支払い完了（commerce_orders.paid_at）で1通送り、金額はドル建ての内訳で出す。
// 支払い前の注文（paid_at なし）は送らない。
func TestReviewOperatorNoticeUSDPaidOrder(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 30, 0, 0, time.UTC)
	h := setupConfig(t, func(cfg *config.Config) {
		cfg.CoachingTickSecret = "tick-secret"
		cfg.Clock = func() time.Time { return now }
	})
	before := operatorMailCount()
	created := time.Now().Add(-61 * time.Minute)
	due := time.Now().Add(47 * time.Hour)
	seedUSD := func(id uuid.UUID, paid bool) {
		actionSeed(t, `INSERT INTO review_requests
			(id, requester_id, tier, event, focus, question, due_at, status, created_at,
			 plan, base_price_yen, coupon_discount_yen, requested_coach_name)
			VALUES ($4, $1, 'coach', '100m', '{}', '相談文-入れてはいけない', $2, 'queued', $3,
			 'standard', 8000, 0, '米国コーチ')`, uuid.New(), due, created, id)
		paidAt := any(nil)
		if paid {
			paidAt = created
		}
		actionSeed(t, `INSERT INTO commerce_orders (order_id, user_id, coach_id, product, state, is_test, paid_at)
			VALUES ($1, gen_random_uuid(), gen_random_uuid(), 'standard', 'in_progress', false, $2)`, id.String(), paidAt)
		actionSeed(t, `INSERT INTO commerce_us_checkouts(order_id,request_digest,application,video_public_ids,billing_state,billing_zip,declared_state,price_cents,coupon_cents,tax_cents,total_cents,rate_bps,coupon_id,language,reserved_until,stripe_expires_at)
			VALUES ($1,repeat('a',32)::bytea,'{}',ARRAY['fixture'],'NY','10001','NY',5000,0,444,5444,888,NULL,'en',now(),now())`, id.String())
	}
	seedUSD(uuid.New(), true)
	seedUSD(uuid.New(), false)

	tickOperatorNotice(t, h)
	if got := operatorMailCount() - before; got != 1 {
		t.Fatalf("mails = %d, want 1 (paid USD order only)", got)
	}
	tickOperatorNotice(t, h)
	if got := operatorMailCount() - before; got != 1 {
		t.Fatalf("mails after second tick = %d, want 1", got)
	}
	testOutboxMu.Lock()
	var last sentMail
	for i := len(testOutbox) - 1; i >= 0; i-- {
		if m := testOutbox[i]; len(m.To) == 1 && m.To[0] == operatorNoticeTo {
			last = m
			break
		}
	}
	testOutboxMu.Unlock()
	if last.Subject != "支払いが完了しました" {
		t.Fatalf("subject %q", last.Subject)
	}
	for _, want := range []string{"スタンダード（米国・USD）", "米国コーチ", "$54.44", "価格 $50.00", "税 $4.44", "状態：支払い完了"} {
		if !strings.Contains(last.Text, want) {
			t.Fatalf("mail missing %q: %q", want, last.Text)
		}
	}
	for _, bad := range []string{"¥8,000", "相談文-入れてはいけない", "テスト注文"} {
		if strings.Contains(last.Text, bad) {
			t.Fatalf("mail contains %q: %q", bad, last.Text)
		}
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

	bells := watchOperatorBells(t, h)
	user := uuid.New()
	if rec := useInvite(t, h, token(t, user), code); rec.Code != http.StatusOK {
		t.Fatalf("use invite %d %s", rec.Code, rec.Body.String())
	}
	if got := bells.n(); got != 1 {
		t.Fatalf("mails after invite use = %d, want 1", got)
	}
	m := bells.last()
	if m.Title != "コーチ応募がありました" || m.URL != "/admin" {
		t.Fatalf("subject %q", m.Title)
	}
	for _, want := range []string{"希望価格（スタンダード）：¥3,000", "希望価格（プレミアム）：¥5,000"} {
		if !strings.Contains(m.Body, want) {
			t.Fatalf("mail missing %q: %q", want, m.Body)
		}
	}
	// 希望価格の申請（source='coach_apply'）は10分たっても別通知を送らない。
	execSQLArgs(t, `UPDATE coach_price_applications SET updated_at = now() - interval '11 minutes'
		WHERE coach_id = $1`, user)
	tickOperatorNotice(t, h)
	if got := bells.n(); got != 1 {
		t.Fatalf("mails after coach_apply due = %d, want 1", got)
	}
	bells.assertNoMail()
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

// 通報は管理者へアプリ内通知で知らせる（本体 #2385）。通報本文・対象の中身は入れない。
func TestReportNotifiesOperatorInApp(t *testing.T) {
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
	bells := watchOperatorBells(t, h)
	rec = doJSON(t, h, http.MethodPost, "/v1/reports", author, map[string]any{
		"target_type": "post", "target_id": post.ID, "reason": "spam", "detail": "通報の詳細本文シークレット",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("report %d %s", rec.Code, rec.Body.String())
	}
	if got := bells.n(); got != 1 {
		t.Fatalf("mails after report = %d, want 1", got)
	}
	mail := bells.last()
	if mail.Title != "通報がありました" {
		t.Fatalf("subject %q", mail.Title)
	}
	if mail.URL != "/admin" {
		t.Fatalf("url %q", mail.URL)
	}
	for _, want := range []string{"対象：投稿", "理由：spam"} {
		if !strings.Contains(mail.Body, want) {
			t.Fatalf("body missing %q: %s", want, mail.Body)
		}
	}
	for _, leak := range []string{"通報の詳細本文シークレット", "対象の投稿タイトル", "対象の投稿本文です", "通報者", "投稿者"} {
		if strings.Contains(mail.Body, leak) {
			t.Fatalf("body leaks %q: %s", leak, mail.Body)
		}
	}
	bells.assertNoMail()
}

// 受け取り口座登録の完了は管理者へアプリ内通知で知らせる（本体 #2385）。account.updated と
// 画面側の確認（refresh）のどちらで遷移を拾っても1通だけ。再び受け取れなく
// なってから完了し直したら、改めて1通送る。
func TestCoachPayoutReadyNotifiesOperatorInApp(t *testing.T) {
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

	bells := watchOperatorBells(t, h)
	f.setEnabled(account, true)
	update(true)
	if got := bells.n(); got != 1 {
		t.Fatalf("mails after payout ready = %d, want 1", got)
	}
	mail := bells.last()
	if mail.Title != "コーチの受け取り口座登録が完了しました" {
		t.Fatalf("subject %q", mail.Title)
	}
	if !strings.Contains(mail.Body, "テストコーチ") || strings.Contains(mail.Body, account) {
		t.Fatalf("body %s", mail.Body)
	}
	// 再送・画面側の確認では増えない。
	update(true)
	_ = coachEarnings(t, h, tc)
	if got := bells.n(); got != 1 {
		t.Fatalf("mails after retry/refresh = %d, want 1", got)
	}
	// 受け取れなくなってから、画面側の確認で完了を拾ったら改めて1通。
	f.setEnabled(account, false)
	update(false)
	f.setEnabled(account, true)
	_ = coachEarnings(t, h, tc)
	if got := bells.n(); got != 2 {
		t.Fatalf("mails after re-enable via refresh = %d, want 2", got)
	}
	_ = coachEarnings(t, h, tc)
	update(true)
	if got := bells.n(); got != 2 {
		t.Fatalf("mails after re-enable retry = %d, want 2", got)
	}
	bells.assertNoMail()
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
