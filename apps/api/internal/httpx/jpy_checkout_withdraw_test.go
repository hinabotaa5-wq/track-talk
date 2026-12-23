package httpx_test

// #2345：円の支払い画面を開いたままの退会を止め、すり抜けて親のない仮押さえができても
// Webhook・tick・payment_intent.canceled で必ず取り消し済みにする（USD は #1989 で対処済み）。

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

var withdrawConfirm = map[string]string{"confirm": "退会する"}

// unpaidCardReview は、カードで申し込み、支払い画面を開いただけ（pending）のところまで進める。
func unpaidCardReview(t *testing.T, h http.Handler, tu string) (requestID, session string) {
	t.Helper()
	body := reviewBodyFor(t, h, tu)
	body["method"] = "card"
	rec := createReviewWith(t, h, tu, "card", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID          string `json:"id"`
		Status      string `json:"status"`
		CheckoutURL string `json:"checkout_url"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if created.Status != "awaiting_payment" || created.CheckoutURL == "" {
		t.Fatalf("created %+v", created)
	}
	queryRowArgs(t, `SELECT checkout_session_id FROM review_payments WHERE request_id = $1`, []any{created.ID}, &session)
	return created.ID, session
}

func completeCardCheckout(t *testing.T, h http.Handler, session, intent string) {
	t.Helper()
	rec := stripeWebhook(t, h, testWebhookSecret, "checkout.session.completed", map[string]any{
		"id": session, "payment_status": "unpaid", "payment_intent": intent, "metadata": map[string]any{"kind": "review"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("webhook %d %s", rec.Code, rec.Body.String())
	}
}

func paymentStatusBySession(t *testing.T, session string) string {
	t.Helper()
	var status string
	queryRowArgs(t, `SELECT status FROM review_payments WHERE checkout_session_id = $1`, []any{session}, &status)
	return status
}

// テスト項目1・2：期限内の支払い画面があるあいだは 409 で止まり、何も消えない。期限が過ぎれば退会できる。
func TestWithdrawBlockedWhileJPYCheckoutOpen(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	uid, tu := demoRequester(t, h, "")
	id, session := unpaidCardReview(t, h, tu)

	rec := doJSON(t, h, http.MethodDelete, "/v1/me", tu, withdrawConfirm)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"open_review_checkout"`) ||
		!strings.Contains(rec.Body.String(), "お支払い画面を開いたままのお申し込みがあります") {
		t.Fatalf("withdraw with open checkout %d %s", rec.Code, rec.Body.String())
	}
	if n := scalar(t, `SELECT count(*) FROM profiles WHERE id=$1`, uid); n != 1 {
		t.Fatal("profile deleted despite blocker")
	}
	if n := scalar(t, `SELECT count(*) FROM review_requests WHERE id=$1`, id); n != 1 {
		t.Fatal("request deleted despite blocker")
	}
	if n := scalar(t, `SELECT count(*) FROM review_payments WHERE checkout_session_id=$1 AND payer_id=$2 AND status='pending'`, session, uid); n != 1 {
		t.Fatal("payment changed despite blocker")
	}

	// 期限切れの画面では払えないので、退会を止めない。
	execSQLArgs(t, `UPDATE review_payments SET session_expires_at = now() - interval '1 minute' WHERE checkout_session_id = $1`, session)
	if rec := doJSON(t, h, http.MethodDelete, "/v1/me", tu, withdrawConfirm); rec.Code != http.StatusOK {
		t.Fatalf("withdraw after checkout expired %d %s", rec.Code, rec.Body.String())
	}
	if n := scalar(t, `SELECT count(*) FROM profiles WHERE id=$1`, uid); n != 0 {
		t.Fatal("profile not deleted")
	}
}

// テスト項目3：依頼が消えた後に円の支払いが届いたら、仮押さえを取り消して canceled にする（payer_id の有無を問わない）。
// Stripe が一時的に断ったときは Webhook では取り消し損ねても、tick が拾い直して canceled にする。
func TestJPYPaymentAfterRequestGoneCanceled(t *testing.T) {
	for _, tc := range []struct {
		name       string
		withdraw   bool
		failCancel bool
	}{
		{"request deleted, payer kept", false, false},
		{"payer withdrew", true, false},
		{"payer withdrew, cancel fails once", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeCoachingCloudinary(t)
			h, f := setupStripe(t)
			uid, tu := demoRequester(t, h, "")
			id, session := unpaidCardReview(t, h, tu)
			if tc.withdraw {
				// 退会のブロック確認と支払いの競合ですり抜けた場合と同じ状態（依頼・本人とも消え、支払い行だけ残る）。
				execSQLArgs(t, `DELETE FROM profiles WHERE id=$1`, uid)
			} else {
				execSQLArgs(t, `DELETE FROM review_requests WHERE id=$1`, id)
			}
			var payerNull bool
			queryRowArgs(t, `SELECT payer_id IS NULL FROM review_payments WHERE checkout_session_id=$1 AND request_id IS NULL`, []any{session}, &payerNull)
			if payerNull != tc.withdraw {
				t.Fatalf("payer null %v", payerNull)
			}
			intent := "pi_card_gone_" + uuid.NewString()
			if tc.failCancel {
				f.mu.Lock()
				f.failCancels = 1
				f.mu.Unlock()
			}
			completeCardCheckout(t, h, session, intent)
			if tc.failCancel {
				if got := paymentStatusBySession(t, session); got != "authorized" {
					t.Fatalf("status after failed cancel %s", got)
				}
				execSQLArgs(t, `UPDATE review_payments SET authorized_at = now() - interval '2 minutes' WHERE checkout_session_id = $1`, session)
				if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK {
					t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
				}
			}
			if got := paymentStatusBySession(t, session); got != "canceled" {
				t.Fatalf("status %s", got)
			}
			if _, canceled := f.calls(); !slices.Contains(canceled, intent) {
				t.Fatalf("not canceled on stripe: %v", canceled)
			}
			if n := scalar(t, `SELECT count(*) FROM review_requests WHERE id=$1`, id); n != 0 {
				t.Fatalf("request recreated")
			}
			// 同じ完了通知の再送は何もしない。
			completeCardCheckout(t, h, session, intent)
			if got := paymentStatusBySession(t, session); got != "canceled" {
				t.Fatalf("status after resend %s", got)
			}
		})
	}
}

// テスト項目4：既にある親のない仮押さえ（request_id・payer_id とも NULL の authorized）は tick が取り消す。
// 確定済み（captured）の行は返金しない。Stripe 側で既に失効していた行は、tick を詰まらせず DB を canceled に寄せる。
func TestReleaseTickCancelsWithdrawnOrphanAuthorization(t *testing.T) {
	h, f := setupStripe(t)
	suffix := uuid.NewString()
	orphan := "pi_card_orphan_" + suffix
	gone := "pi_gone_orphan_" + suffix
	settled := "pi_card_settled_" + suffix
	t.Cleanup(func() {
		execSQLArgs(t, `DELETE FROM review_payments WHERE payment_intent_id = ANY($1)`, []string{orphan, gone, settled})
	})
	insert := `INSERT INTO review_payments (id, payer_id, request_id, method, amount_yen, checkout_session_id, checkout_url, session_expires_at, payment_intent_id, status, authorized_at, captured_at)
		VALUES (gen_random_uuid(), NULL, NULL, 'card', 1000, 'cs_'||$1, 'https://checkout.stripe.test/x', now() - interval '1 hour', $1, $2, now() - interval '1 hour',
			CASE WHEN $2 = 'captured' THEN now() - interval '1 hour' END)`
	execSQLArgs(t, insert, orphan, "authorized")
	execSQLArgs(t, insert, gone, "authorized")
	execSQLArgs(t, insert, settled, "captured")

	for range 2 {
		if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK {
			t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
		}
	}
	status := func(intent string) string {
		var s string
		queryRowArgs(t, `SELECT status FROM review_payments WHERE payment_intent_id = $1`, []any{intent}, &s)
		return s
	}
	if got := status(orphan); got != "canceled" {
		t.Fatalf("orphan %s", got)
	}
	if got := status(gone); got != "canceled" {
		t.Fatalf("already canceled on stripe %s", got)
	}
	if got := status(settled); got != "captured" {
		t.Fatalf("settled %s", got)
	}
	_, canceled := f.calls()
	if !slices.Contains(canceled, orphan) || slices.Contains(canceled, gone) {
		t.Fatalf("canceled %v", canceled)
	}
	for _, r := range f.refundList() {
		if r.Get("payment_intent") == settled {
			t.Fatalf("settled payment refunded %v", r)
		}
	}
}

// テスト項目5：payment_intent.canceled で、対応する円の支払いが authorized なら canceled にする。
// 確定済み（captured）は変えない。再送しても壊れない。対応する行がなくても 200 を返す。
func TestPaymentIntentCanceledSyncsReviewPayment(t *testing.T) {
	h, _ := setupStripe(t)
	payer := uuid.New()
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", token(t, payer), nil); rec.Code != http.StatusOK {
		t.Fatalf("me %d", rec.Code)
	}
	suffix := uuid.NewString()
	held := "pi_card_held_" + suffix
	settled := "pi_card_captured_" + suffix
	t.Cleanup(func() {
		execSQLArgs(t, `DELETE FROM review_payments WHERE payment_intent_id = ANY($1)`, []string{held, settled})
	})
	// 依頼が残っている行で確かめる（tick の解放の対象にならないよう、authorized_at は今にする）。
	insert := `INSERT INTO review_payments (id, payer_id, method, amount_yen, checkout_session_id, checkout_url, session_expires_at, payment_intent_id, status, authorized_at, captured_at)
		VALUES (gen_random_uuid(), $1, 'card', 1000, 'cs_'||$2, 'https://checkout.stripe.test/x', now(), $2, $3, now(),
			CASE WHEN $3 = 'captured' THEN now() END)`
	execSQLArgs(t, insert, payer, held, "authorized")
	execSQLArgs(t, insert, payer, settled, "captured")
	status := func(intent string) string {
		var s string
		queryRowArgs(t, `SELECT status FROM review_payments WHERE payment_intent_id = $1`, []any{intent}, &s)
		return s
	}
	send := func(intent string) {
		t.Helper()
		rec := stripeWebhook(t, h, testWebhookSecret, "payment_intent.canceled", map[string]any{"id": intent, "status": "canceled"})
		if rec.Code != http.StatusOK {
			t.Fatalf("webhook %s %d %s", intent, rec.Code, rec.Body.String())
		}
	}
	for range 2 {
		send(held)
		if got := status(held); got != "canceled" {
			t.Fatalf("held %s", got)
		}
		var canceledAt bool
		queryRowArgs(t, `SELECT canceled_at IS NOT NULL FROM review_payments WHERE payment_intent_id = $1`, []any{held}, &canceledAt)
		if !canceledAt {
			t.Fatal("canceled_at not set")
		}
	}
	send(settled)
	if got := status(settled); got != "captured" {
		t.Fatalf("captured changed to %s", got)
	}
	send("pi_unrelated_" + suffix)
}
