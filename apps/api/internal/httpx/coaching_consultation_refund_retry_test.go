package httpx_test

// 本体 #2495：相談返金が failed になったあと、定期処理（tick）が間隔をあけて作り直し、
// 上限まで失敗し続けたら作り直しを止めて運営通知を出す。

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

// failedConsultationRefund は、支払い済み相談を辞退させ、返金を failed にした状態を作る。
func failedConsultationRefund(t *testing.T, mutate ...func(*config.Config)) (http.Handler, *fakeStripe, string) {
	t.Helper()
	fakeCoachingCloudinary(t)
	h, f := setupStripeConfig(t, func(c *config.Config) {
		for _, m := range mutate {
			m(c)
		}
	})
	owner, coach, root := endedCashRoom(t, h)
	path := "/v1/coaching/contracts/" + root + "/consultations"
	c := consultationDraft(t, h, owner, path, uuid.NewString(), "返金の自動再試行")
	consultationAction(t, h, owner, c.ID, "submit", nil)
	if code := payConsultation(t, h, c.ID, 1200); code != 200 {
		t.Fatal(code)
	}
	consultationAction(t, h, coach, c.ID, "decline", nil)
	f.refundResultStatus = "failed"
	if r := tick(t, h, "tick-secret"); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	var state, status string
	queryRowArgs(t, `SELECT payment_state FROM coaching_consultations WHERE id=$1`, []any{c.ID}, &state)
	queryRowArgs(t, `SELECT status FROM coaching_consultation_refunds WHERE consultation_id=$1`, []any{c.ID}, &status)
	if state != "refund_pending" || status != "failed" || len(f.refundList()) != 1 {
		t.Fatalf("failed refund setup state=%s status=%s refunds=%+v", state, status, f.refundList())
	}
	return h, f, c.ID
}

func TestConsultationFailedRefundRecreatedByTick(t *testing.T) {
	h, f, id := failedConsultationRefund(t)

	// 間隔（最後の失敗から1時間）をあける前は作り直さない。
	f.refundResultStatus = "succeeded"
	if r := tick(t, h, "tick-secret"); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	var rows int
	queryRowArgs(t, `SELECT count(*) FROM coaching_consultation_refunds WHERE consultation_id=$1`, []any{id}, &rows)
	if rows != 1 || len(f.refundList()) != 1 {
		t.Fatalf("recreated before interval rows=%d refunds=%+v", rows, f.refundList())
	}

	// 間隔を過ぎたら tick が作り直してそのまま実行し、成功で完了状態になる。
	execSQLArgs(t, `UPDATE coaching_consultation_refunds SET updated_at=now()-interval '2 hours' WHERE consultation_id=$1`, id)
	if r := tick(t, h, "tick-secret"); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	var state string
	queryRowArgs(t, `SELECT payment_state FROM coaching_consultations WHERE id=$1`, []any{id}, &state)
	queryRowArgs(t, `SELECT count(*) FROM coaching_consultation_refunds WHERE consultation_id=$1 AND status='succeeded'`, []any{id}, &rows)
	if state != "refunded" || rows != 1 || len(f.refundList()) != 2 {
		t.Fatalf("retry state=%s succeeded=%d refunds=%+v", state, rows, f.refundList())
	}
	// 作り直した返金は新しい操作IDで、失敗した分とは別物として作られる。
	first := f.refundList()[0].Get("metadata[ticket_refund_id]")
	second := f.refundList()[1].Get("metadata[ticket_refund_id]")
	if first == "" || second == "" || first == second {
		t.Fatalf("refund operations %q %q", first, second)
	}

	// 完了後は何度 tick しても二重返金にならない。
	if r := tick(t, h, "tick-secret"); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	if len(f.refundList()) != 2 {
		t.Fatalf("double refund %+v", f.refundList())
	}
}

func TestConsultationFailedRefundExhaustedNotifiesOperator(t *testing.T) {
	opsTo := "ops-consult-refund-" + uuid.NewString() + "@example.com"
	h, f, id := failedConsultationRefund(t, func(c *config.Config) { c.OpsAlertEmail = opsTo })

	// 合計5回失敗した状態にする（既存の1回＋4回）。間隔は十分過ぎている。
	for i := 0; i < 4; i++ {
		execSQLArgs(t, `INSERT INTO coaching_consultation_refunds(id,consultation_id,status,stripe_refund_id,created_at,updated_at)
			VALUES ($1,$2,'failed',$3,now()-interval '2 days',now()-interval '2 days')`,
			uuid.NewString(), id, "re_exhausted_"+uuid.NewString())
	}
	f.refundResultStatus = "succeeded"
	before := operatorMailCount()
	if r := tick(t, h, "tick-secret"); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	var state string
	var rows int
	queryRowArgs(t, `SELECT payment_state FROM coaching_consultations WHERE id=$1`, []any{id}, &state)
	queryRowArgs(t, `SELECT count(*) FROM coaching_consultation_refunds WHERE consultation_id=$1`, []any{id}, &rows)
	if state != "refund_pending" || rows != 5 || len(f.refundList()) != 1 {
		t.Fatalf("exhausted state=%s rows=%d refunds=%+v", state, rows, f.refundList())
	}
	// 知らせは運営アラート（OPS_ALERT_EMAIL）へ1通だけ。運営者通知メールには送らない（差分監査 N-1）。
	sent := mailsSentTo(opsTo)
	if len(sent) != 1 || !strings.Contains(sent[0].Subject, "返金") || !strings.Contains(sent[0].Text, id) {
		t.Fatalf("ops alerts %+v, want one naming the consultation", sent)
	}
	if got := operatorMailCount() - before; got != 0 {
		t.Fatalf("operator notice mails = %d, want 0", got)
	}

	// 次の tick でも作り直さず、運営アラートも重ねて送らない。
	if r := tick(t, h, "tick-secret"); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	if got := len(mailsSentTo(opsTo)); got != 1 || len(f.refundList()) != 1 {
		t.Fatalf("after second tick alerts=%d refunds=%+v", got, f.refundList())
	}
}

// 差分監査 M-1：上限まで失敗した相談が一覧の上限（50件）を埋めても、作り直せる相談は押し出されない。
func TestConsultationFailedRefundRetryNotStarvedByExhausted(t *testing.T) {
	h, f, id := failedConsultationRefund(t)

	// 上限（5回）まで失敗した相談を51件、作り直し対象より古い失敗として作る。
	for i := 0; i < 51; i++ {
		clone := uuid.NewString()
		execSQLArgs(t, `INSERT INTO coaching_consultations
			SELECT (jsonb_populate_record(NULL::coaching_consultations,
				to_jsonb(c) || jsonb_build_object('id', $2::text, 'payment_intent_id', 'pi_exhausted_' || $2::text, 'checkout_session_id', 'cs_exhausted_' || $2::text, 'request_key', $2::text))).*
			FROM coaching_consultations c WHERE c.id=$1`, id, clone)
		for j := 0; j < 5; j++ {
			execSQLArgs(t, `INSERT INTO coaching_consultation_refunds(id,consultation_id,status,stripe_refund_id,created_at,updated_at)
				VALUES ($1,$2,'failed',$3,now()-interval '3 days',now()-interval '3 days')`,
				uuid.NewString(), clone, "re_exhausted_"+uuid.NewString())
		}
	}
	execSQLArgs(t, `UPDATE coaching_consultation_refunds SET updated_at=now()-interval '2 hours' WHERE consultation_id=$1`, id)
	f.refundResultStatus = "succeeded"
	if r := tick(t, h, "tick-secret"); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	var state string
	queryRowArgs(t, `SELECT payment_state FROM coaching_consultations WHERE id=$1`, []any{id}, &state)
	if state != "refunded" {
		t.Fatalf("retryable consultation starved: state=%s refunds=%d", state, len(f.refundList()))
	}
}
