package httpx_test

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
)

// カード発行国の確認を追加質問・追加相談の都度払いにも広げた分の受け入れテスト。
// 単発（仮押さえの取消し）は review_payment_nonjp_test.go。即時確定の経路は、成果物を残さず全額返金にする。
// 偽 Stripe は pi_nonjp で始まる支払いを米国発行、pi_unknown で始まる支払いを発行国不明として答える。

// payConsultationWith は、指定した PaymentIntent で追加質問・追加相談の支払い完了を知らせる。
func payConsultationWith(t *testing.T, h http.Handler, id, intent string, amount int) int {
	t.Helper()
	var session string
	queryRowArgs(t, `SELECT checkout_session_id FROM coaching_consultations WHERE id=$1`, []any{id}, &session)
	r := stripeWebhook(t, h, testWebhookSecret, "checkout.session.completed", map[string]any{"id": session, "payment_status": "paid", "payment_intent": intent,
		"client_reference_id": id, "amount_total": amount, "currency": "jpy", "metadata": map[string]string{"kind": "consultation", "consultation_id": id}})
	return r.Code
}

func consultationCoachNotices(t *testing.T, consultation string) int {
	t.Helper()
	var n int
	queryRowArgs(t, `SELECT count(*) FROM notifications WHERE recipient_id=(SELECT coach_id FROM coaching_consultations WHERE id=$1) AND title LIKE '追加%が届きました'`, []any{consultation}, &n)
	return n
}

// 細目6：依頼側の追加質問を JP カードで払うと、従来どおり成立し、コーチに通知が届く。
func TestReviewConsultationJPCardDelivered(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, f := setupStripe(t)
	owner, _, root := answeredReviewRoom(t, h)
	c := consultationDraft(t, h, owner, "/v1/coaching/requests/"+root+"/consultations", uuid.NewString(), "次の大会ではどこを意識しますか")
	consultationAction(t, h, owner, c.ID, "submit", nil)
	if code := payConsultationWith(t, h, c.ID, "pi_consult_"+c.ID, 500); code != 200 {
		t.Fatalf("pay %d", code)
	}
	var status, state string
	queryRowArgs(t, `SELECT status,payment_state FROM coaching_consultations WHERE id=$1`, []any{c.ID}, &status, &state)
	if status != "offered" || state != "paid" {
		t.Fatalf("consultation %s %s", status, state)
	}
	if consultationCoachNotices(t, c.ID) != 1 {
		t.Fatal("coach not notified")
	}
	if len(f.refundList()) != 0 {
		t.Fatalf("refunds %v", f.refundList())
	}
}

// assertNonJPConsultationRefunded は、非JPカードの支払いで相談が成立せず、コーチに届かず、全額が返金されたことを確かめる。
func assertNonJPConsultationRefunded(t *testing.T, h http.Handler, f *fakeStripe, id, intent, amount string, coach string) {
	t.Helper()
	var status, state string
	queryRowArgs(t, `SELECT status,payment_state FROM coaching_consultations WHERE id=$1`, []any{id}, &status, &state)
	if status != "expired" || (state != "refund_pending" && state != "refunded") {
		t.Fatalf("consultation %s %s", status, state)
	}
	if consultationCoachNotices(t, id) != 0 {
		t.Fatal("coach notified for non-JP card")
	}
	if r := doJSON(t, h, "POST", "/v1/coaching/consultations/"+id+"/accept", coach, nil); r.Code == 200 {
		t.Fatal("coach could accept non-JP consultation")
	}
	for i := 0; i < 2; i++ {
		if r := tick(t, h, "tick-secret"); r.Code != 200 {
			t.Fatal(r.Body.String())
		}
	}
	queryRowArgs(t, `SELECT payment_state FROM coaching_consultations WHERE id=$1`, []any{id}, &state)
	if state != "refunded" {
		t.Fatalf("payment state %s", state)
	}
	var refunds int
	queryRowArgs(t, `SELECT count(*) FROM coaching_consultation_refunds WHERE consultation_id=$1`, []any{id}, &refunds)
	if refunds != 1 {
		t.Fatalf("refund rows %d", refunds)
	}
	list := f.refundList()
	if len(list) != 1 || list[0].Get("payment_intent") != intent || list[0].Get("amount") != amount {
		t.Fatalf("refunds %v", list)
	}
}

// 細目7：依頼側の追加質問を非JPカードで払うと、成立せず、コーチに届かず通知もなく、全額が返金される。
func TestReviewConsultationNonJPCardRefunded(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, f := setupStripe(t)
	owner, coach, root := answeredReviewRoom(t, h)
	c := consultationDraft(t, h, owner, "/v1/coaching/requests/"+root+"/consultations", uuid.NewString(), "次の大会ではどこを意識しますか")
	consultationAction(t, h, owner, c.ID, "submit", nil)
	intent := "pi_nonjp_consult_" + c.ID
	for i := 0; i < 2; i++ {
		if code := payConsultationWith(t, h, c.ID, intent, 500); code != 200 {
			t.Fatalf("pay %d: %d", i, code)
		}
	}
	assertNonJPConsultationRefunded(t, h, f, c.ID, intent, "500", coach)
	if offers := coachConsultationCount(t, c.ID); offers != 0 {
		t.Fatalf("earnings %d", offers)
	}
}

func coachConsultationCount(t *testing.T, id string) int {
	t.Helper()
	var n int
	queryRowArgs(t, `SELECT count(*) FROM coach_earnings WHERE consultation_id=$1`, []any{id}, &n)
	return n
}

// 細目8：発行国が取れない場合は従来どおり成立する。同じ完了の再送で二重成立・二重返金にならない。
func TestReviewConsultationUnknownCountryDelivered(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, f := setupStripe(t)
	owner, _, root := answeredReviewRoom(t, h)
	c := consultationDraft(t, h, owner, "/v1/coaching/requests/"+root+"/consultations", uuid.NewString(), "次の大会ではどこを意識しますか")
	consultationAction(t, h, owner, c.ID, "submit", nil)
	for i := 0; i < 2; i++ {
		if code := payConsultationWith(t, h, c.ID, "pi_unknown_consult_"+c.ID, 500); code != 200 {
			t.Fatalf("pay %d: %d", i, code)
		}
	}
	var status, state string
	queryRowArgs(t, `SELECT status,payment_state FROM coaching_consultations WHERE id=$1`, []any{c.ID}, &status, &state)
	if status != "offered" || state != "paid" {
		t.Fatalf("consultation %s %s", status, state)
	}
	if n := consultationCoachNotices(t, c.ID); n != 1 {
		t.Fatalf("coach notices %d", n)
	}
	if r := tick(t, h, "tick-secret"); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	if len(f.refundList()) != 0 {
		t.Fatalf("refunds %v", f.refundList())
	}
}

// 細目9：契約側の追加相談でも、非JPカードは成立しない。
func TestContractConsultationNonJPCardRefunded(t *testing.T) {
	h, f := setupStripe(t)
	owner, coach, root := endedCashRoom(t, h)
	c := consultationDraft(t, h, owner, "/v1/coaching/contracts/"+root+"/consultations", uuid.NewString(), "契約終了後の相談")
	consultationAction(t, h, owner, c.ID, "submit", nil)
	consultationAction(t, h, owner, c.ID, "checkout", nil)
	intent := "pi_nonjp_contract_" + c.ID
	for i := 0; i < 2; i++ {
		if code := payConsultationWith(t, h, c.ID, intent, 1200); code != 200 {
			t.Fatalf("pay %d: %d", i, code)
		}
	}
	assertNonJPConsultationRefunded(t, h, f, c.ID, intent, "1200", coach)
}
