package httpx_test

// 本体 B-1：円のカード払いの仮押さえの期限切れへの備え。
// 期限が近い返却前の依頼を運営者に知らせ、仮押さえが切れた依頼は返却させず、終了にして選手・コーチに知らせる。

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

const (
	authExpiryNoticeSubjectForTest = "カードの仮押さえの期限が近い依頼があります"
	authLapsedNoticeSubjectForTest = "カードの仮押さえが切れたため依頼を終了しました"
	lapsedAthleteTitleForTest      = "お支払いの期限が切れたため、依頼が終了しました"
	lapsedCoachTitleForTest        = "担当中の依頼が終了しました"
)

// operatorNotices は、見出しが title で行き先に依頼IDを含む、管理者へのアプリ内通知（ベル）の数。
// 管理者が何人いても、同じ知らせは管理者1人につき1件。
func operatorNotices(t *testing.T, title, requestID string) int {
	t.Helper()
	var rows, recipients int
	queryRowArgs(t, `SELECT count(*), count(DISTINCT recipient_id) FROM notifications WHERE title=$1 AND strpos(url, $2) > 0`, []any{title, requestID}, &rows, &recipients)
	if rows != recipients {
		t.Fatalf("%s: %d notifications for %d admins", title, rows, recipients)
	}
	return recipients
}

// noOperatorMail は、件名が subject で本文に依頼IDを含むメールが送られていないことを確かめる（運営者決定 2026-12-24、アプリ内のみ）。
func noOperatorMail(t *testing.T, subject, requestID string) {
	t.Helper()
	testOutboxMu.Lock()
	defer testOutboxMu.Unlock()
	for _, m := range testOutbox {
		if m.Subject == subject && strings.Contains(m.Text, requestID) {
			t.Fatalf("operator mail sent: %s", subject)
		}
	}
}

type authExpiryCase struct {
	h       http.Handler
	f       *fakeStripe
	coach   uuid.UUID
	tc      string
	athlete uuid.UUID
	request string
	intent  string
}

// inReviewCardReview は、コーチを選んだカード単発の依頼を仮押さえまで進める（担当コーチの添削中になる）。
func inReviewCardReview(t *testing.T) authExpiryCase {
	t.Helper()
	fakeCoachingCloudinary(t)
	h, f := setupCoachChoice(t)
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	athlete, tu := demoRequester(t, h, admin)
	id := chosenReview(t, h, tu, coach.String(), "card")
	payChosenReview(t, h, id, "card")
	c := authExpiryCase{h: h, f: f, coach: coach, tc: tc, athlete: athlete, request: id, intent: "pi_card_" + id}
	if got := c.requestStatus(t); got != "in_review" {
		t.Fatalf("request status %s", got)
	}
	if got := c.paymentStatus(t); got != "authorized" {
		t.Fatalf("payment status %s", got)
	}
	return c
}

func (c authExpiryCase) requestStatus(t *testing.T) string {
	t.Helper()
	var s string
	queryRowArgs(t, `SELECT status FROM review_requests WHERE id=$1`, []any{c.request}, &s)
	return s
}

func (c authExpiryCase) paymentStatus(t *testing.T) string {
	t.Helper()
	var s string
	queryRowArgs(t, `SELECT status FROM review_payments WHERE payment_intent_id=$1`, []any{c.intent}, &s)
	return s
}

func (c authExpiryCase) tick(t *testing.T) {
	t.Helper()
	if rec := tick(t, c.h, "tick-secret"); rec.Code != http.StatusOK {
		t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
	}
}

// startAndReturn は、添削を始めて返却を試み、応答を返す。
func (c authExpiryCase) startAndReturn(t *testing.T) (int, string) {
	t.Helper()
	_ = doJSON(t, c.h, http.MethodPost, "/v1/coach/requests/"+c.request+"/start", c.tc, nil)
	rec := doJSON(t, c.h, http.MethodPost, "/v1/coaching/requests/"+c.request+"/response", c.tc, responseBody())
	return rec.Code, rec.Body.String()
}

func (c authExpiryCase) expectEnded(t *testing.T) {
	t.Helper()
	if got := c.requestStatus(t); got != "expired" {
		t.Fatalf("request status %s, want expired", got)
	}
	if got := c.paymentStatus(t); got != "canceled" {
		t.Fatalf("payment status %s, want canceled", got)
	}
	var timedOut, returned bool
	queryRowArgs(t, `SELECT timed_out_at IS NOT NULL, returned_at IS NOT NULL FROM review_requests WHERE id=$1`, []any{c.request}, &timedOut, &returned)
	if timedOut || returned {
		t.Fatalf("timed_out %v returned %v", timedOut, returned)
	}
	if n := notificationCount(t, c.athlete, lapsedAthleteTitleForTest); n != 1 {
		t.Fatalf("athlete lapsed notifications %d", n)
	}
	if n := notificationCount(t, c.coach, lapsedCoachTitleForTest); n != 1 {
		t.Fatalf("coach lapsed notifications %d", n)
	}
	if n := operatorNotices(t, authLapsedNoticeSubjectForTest, c.request); n == 0 {
		t.Fatal("no operator lapsed notice")
	}
	noOperatorMail(t, authLapsedNoticeSubjectForTest, c.request)
	// コーチの遅れではないので、受付は止めない。
	var onDuty bool
	queryRowArgs(t, `SELECT on_duty FROM coach_profiles WHERE profile_id=$1`, []any{c.coach}, &onDuty)
	if !onDuty {
		t.Fatal("coach paused by lapsed authorization")
	}
	// 終わった依頼は返却できない。
	if code, body := c.startAndReturn(t); code != http.StatusConflict {
		t.Fatalf("return after end %d %s", code, body)
	}
}

// 表示停止中に Stripe で仮押さえが失効した知らせ（payment_intent.canceled）が届いたら、依頼を終えて全員に知らせる。
// 同じ知らせがもう一度届いても、通知は増えない。
func TestReviewAuthLapsedWebhookEndsHeldReview(t *testing.T) {
	c := inReviewCardReview(t)
	execSQLArgs(t, `UPDATE review_requests SET health_hold_at = now() - interval '8 days', health_hold_reason = 'operator_judgment' WHERE id=$1`, c.request)
	for range 2 {
		rec := stripeWebhook(t, c.h, testWebhookSecret, "payment_intent.canceled", map[string]any{"id": c.intent, "status": "canceled", "cancellation_reason": "automatic"})
		if rec.Code != http.StatusOK {
			t.Fatalf("payment_intent.canceled %d %s", rec.Code, rec.Body.String())
		}
	}
	c.expectEnded(t)
}

// tick の流れ：期限を Stripe から読み、72時間を切ったら運営者に1回だけ知らせる。期限を過ぎたら返却させず、
// Stripe で失効を確かめてから依頼を終える。Stripe がまだ取り消していなければ終えない。
func TestReviewAuthExpiryNoticeThenLapse(t *testing.T) {
	c := inReviewCardReview(t)
	execSQLArgs(t, `UPDATE review_payments SET authorized_at = now() - interval '5 days' WHERE payment_intent_id=$1`, c.intent)
	execSQLArgs(t, `UPDATE review_requests SET health_hold_at = now() - interval '5 days', health_hold_reason = 'operator_judgment' WHERE id=$1`, c.request)
	deadline := time.Now().Add(48 * time.Hour).Truncate(time.Second)
	c.f.setIntent(c.intent, "", deadline.Unix())

	c.tick(t)
	var stored time.Time
	queryRowArgs(t, `SELECT capture_before FROM review_payments WHERE payment_intent_id=$1`, []any{c.intent}, &stored)
	if !stored.Equal(deadline) {
		t.Fatalf("capture_before %v, want %v", stored, deadline)
	}
	notices := operatorNotices(t, authExpiryNoticeSubjectForTest, c.request)
	if notices == 0 {
		t.Fatal("no expiry notice")
	}
	noOperatorMail(t, authExpiryNoticeSubjectForTest, c.request)
	execSQL(t, `UPDATE notifications SET read_at = now() WHERE read_at IS NULL AND title = '`+authExpiryNoticeSubjectForTest+`'`)
	c.tick(t)
	if n := operatorNotices(t, authExpiryNoticeSubjectForTest, c.request); n != notices {
		t.Fatalf("expiry notices after second tick %d, want %d", n, notices)
	}

	// 期限を過ぎた（Webhook はまだ届いていない）。表示停止を解いても返却はさせない。
	execSQLArgs(t, `UPDATE review_payments SET capture_before = now() - interval '1 minute' WHERE payment_intent_id=$1`, c.intent)
	execSQLArgs(t, `UPDATE review_requests SET health_hold_at = NULL, health_hold_reason = NULL WHERE id=$1`, c.request)
	code, body := c.startAndReturn(t)
	if code != http.StatusConflict || !strings.Contains(body, "仮押さえ") {
		t.Fatalf("return after lapse %d %s", code, body)
	}
	if n := scalar(t, `SELECT count(*) FROM review_responses WHERE request_id=$1`, c.request); n != 0 {
		t.Fatal("response saved despite lapsed payment")
	}
	// Stripe がまだ取り消していなければ終えない。
	c.tick(t)
	if got := c.requestStatus(t); got != "in_review" {
		t.Fatalf("request ended before stripe canceled: %s", got)
	}
	c.f.setIntent(c.intent, "canceled", 0)
	c.tick(t)
	c.expectEnded(t)
}

// 表示停止もなく、返却の目安が仮押さえの期限より前の依頼は、期限が近くても知らせない。
// 期限が読めないときは仮押さえから7日として扱う。
func TestReviewAuthExpiryNoNoticeWhenOnTrack(t *testing.T) {
	c := inReviewCardReview(t)
	execSQLArgs(t, `UPDATE review_payments SET authorized_at = now() - interval '5 days' WHERE payment_intent_id=$1`, c.intent)
	execSQLArgs(t, `UPDATE review_requests SET due_at = now() + interval '1 hour' WHERE id=$1`, c.request)
	c.tick(t)
	var stored time.Time
	queryRowArgs(t, `SELECT capture_before FROM review_payments WHERE payment_intent_id=$1`, []any{c.intent}, &stored)
	if d := time.Until(stored); d < 47*time.Hour || d > 49*time.Hour {
		t.Fatalf("fallback capture_before in %v, want about 48h", d)
	}
	if n := operatorNotices(t, authExpiryNoticeSubjectForTest, c.request); n != 0 {
		t.Fatalf("expiry notices %d", n)
	}
	if got := c.requestStatus(t); got != "in_review" {
		t.Fatalf("request status %s", got)
	}
	// 返却はふつうにでき、代金も確定する。
	if code, body := c.startAndReturn(t); code != http.StatusOK {
		t.Fatalf("return %d %s", code, body)
	}
	if got := c.paymentStatus(t); got != "captured" {
		t.Fatalf("payment status %s", got)
	}
}

// 返却のあとの確定が断られ、その間に Stripe で仮押さえが失効していたら、canceled に寄せて運営者に知らせる。
func TestReviewAuthLapsedAfterReturn(t *testing.T) {
	c := inReviewCardReview(t)
	c.f.mu.Lock()
	c.f.failCaptures = 1
	c.f.mu.Unlock()
	if code, body := c.startAndReturn(t); code != http.StatusOK {
		t.Fatalf("return %d %s", code, body)
	}
	if got := c.paymentStatus(t); got != "authorized" {
		t.Fatalf("payment status after failed capture %s", got)
	}
	c.f.setIntent(c.intent, "canceled", 0)
	c.f.mu.Lock()
	c.f.failCaptures = 1
	c.f.mu.Unlock()
	c.tick(t)
	if got := c.paymentStatus(t); got != "canceled" {
		t.Fatalf("payment status %s", got)
	}
	if n := operatorNotices(t, "返却済みの依頼の代金を確定できませんでした", c.request); n == 0 {
		t.Fatal("no operator notice")
	}
	noOperatorMail(t, "返却済みの依頼の代金を確定できませんでした", c.request)
	// 返却済みの依頼はそのまま（終了にはしない）。
	if got := c.requestStatus(t); got == "expired" {
		t.Fatal("returned request ended")
	}
}

// 期限を Stripe から読めない仮押さえが20件（1回の tick で読む上限）以上たまっても、後ろに回して
// ほかの依頼の期限を読む（差分監査 M-1）。読めない行が先頭に居座ると、後ろの依頼の期限がいつまでも埋まらない。
func TestReviewAuthExpiryUnreadableRowsDoNotBlock(t *testing.T) {
	c := inReviewCardReview(t)
	execSQLArgs(t, `UPDATE review_payments SET authorized_at = now() - interval '2 days' WHERE payment_intent_id=$1`, c.intent)
	// 読めない仮押さえ（pi_failread…）を、別の依頼（同じ内容の複製）に21件つくる。どれも先の依頼より古い。
	for i := 0; i < 21; i++ {
		execSQLArgs(t, `
WITH src AS (SELECT * FROM review_requests WHERE id=$1),
copy AS (SELECT (jsonb_populate_record(NULL::review_requests, to_jsonb(src) || jsonb_build_object('id', gen_random_uuid(), 'video_public_id', NULL))).* FROM src),
ins AS (INSERT INTO review_requests SELECT * FROM copy RETURNING id)
INSERT INTO review_payments (id, request_id, payer_id, method, amount_yen, checkout_session_id, checkout_url, session_expires_at,
                             payment_intent_id, status, authorized_at, created_at, updated_at)
SELECT gen_random_uuid(), ins.id, p.payer_id, 'card', p.amount_yen, 'cs_failread_' || $2, p.checkout_url, p.session_expires_at,
       'pi_failread_' || $2, 'authorized', now() - interval '10 days', now() - interval '10 days', now() - interval '10 days'
FROM ins, review_payments p WHERE p.payment_intent_id=$3`, c.request, strconv.Itoa(i), c.intent)
	}
	deadline := time.Now().Add(20 * 24 * time.Hour).Truncate(time.Second)
	c.f.setIntent(c.intent, "", deadline.Unix())

	// 1回目の tick は読めない行で上限まで埋まる。読めなかった行は後ろに回る。
	c.tick(t)
	// 2回目の tick で、先の依頼の期限が埋まる。
	c.tick(t)
	var stored *time.Time
	queryRowArgs(t, `SELECT capture_before FROM review_payments WHERE payment_intent_id=$1`, []any{c.intent}, &stored)
	if stored == nil || !stored.Equal(deadline) {
		t.Fatalf("capture_before %v, want %v", stored, deadline)
	}
	if n := scalar(t, `SELECT count(*) FROM review_payments WHERE payment_intent_id LIKE 'pi_failread_%' AND capture_before IS NULL`); n != 21 {
		t.Fatalf("unreadable rows with capture_before set: %d left unset, want 21", n)
	}
}
