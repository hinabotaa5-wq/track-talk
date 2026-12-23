package httpx_test

// 本体 #1992：運営者通知メールの送信に失敗したら印を戻して再送し、欠落をログで検知できるようにする。
// アプリ内通知へ移した6種（本体 #2385）は、管理者がいない・ベルを作れないときを送信失敗として同じく扱う。

import (
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

func mailDown(t *testing.T) {
	t.Helper()
	testMailDown.Store(true)
	t.Cleanup(func() { testMailDown.Store(false) })
}

func expectOperatorMails(t *testing.T, before, want int, when string) {
	t.Helper()
	if got := operatorMailCount() - before; got != want {
		t.Fatalf("mails %s = %d, want %d", when, got, want)
	}
}

// 価格申請：管理者がいない（届けられない）と印が NULL に戻り、復旧後の tick で送られて印が付く。
func TestCoachPriceOperatorNoticeRetriesAfterDeliveryFailure(t *testing.T) {
	h, _ := setupStripeConfig(t, func(cfg *config.Config) { cfg.CoachingTickSecret = "tick-secret" })
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	bells := watchOperatorBells(t, h)
	if rec := doJSON(t, h, http.MethodPut, "/v1/coach/me/prices/standard", tc, map[string]any{"price_yen": 1500}); rec.Code != http.StatusOK {
		t.Fatalf("apply %d %s", rec.Code, rec.Body)
	}
	execSQLArgs(t, `UPDATE coach_price_applications SET updated_at = now() - interval '11 minutes'
		WHERE coach_id = $1 AND status = 'pending'`, coach)
	logs := captureOperatorLogs(t)
	restore := withoutAdmins(t)
	tickOperatorNotice(t, h)
	restore()
	if got := bells.n(); got != 0 {
		t.Fatalf("bells without admins = %d, want 0", got)
	}
	if n := scalar(t, `SELECT count(*) FROM coach_price_applications WHERE coach_id=$1 AND status='pending' AND operator_notice_sent_at IS NULL`, coach); n != 1 {
		t.Fatalf("mark not released: %d", n)
	}
	if !strings.Contains(logs.String(), "level=ERROR") || !strings.Contains(logs.String(), "operator notice mail failed") {
		t.Fatalf("no ERROR log: %s", logs)
	}
	tickOperatorNotice(t, h)
	if got := bells.n(); got != 1 {
		t.Fatalf("bells after recovery = %d, want 1", got)
	}
	if n := scalar(t, `SELECT count(*) FROM coach_price_applications WHERE coach_id=$1 AND status='pending' AND operator_notice_sent_at IS NOT NULL`, coach); n != 1 {
		t.Fatalf("mark not set after send: %d", n)
	}
	tickOperatorNotice(t, h)
	if got := bells.n(); got != 1 {
		t.Fatalf("bells after second tick = %d, want 1", got)
	}
	bells.assertNoMail()
}

// 支払い完了：送信失敗で印が戻り、次の判定（00/30分）で送られる。
func TestReviewOperatorNoticeRetriesAfterMailFailure(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 30, 0, 0, time.UTC)
	h := setupConfig(t, func(cfg *config.Config) {
		cfg.CoachingTickSecret = "tick-secret"
		cfg.Clock = func() time.Time { return now }
	})
	before := operatorMailCount()
	id := uuid.New()
	actionSeed(t, `INSERT INTO review_requests
		(id, requester_id, tier, event, focus, question, due_at, status, created_at,
		 plan, base_price_yen, coupon_discount_yen, requested_coach_name)
		VALUES ($1, $2, 'coach', '100m', '{}', '相談文', now() + interval '47 hours', 'returned', now() - interval '61 minutes',
		 'standard', 1500, 0, '再送コーチ')`, id, uuid.New())
	actionSeed(t, `INSERT INTO review_payments
		(id, request_id, method, amount_yen, checkout_session_id, checkout_url, session_expires_at, payment_intent_id, status, authorized_at)
		VALUES (gen_random_uuid(), $1, 'card', 1500, 'cs_paid_notice_retry', 'https://test.invalid', now() + interval '1 hour', 'pi_paid_notice_retry', 'authorized', now() - interval '61 minutes')`, id)
	testMailDown.Store(true)
	tickOperatorNotice(t, h)
	testMailDown.Store(false)
	expectOperatorMails(t, before, 0, "while mail is down")
	if n := scalar(t, `SELECT count(*) FROM review_requests WHERE id=$1 AND operator_notice_sent_at IS NULL`, id); n != 1 {
		t.Fatal("mark not released")
	}
	tickOperatorNotice(t, h)
	expectOperatorMails(t, before, 1, "after recovery")
	if !strings.Contains(lastOperatorMail(t).Text, "再送コーチ") {
		t.Fatalf("unexpected mail %s", lastOperatorMail(t).Text)
	}
}

// チャージバック：webhook 時の送信失敗で再送待ちになり、記録から5分後の tick で保存値から送る。
// webhook の再送では送らず、送信後の tick でも二重に送らない。
func TestDisputeOperatorNoticeRetriesFromStoredRecord(t *testing.T) {
	h, _ := setupStripeConfig(t, func(cfg *config.Config) { cfg.CoachingTickSecret = "tick-secret" })
	before := operatorMailCount()
	id := "dp_retry_" + uuid.NewString()[:8]
	obj := map[string]any{
		"id": id, "amount": 7000, "currency": "jpy", "reason": "fraudulent",
		"payment_intent":   "pi_retry_" + id,
		"created":          time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC).Unix(),
		"evidence_details": map[string]any{"due_by": time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC).Unix()},
	}
	send := func() {
		t.Helper()
		if rec := stripeWebhook(t, h, testWebhookSecret, "charge.dispute.created", obj); rec.Code != http.StatusOK {
			t.Fatalf("dispute %d %s", rec.Code, rec.Body)
		}
	}
	testMailDown.Store(true)
	send()
	testMailDown.Store(false)
	expectOperatorMails(t, before, 0, "while mail is down")
	send() // webhook の再送では送らない（tick に任せる）。
	expectOperatorMails(t, before, 0, "after webhook retry")
	tickOperatorNotice(t, h) // 5分たつまでは送らない。
	expectOperatorMails(t, before, 0, "before 5 minutes")
	execSQLArgs(t, `UPDATE fraud_disputes SET created_at = now() - interval '6 minutes' WHERE dispute_id=$1`, id)
	tickOperatorNotice(t, h)
	expectOperatorMails(t, before, 1, "after 5 minutes")
	body := lastOperatorMail(t).Text
	for _, want := range []string{"¥7,000", "fraudulent", "2026-12-24 09:00:00 JST"} {
		if !strings.Contains(body, want) {
			t.Fatalf("body missing %q: %s", want, body)
		}
	}
	tickOperatorNotice(t, h)
	send()
	expectOperatorMails(t, before, 1, "after resend")
}

// 口座登録完了：届けられないと再送待ちになり、5分後の tick で送る。
func TestCoachPayoutOperatorNoticeRetriesAfterDeliveryFailure(t *testing.T) {
	h, f := setupStripeConfig(t, func(cfg *config.Config) { cfg.CoachingTickSecret = "tick-secret" })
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
	bells := watchOperatorBells(t, h)
	f.setEnabled(account, true)
	restore := withoutAdmins(t)
	if rec := stripeWebhook(t, h, testConnectWebhookSecret, "account.updated", map[string]any{"id": account, "payouts_enabled": true}); rec.Code != http.StatusOK {
		t.Fatalf("account.updated %d", rec.Code)
	}
	restore()
	if got := bells.n(); got != 0 {
		t.Fatalf("bells without admins = %d, want 0", got)
	}
	tickOperatorNotice(t, h)
	if got := bells.n(); got != 0 {
		t.Fatalf("bells before 5 minutes = %d, want 0", got)
	}
	execSQLArgs(t, `UPDATE coach_profiles SET updated_at = now() - interval '6 minutes' WHERE profile_id=$1`, id)
	tickOperatorNotice(t, h)
	if got := bells.n(); got != 1 {
		t.Fatalf("bells after 5 minutes = %d, want 1", got)
	}
	if m := bells.last(); m.Title != "コーチの受け取り口座登録が完了しました" || !strings.Contains(m.Body, "テストコーチ") || m.URL != "/admin" {
		t.Fatalf("bell %+v", m)
	}
	tickOperatorNotice(t, h)
	if got := bells.n(); got != 1 {
		t.Fatalf("bells after second tick = %d, want 1", got)
	}
	bells.assertNoMail()
}

// 72時間を過ぎた未送信は送らず、打ち切りの ERROR ログを1回だけ出す。
// 送信を試みていない（再送待ちの印でない）口座・異議は拾わない。
func TestOperatorNoticeRetryAbandonedAfter72Hours(t *testing.T) {
	h, _ := setupStripeConfig(t, func(cfg *config.Config) { cfg.CoachingTickSecret = "tick-secret" })
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	disputeID := "dp_abandon_" + uuid.NewString()[:8]
	actionSeed(t, `INSERT INTO fraud_disputes (dispute_id, payment_intent_id, amount_minor, currency, status, reason, created_at, operator_notice_sent_at)
		VALUES ($1, $2, 3000, 'JPY', 'needs_response', 'fraudulent', now() - interval '73 hours', 'epoch')`, disputeID, "pi_"+disputeID)
	untried := "dp_untried_" + uuid.NewString()[:8]
	actionSeed(t, `INSERT INTO fraud_disputes (dispute_id, payment_intent_id, amount_minor, currency, status, reason, created_at, operator_notice_sent_at)
		VALUES ($1, $2, 3000, 'JPY', 'needs_response', 'fraudulent', now() - interval '1 hour', NULL)`, untried, "pi_"+untried)
	execSQLArgs(t, `UPDATE coach_profiles SET payouts_enabled=true, payout_notice_sent_at=NULL, updated_at=now()-interval '1 hour' WHERE profile_id=$1`, coach)
	before := operatorMailCount()
	logs := captureOperatorLogs(t)
	tickOperatorNotice(t, h)
	tickOperatorNotice(t, h)
	expectOperatorMails(t, before, 0, "for abandoned and untried notices")
	if n := strings.Count(logs.String(), "operator notice retry abandoned"); n < 1 || strings.Count(logs.String(), "ref="+disputeID) != 1 {
		t.Fatalf("abandon log count: %d %s", n, logs)
	}
	if !strings.Contains(logs.String(), "level=ERROR msg=\"operator notice retry abandoned\" kind=dispute ref="+disputeID) {
		t.Fatalf("abandon log shape: %s", logs)
	}
	if n := scalar(t, `SELECT count(*) FROM fraud_disputes WHERE dispute_id=$1 AND operator_notice_sent_at IS NULL`, untried); n != 1 {
		t.Fatal("untried dispute was touched")
	}
	if n := scalar(t, `SELECT count(*) FROM coach_profiles WHERE profile_id=$1 AND payout_notice_sent_at IS NULL`, coach); n != 1 {
		t.Fatal("untried payout was touched")
	}
	execSQLArgs(t, `DELETE FROM fraud_disputes WHERE dispute_id = ANY($1)`, []string{disputeID, untried})
}

// 並行する tick でも二重に送らない（claim の行ロックで直列になる）。
func TestOperatorNoticeConcurrentTicksSendOnce(t *testing.T) {
	h, _ := setupStripeConfig(t, func(cfg *config.Config) { cfg.CoachingTickSecret = "tick-secret" })
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	if rec := doJSON(t, h, http.MethodPut, "/v1/coach/me/prices/standard", tc, map[string]any{"price_yen": 1800}); rec.Code != http.StatusOK {
		t.Fatalf("apply %d", rec.Code)
	}
	execSQLArgs(t, `UPDATE coach_price_applications SET updated_at = now() - interval '11 minutes'
		WHERE coach_id = $1 AND status = 'pending'`, coach)
	bells := watchOperatorBells(t, h)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tick(t, h, "tick-secret")
		}()
	}
	wg.Wait()
	if got := bells.n(); got != 1 {
		t.Fatalf("bells after concurrent ticks = %d, want 1", got)
	}
	if n := scalar(t, `SELECT count(*) FROM notifications WHERE recipient_id = $1 AND title = 'コーチから価格申請がありました'`, bells.admin); n != 1 {
		t.Fatalf("bell rows = %d, want 1", n)
	}
	bells.assertNoMail()
}

// 即時の通知（脆弱性報告の問い合わせ）は、届けられなくても（管理者がいない）保存は成功のまま、ERROR の定数ログが出る。
func TestOneShotOperatorNoticeFailureLogsError(t *testing.T) {
	h := setup(t)
	withoutAdmins(t)
	logs := captureOperatorLogs(t)
	tu := tokenWithProfile(t, uuid.New(), "一回限り確認", true)
	rec := doJSON(t, h, http.MethodPost, "/v1/me/inquiries", tu, map[string]string{
		"category": "disclosure", "subject": "件名", "body": "本文", "source": "contact", "email": "oneshot@example.com",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(logs.String(), `level=ERROR msg="operator notice mail failed"`) {
		t.Fatalf("no ERROR log: %s", logs)
	}
}
