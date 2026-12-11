package httpx_test

// 本体 #1594: 返金の理由分類制（区分2は提供済み分の報酬を差し引かない）と、
// 未成年の当月累計上限（追加質問含む・クーポン適用後・返金確定分を除く）。

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func (x capturedFixture) refundCategory(t *testing.T, category string) int {
	t.Helper()
	body := map[string]any{"source": "review", "reason": "運営確認済み"}
	if category != "" {
		body["reason_category"] = category
	}
	rec := doJSON(t, x.h, http.MethodPost, "/v1/admin/coaching/payments/"+x.payment+"/refund", x.admin, body)
	return rec.Code
}

// T1: 理由区分が欠落・不正なら 422 で、返金操作を作らない。
func TestCapturedRefundCategoryRequired(t *testing.T) {
	x := newCapturedFixture(t)
	if code := x.refundCategory(t, ""); code != http.StatusUnprocessableEntity {
		t.Fatalf("missing category %d", code)
	}
	if code := x.refundCategory(t, "unknown"); code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid category %d", code)
	}
	if scalar(t, `SELECT count(*) FROM captured_payment_refunds`) != 0 {
		t.Fatal("refund operation created without category")
	}
	if reviewPaymentStatus(t, x.request) != "captured" {
		t.Fatal("payment state changed without category")
	}
}

// T4: 区分2・全額返金・報酬未送金 → 除外されず通常どおり支払われる。
func TestCapturedRefundOtherCategoryUnpaidEarningPaid(t *testing.T) {
	x := newCapturedFixture(t)
	x.eligible(t)
	if code := x.refundCategory(t, "other"); code != http.StatusAccepted {
		t.Fatalf("refund %d", code)
	}
	if reviewPaymentStatus(t, x.request) != "refunded" {
		t.Fatal("not refunded")
	}
	if scalar(t, `SELECT count(*) FROM captured_refund_earnings WHERE excluded`) != 0 {
		t.Fatal("other-category refund excluded the earning")
	}
	if scalar(t, `SELECT count(*) FROM coach_refund_adjustments`) != 0 {
		t.Fatal("other-category refund created an offset")
	}
	x.addEarning(t, 4000)
	x.run(t)
	if got := transferTotal(t, x.f); got != 5050 {
		t.Fatalf("transfer %d, want 1050+4000", got)
	}
}

// T5: 区分2・全額返金・報酬送金済み → 相殺台帳を作らない。
func TestCapturedRefundOtherCategoryPaidEarningNoOffset(t *testing.T) {
	x := newCapturedFixture(t)
	x.paid(t)
	if code := x.refundCategory(t, "other"); code != http.StatusAccepted {
		t.Fatalf("refund %d", code)
	}
	if scalar(t, `SELECT count(*) FROM coach_refund_adjustments`) != 0 {
		t.Fatal("other-category refund created an offset for a paid earning")
	}
	if scalar(t, `SELECT count(*) FROM captured_refund_earnings WHERE excluded`) != 0 {
		t.Fatal("other-category refund excluded the earning")
	}
}

// T6: 区分2の返金が pending の間も報酬は保留されない。
func TestCapturedRefundOtherCategoryPendingDoesNotHold(t *testing.T) {
	x := newCapturedFixture(t)
	x.eligible(t)
	x.f.mu.Lock()
	x.f.ticketRefundStatus = "pending"
	x.f.mu.Unlock()
	if code := x.refundCategory(t, "other"); code != http.StatusAccepted {
		t.Fatalf("refund %d", code)
	}
	if reviewPaymentStatus(t, x.request) != "refund_pending" {
		t.Fatal("not refund_pending")
	}
	x.addEarning(t, 4000)
	x.run(t)
	if got := transferTotal(t, x.f); got != 5050 {
		t.Fatalf("transfer %d, want 1050+4000 (pending other-category refund must not hold)", got)
	}
}

// T8: 区分なし部分返金の後に区分2で残額を返金 → 既存の按分減額だけが残る。
func TestCapturedRefundOtherCategoryRemainderAfterPartial(t *testing.T) {
	x := newCapturedFixture(t)
	x.eligible(t)
	x.dashboard(t, "refund.created", "re_part_other", 500, "succeeded")
	if netOffset(t) != 350 {
		t.Fatalf("offset %d, want 350", netOffset(t))
	}
	if code := x.refundCategory(t, "other"); code != http.StatusAccepted {
		t.Fatalf("remainder refund %d", code)
	}
	if reviewPaymentStatus(t, x.request) != "refunded" || x.refundedYen(t) != 1500 {
		t.Fatalf("state %s refunded %d", reviewPaymentStatus(t, x.request), x.refundedYen(t))
	}
	if netOffset(t) != 350 {
		t.Fatalf("offset %d, want 350 (remainder must not add deduction)", netOffset(t))
	}
	if scalar(t, `SELECT count(*) FROM captured_refund_earnings WHERE excluded`) != 0 {
		t.Fatal("remainder refund excluded the earning")
	}
}

// T9: 区分2返金の後に報酬が記録されても減額されない。
func TestCapturedRefundOtherCategoryEarningRecordedLater(t *testing.T) {
	x := newCapturedFixture(t)
	execSQLArgs(t, `DELETE FROM review_payment_earning_links WHERE payment_id=$1`, x.payment)
	execSQLArgs(t, `DELETE FROM coach_earnings WHERE coach_id=$1`, x.coach)
	if code := x.refundCategory(t, "other"); code != http.StatusAccepted {
		t.Fatalf("refund %d", code)
	}
	execSQLArgs(t, `INSERT INTO coach_earnings(id,coach_id,source,review_request_id,gross_yen,share_percent,amount_yen,confirmed_at) VALUES(gen_random_uuid(),$1,'review',$2,1500,70,1050,now())`, x.coach, x.request)
	if scalar(t, `SELECT count(*) FROM coach_refund_adjustments`) != 0 {
		t.Fatal("late earning was reduced by other-category refund")
	}
}

// 未成年累計の土台: 本人の当月カード請求を直接作る。
func seedMinorCardPayment(t *testing.T, user uuid.UUID, amount, refunded int, status string, capturedAt string) {
	t.Helper()
	execSQLArgs(t, `INSERT INTO review_payments(id,payer_id,method,amount_yen,refunded_yen,checkout_session_id,checkout_url,session_expires_at,payment_intent_id,status,captured_at,authorized_at)
		VALUES(gen_random_uuid(),$1,'card',$2,$3,'cs_'||gen_random_uuid()::text,'https://example.invalid',now()+interval '1 hour','pi_'||gen_random_uuid()::text,$4,`+capturedAt+`,`+capturedAt+`)`,
		user, amount, refunded, status)
}

// T10・T11・T12・T14: 累計の境界・返金確定分の除外・月跨ぎ・決済画面の分。
func TestMinorMonthlyCumulativeLimit(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupCoachChoice(t)
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	minor, tm := demoUser(t, h, time.Date(time.Now().Year()-14, 1, 1, 0, 0, 0, 0, time.UTC))

	// 前月の請求は当月累計に入らない。
	seedMinorCardPayment(t, minor, 10000, 0, "captured", `date_trunc('month',now() AT TIME ZONE 'Asia/Tokyo') AT TIME ZONE 'Asia/Tokyo' - interval '1 day'`)
	// 当月累計 10,000円: 確定 8,000円 + 一部返金済み（請求10,000円・返金確定8,500円で1,500円分）
	// + 追加質問 500円。返金確定分は除き、追加質問は含める。
	seedMinorCardPayment(t, minor, 8000, 0, "captured", `now()`)
	seedMinorCardPayment(t, minor, 10000, 8500, "partially_refunded", `now()`)
	var seedRequest uuid.UUID
	queryRowArgs(t, `INSERT INTO review_requests(id,requester_id,tier,event,focus,video_public_id,status,due_at,coach_id)
		VALUES(gen_random_uuid(),$1,'coach','100m',ARRAY['start'],'seed-'||gen_random_uuid()::text,'returned',now(),$2) RETURNING id`, []any{minor, coach}, &seedRequest)
	execSQLArgs(t, `INSERT INTO coaching_consultations(id,requester_id,coach_id,request_key,review_request_id,minor,funding,price_yen,share_percent,status,payment_state,payment_intent_id,paid_at)
		VALUES(gen_random_uuid(),$1,$2,gen_random_uuid(),$3,true,'cash',500,70,'offered','paid','pi_minor_cumulative',now())`, minor, coach, seedRequest)

	// スタンダード（1,000円）は累計 11,000円になるため遮断される。
	body := reviewBodyFor(t, h, tm)
	body["method"] = "card"
	body["guardian_permission"] = true
	body["requested_coach_id"] = coach.String()
	rec := doJSON(t, h, "POST", "/v1/coaching/requests", tm, body)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "minor_purchase_amount_limit") {
		t.Fatalf("cumulative block %d %s", rec.Code, rec.Body.String())
	}

	// 返金がさらに確定して累計が 9,000円になれば、1,000円の申込みはちょうど10,000円で通る。
	execSQLArgs(t, `UPDATE review_payments SET refunded_yen=9500 WHERE payer_id=$1 AND status='partially_refunded'`, minor)
	rec = doJSON(t, h, "POST", "/v1/coaching/requests", tm, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("after refund settled %d %s", rec.Code, rec.Body.String())
	}
	// 決済画面を開いた分（pending・未失効 1,000円）も累計に入るため、次の申込みは遮断される。
	rec = doJSON(t, h, "POST", "/v1/coaching/requests", tm, body)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "minor_purchase_amount_limit") {
		t.Fatalf("pending checkout counts %d %s", rec.Code, rec.Body.String())
	}
}

// T13: 成人は累計チェックの対象外。
func TestAdultMonthlyCumulativeNotLimited(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupCoachChoice(t)
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	adult, tu := demoRequester(t, h, admin)
	seedMinorCardPayment(t, adult, 50000, 0, "captured", `now()`)
	body := reviewBodyFor(t, h, tu)
	body["method"] = "card"
	body["requested_coach_id"] = coach.String()
	delete(body, "guardian_permission")
	if rec := doJSON(t, h, "POST", "/v1/coaching/requests", tu, body); rec.Code != http.StatusCreated {
		t.Fatalf("adult create %d %s", rec.Code, rec.Body.String())
	}
}

// 監査 B-01: 決済画面の期限を過ぎてから遅れて届いた正規通知は、成立時点で
// 当月累計上限を再検査する。間に別の購入が成立していて上限を超える場合は
// 依頼を始めず、仮押さえを取り消す。上限内なら従来どおり始まる。
func TestMinorDelayedPaymentCompletionRechecksMonthlyLimit(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	setStandardPrice(t, coach, 6000)

	create := func(tm string) string {
		t.Helper()
		body := reviewBodyFor(t, h, tm)
		body["method"] = "card"
		body["guardian_permission"] = true
		body["requested_coach_id"] = coach.String()
		rec := createReviewWith(t, h, tm, "card", body)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create %d %s", rec.Code, rec.Body.String())
		}
		var id string
		queryRowArgs(t, `SELECT id FROM review_requests ORDER BY created_at DESC LIMIT 1`, nil, &id)
		// 決済画面の期限を過ぎた状態にする（支払い自体は期限内に成立し、通知だけ遅れた想定）。
		execSQLArgs(t, `UPDATE review_payments SET session_expires_at = now() - interval '1 hour' WHERE request_id=$1`, id)
		return id
	}
	requestStatus := func(id string) string {
		t.Helper()
		var status string
		queryRowArgs(t, `SELECT status FROM review_requests WHERE id=$1`, []any{id}, &status)
		return status
	}

	// 超過する側: 6,000円の画面を開いたあと、別の購入5,000円が成立してから遅延通知が届く。
	minor, tm := demoUser(t, h, time.Date(time.Now().Year()-14, 1, 1, 0, 0, 0, 0, time.UTC))
	id := create(tm)
	seedMinorCardPayment(t, minor, 5000, 0, "captured", `now()`)
	authorizeReview(t, h, id, "pi_minor_delayed_over")
	if s := requestStatus(id); s != "awaiting_payment" {
		t.Fatalf("over-limit request started: %s", s)
	}
	if s := reviewPaymentStatus(t, id); s != "canceled" && s != "refunded" {
		t.Fatalf("over-limit payment not released: %s", s)
	}

	// 上限内の側: 別の購入が3,000円なら、遅延通知でも合計9,000円で始まる。
	minor2, tm2 := demoUser(t, h, time.Date(time.Now().Year()-14, 1, 1, 0, 0, 0, 0, time.UTC))
	id2 := create(tm2)
	seedMinorCardPayment(t, minor2, 3000, 0, "captured", `now()`)
	authorizeReview(t, h, id2, "pi_minor_delayed_ok")
	if s := requestStatus(id2); s == "awaiting_payment" {
		t.Fatalf("within-limit request not started: %s", s)
	}
	if s := reviewPaymentStatus(t, id2); s != "authorized" && s != "captured" {
		t.Fatalf("within-limit payment status: %s", s)
	}
}
