package httpx_test

// B-3（実行プロンプト J）：返却後の代金の確定（capture）が Stripe の失敗で残っているあいだに担当コーチと依頼者の
// 両方が退会しても、精算が孤児（確定済みでリンクのない支払い・親のない仮押さえ）にならないこと。

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

const returnedReviewUncapturedText = "返却した依頼の代金の確定が済んでいないあいだは退会できません。確定するまで数日お待ちいただくか、お問い合わせからご連絡ください"

type captureFailureCase struct {
	h       http.Handler
	f       *fakeStripe
	coach   uuid.UUID
	tc      string
	athlete uuid.UUID
	tu      string
	request string
	intent  string
}

// returnedWithCaptureFailure は、カード単発の依頼を返却し、返却直後の capture を Stripe に断らせる（authorized のまま残る）。
// captureFailures 回ぶん断るので、tick の拾い直しも同じ回数まで失敗する。0 なら断らない（返却直後に確定する）。
func returnedWithCaptureFailure(t *testing.T, captureFailures int) captureFailureCase {
	t.Helper()
	fakeCoachingCloudinary(t)
	h, f := setupCoachChoice(t)
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	athlete, tu := demoRequester(t, h, admin)
	id := chosenReview(t, h, tu, coach.String(), "card")
	payChosenReview(t, h, id, "card")
	f.mu.Lock()
	f.failCaptures = captureFailures
	f.mu.Unlock()
	returnReview(t, h, tc, id)
	c := captureFailureCase{h: h, f: f, coach: coach, tc: tc, athlete: athlete, tu: tu, request: id, intent: "pi_card_" + id}
	if got := c.paymentStatus(t); captureFailures > 0 && got != "authorized" {
		t.Fatalf("status after failed capture %s", got)
	}
	var returned bool
	queryRowArgs(t, `SELECT returned_at IS NOT NULL FROM review_requests WHERE id=$1`, []any{id}, &returned)
	if !returned {
		t.Fatal("request not returned")
	}
	return c
}

func (c captureFailureCase) paymentStatus(t *testing.T) string {
	t.Helper()
	var s string
	queryRowArgs(t, `SELECT status FROM review_payments WHERE payment_intent_id=$1`, []any{c.intent}, &s)
	return s
}

func (c captureFailureCase) withdraw(t *testing.T, token string) (int, string) {
	t.Helper()
	rec := doJSON(t, c.h, http.MethodDelete, "/v1/me", token, withdrawConfirm)
	return rec.Code, rec.Body.String()
}

// expectCoachBlocked は、コーチの退会が新しい止め条件（review_payment_unsettled）で止まり、何も消えないことを確かめる。
func (c captureFailureCase) expectCoachBlocked(t *testing.T) {
	t.Helper()
	code, body := c.withdraw(t, c.tc)
	if code != http.StatusConflict || !strings.Contains(body, `"review_payment_unsettled"`) || !strings.Contains(body, returnedReviewUncapturedText) {
		t.Fatalf("coach withdraw while capture pending %d %s", code, body)
	}
	if n := scalar(t, `SELECT count(*) FROM profiles WHERE id=$1`, c.coach); n != 1 {
		t.Fatal("coach profile deleted despite blocker")
	}
	if n := scalar(t, `SELECT count(*) FROM review_requests WHERE id=$1 AND coach_id=$2`, c.request, c.coach); n != 1 {
		t.Fatal("request lost its coach despite blocker")
	}
}

// expectAthleteBlocked は、依頼者の退会が既存の止め条件（open_review_payment、authorized）で止まることを確かめる。
func (c captureFailureCase) expectAthleteBlocked(t *testing.T) {
	t.Helper()
	code, body := c.withdraw(t, c.tu)
	if code != http.StatusConflict || !strings.Contains(body, `"review_in_progress"`) {
		t.Fatalf("athlete withdraw while capture pending %d %s", code, body)
	}
	if n := scalar(t, `SELECT count(*) FROM review_requests WHERE id=$1`, c.request); n != 1 {
		t.Fatal("request deleted despite blocker")
	}
}

// lapseAuthorization は、capture できないまま Stripe 側で仮押さえが失効した知らせ（payment_intent.canceled）を届ける。
func (c captureFailureCase) lapseAuthorization(t *testing.T) {
	t.Helper()
	rec := stripeWebhook(t, c.h, testWebhookSecret, "payment_intent.canceled", map[string]any{"id": c.intent, "status": "canceled"})
	if rec.Code != http.StatusOK {
		t.Fatalf("payment_intent.canceled %d %s", rec.Code, rec.Body.String())
	}
	if got := c.paymentStatus(t); got != "canceled" {
		t.Fatalf("status after lapse %s", got)
	}
}

// expectNoOrphan は、payment-counts（deploy/cloud-run/payment-counts/counts.py）の孤児検知と同じ条件で、
// この支払いが孤児として数えられないことを確かめる。
func (c captureFailureCase) expectNoOrphan(t *testing.T) {
	t.Helper()
	const linked = `EXISTS (SELECT 1 FROM review_payment_earning_links l WHERE l.payment_id = p.id)`
	if n := scalar(t, `SELECT count(*) FROM review_payments p WHERE p.payment_intent_id=$1 AND p.status IN ('captured','refund_pending','partially_refunded','refunded') AND p.request_id IS NULL AND NOT `+linked, c.intent); n != 0 {
		t.Fatalf("review_payment_settled_unlinked %d", n)
	}
	if n := scalar(t, `SELECT count(*) FROM review_payments p WHERE p.payment_intent_id=$1 AND p.status='authorized' AND p.request_id IS NULL`, c.intent); n != 0 {
		t.Fatalf("review_payment_authorized_without_request %d", n)
	}
}

func (c captureFailureCase) refundCount() int {
	n := 0
	for _, r := range c.f.refundList() {
		if r.Get("payment_intent") == c.intent {
			n++
		}
	}
	return n
}

// テスト項目1・2・5：capture 失敗→（コーチ・依頼者の順／逆順）で退会を試みても、仮押さえが確定か失効で終わるまでは
// どちらも止まる。失効（canceled）で終われば両者とも退会でき、支払いは canceled の確定状態で残り、報酬・返金・capture は
// 1件も作られない（捕捉できていない金額を計上しない）。孤児検知にも入らない。
func TestCaptureFailureBothWithdrawSettlesCanceled(t *testing.T) {
	for _, coachFirst := range []bool{true, false} {
		name := "athlete first"
		if coachFirst {
			name = "coach first"
		}
		t.Run(name, func(t *testing.T) {
			c := returnedWithCaptureFailure(t, 1000)
			if coachFirst {
				c.expectCoachBlocked(t)
				c.expectAthleteBlocked(t)
			} else {
				c.expectAthleteBlocked(t)
				c.expectCoachBlocked(t)
			}
			// tick が capture を拾い直しても断られ続ける間は、止まったまま。
			if rec := tick(t, c.h, "tick-secret"); rec.Code != http.StatusOK {
				t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
			}
			if got := c.paymentStatus(t); got != "authorized" {
				t.Fatalf("status after failing tick %s", got)
			}
			c.expectCoachBlocked(t)

			c.lapseAuthorization(t)
			first, second := c.tc, c.tu
			if !coachFirst {
				first, second = c.tu, c.tc
			}
			if code, body := c.withdraw(t, first); code != http.StatusOK {
				t.Fatalf("first withdraw after lapse %d %s", code, body)
			}
			if code, body := c.withdraw(t, second); code != http.StatusOK {
				t.Fatalf("second withdraw after lapse %d %s", code, body)
			}
			if n := scalar(t, `SELECT count(*) FROM profiles WHERE id = ANY($1)`, []uuid.UUID{c.coach, c.athlete}); n != 0 {
				t.Fatalf("profiles left %d", n)
			}
			// 依頼は依頼者の退会で消え、支払いは canceled の確定状態で残る。
			var status string
			var requestNull, payerNull bool
			queryRowArgs(t, `SELECT status, request_id IS NULL, payer_id IS NULL FROM review_payments WHERE payment_intent_id=$1`, []any{c.intent}, &status, &requestNull, &payerNull)
			if status != "canceled" || !requestNull || !payerNull {
				t.Fatalf("payment status=%s request_null=%v payer_null=%v", status, requestNull, payerNull)
			}
			// tick を回しても状態は変わらない（解放・capture の対象にならない）。
			if rec := tick(t, c.h, "tick-secret"); rec.Code != http.StatusOK {
				t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
			}
			if got := c.paymentStatus(t); got != "canceled" {
				t.Fatalf("status after final tick %s", got)
			}
			if n := scalar(t, `SELECT count(*) FROM coach_earnings WHERE review_request_id=$1`, c.request); n != 0 {
				t.Fatalf("earnings for uncaptured payment %d", n)
			}
			captured, _ := c.f.calls()
			if slices.Contains(captured, c.intent) {
				t.Fatal("captured on stripe")
			}
			if n := c.refundCount(); n != 0 {
				t.Fatalf("refunds %d", n)
			}
			c.expectNoOrphan(t)
		})
	}
}

// テスト項目3・4・5：capture が一度失敗しても tick の拾い直しで確定すれば、従来どおり報酬が1件だけ記録されてリンクが張られ、
// コーチの新しい止め条件は外れる（送金前は既存の coach_earnings_unpaid で止まる）。両者が退会しても支払いは captured のまま、
// 返金されず、報酬とのリンクがあるので孤児にならない。capture は Stripe に1回しか成功させない。
func TestCaptureRetriedThenBothWithdrawKeepsSettlement(t *testing.T) {
	for _, coachFirst := range []bool{true, false} {
		name := "athlete first"
		if coachFirst {
			name = "coach first"
		}
		t.Run(name, func(t *testing.T) {
			c := returnedWithCaptureFailure(t, 1)
			c.expectCoachBlocked(t)
			if rec := tick(t, c.h, "tick-secret"); rec.Code != http.StatusOK {
				t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
			}
			if got := c.paymentStatus(t); got != "captured" {
				t.Fatalf("status after retried capture %s", got)
			}
			var earningCoach string
			queryRowArgs(t, `SELECT coach_id::text FROM coach_earnings WHERE review_request_id=$1`, []any{c.request}, &earningCoach)
			if earningCoach != c.coach.String() {
				t.Fatalf("earning coach %s", earningCoach)
			}
			// 送金前のコーチは既存の止め条件で止まる（新しい止め条件ではない）。
			if code, body := c.withdraw(t, c.tc); code != http.StatusConflict || !strings.Contains(body, `"coach_earnings_unpaid"`) {
				t.Fatalf("coach withdraw before payout %d %s", code, body)
			}
			markCoachEarningsPaid(t, c.coach.String())
			first, second := c.tc, c.tu
			if !coachFirst {
				first, second = c.tu, c.tc
			}
			if code, body := c.withdraw(t, first); code != http.StatusOK {
				t.Fatalf("first withdraw %d %s", code, body)
			}
			if code, body := c.withdraw(t, second); code != http.StatusOK {
				t.Fatalf("second withdraw %d %s", code, body)
			}
			if got := c.paymentStatus(t); got != "captured" {
				t.Fatalf("status after both withdrew %s", got)
			}
			if n := scalar(t, `SELECT count(*) FROM coach_earnings WHERE review_request_id=$1`, c.request); n != 1 {
				t.Fatalf("earnings %d", n)
			}
			if n := scalar(t, `SELECT count(*) FROM review_payment_earning_links l JOIN review_payments p ON p.id = l.payment_id WHERE p.payment_intent_id=$1`, c.intent); n != 1 {
				t.Fatalf("earning links %d", n)
			}
			if rec := tick(t, c.h, "tick-secret"); rec.Code != http.StatusOK {
				t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
			}
			captured, _ := c.f.calls()
			if n := len(slices.DeleteFunc(slices.Clone(captured), func(s string) bool { return s != c.intent })); n != 1 {
				t.Fatalf("captures on stripe %d", n)
			}
			if n := c.refundCount(); n != 0 {
				t.Fatalf("refunds %d", n)
			}
			c.expectNoOrphan(t)
		})
	}
}

// テスト項目4：capture に失敗しない通常の返却では、返却直後に確定し、コーチの新しい止め条件に当たらない（既存挙動）。
func TestReturnedCapturedReviewDoesNotTriggerUnsettledBlocker(t *testing.T) {
	c := returnedWithCaptureFailure(t, 0)
	if got := c.paymentStatus(t); got != "captured" {
		t.Fatalf("status %s", got)
	}
	code, body := c.withdraw(t, c.tc)
	if strings.Contains(body, `"review_payment_unsettled"`) {
		t.Fatalf("blocked by unsettled blocker %d %s", code, body)
	}
}
