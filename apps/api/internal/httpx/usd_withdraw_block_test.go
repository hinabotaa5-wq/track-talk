package httpx_test

// 本体 #1989：支払い画面を開いたままの USD 注文を退会・退任のブロッカーにし、
// 退会・退任後に届いた支払いは依頼を作らずに全額返金する。

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/hinata/track-talk/apps/api/internal/db"
)

const coachGoneBody = "選んだコーチが受付を終了したため、全額を返金します"

func expectOpenUSDCheckout(t *testing.T, what string, code int, body string) {
	t.Helper()
	if code != http.StatusConflict || !strings.Contains(body, `"open_usd_checkout"`) {
		t.Fatalf("%s: %d %s", what, code, body)
	}
}

func TestWithdrawBlockedWhileUSDCheckoutOpen(t *testing.T) {
	x := newUSDBlockFixture(t)
	rec := doJSON(t, x.h, http.MethodDelete, "/v1/me", x.tok, map[string]string{"confirm": "退会する"})
	expectOpenUSDCheckout(t, "requester withdraw", rec.Code, rec.Body.String())
	rec = doJSON(t, x.h, http.MethodPost, "/v1/coach/me/withdraw", x.coachTok, map[string]string{"confirm": "コーチをやめる"})
	expectOpenUSDCheckout(t, "coach withdraw", rec.Code, rec.Body.String())
	execSQLArgs(t, `UPDATE coach_profiles SET status='suspended', on_duty=false WHERE profile_id=$1`, x.coach)
	rec = doJSON(t, x.h, http.MethodPost, "/v1/admin/coaching/coaches/"+x.coach.String()+"/end", x.admin, map[string]any{})
	expectOpenUSDCheckout(t, "admin end", rec.Code, rec.Body.String())
	execSQLArgs(t, `UPDATE coach_profiles SET status='approved' WHERE profile_id=$1`, x.coach)
	if n := scalar(t, `SELECT count(*) FROM profiles WHERE id=$1`, x.uid); n != 1 {
		t.Fatal("requester deleted despite blocker")
	}

	// 期限切れ・閉じた・支払い済みのチェックアウトはブロッカーにならない（同じクエリで確かめる）。
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	q := db.New(conn)
	for _, update := range []string{
		`UPDATE commerce_us_checkouts SET reserved_until=now()-interval '2 minutes', stripe_expires_at=now()-interval '1 minute' WHERE order_id=$1`,
		`UPDATE commerce_us_checkouts SET closed_at=now() WHERE order_id=$1`,
		`UPDATE commerce_orders SET paid_at=now() WHERE order_id=$1`,
	} {
		execSQLArgs(t, `UPDATE commerce_us_checkouts SET reserved_until=now()+interval '20 minutes', stripe_expires_at=now()+interval '30 minutes', closed_at=NULL WHERE order_id=$1`, x.orderID)
		execSQLArgs(t, `UPDATE commerce_orders SET paid_at=NULL WHERE order_id=$1`, x.orderID)
		before, err := q.WithdrawBlockers(ctx, x.uid)
		if err != nil || !before.OpenUsdCheckout {
			t.Fatalf("reset: %+v %v", before, err)
		}
		execSQLArgs(t, update, x.orderID)
		after, err := q.WithdrawBlockers(ctx, x.uid)
		if err != nil || after.OpenUsdCheckout {
			t.Fatalf("requester still blocked after %q: %v", update, err)
		}
		coach, err := q.CoachWithdrawBlockers(ctx, x.coach)
		if err != nil || coach.OpenUsdCheckout {
			t.Fatalf("coach still blocked after %q: %v", update, err)
		}
	}
}

// 依頼者がいなくなった後に支払いが届いたら、依頼を作らず全額返金し、通知は送らない。
func TestUSDPaymentAfterRequesterWithdrawalRefunds(t *testing.T) {
	x := newUSDBlockFixture(t)
	execSQLArgs(t, `DELETE FROM profiles WHERE id=$1`, x.uid)
	x.complete(t, map[string]any{"country": "US", "state": "KY"})
	x.complete(t, map[string]any{"country": "US", "state": "KY"})
	if n := scalar(t, `SELECT count(*) FROM review_requests WHERE id=$1`, x.orderID); n != 0 {
		t.Fatalf("request created: %d", n)
	}
	if n := scalar(t, `SELECT count(*) FROM commerce_unit_transitions WHERE idempotency_key LIKE 'fulfillment_blocked:%' AND reason_code='requester_withdrawn' AND order_id=$1`, x.orderID); n == 0 {
		t.Fatal("no blocked record")
	}
	for i := 0; i < 2; i++ {
		if rec := tick(t, x.h, "tick-secret"); rec.Code != http.StatusOK {
			t.Fatalf("tick %d: %d %s", i, rec.Code, rec.Body)
		}
	}
	if refunds := x.fake.refundList(); len(refunds) != 1 {
		t.Fatalf("refunds %v", refunds)
	}
	if n := scalar(t, `SELECT count(*) FROM notifications WHERE recipient_id=$1`, x.uid); n != 0 {
		t.Fatalf("notice to withdrawn requester: %d", n)
	}
}

// 指名先のコーチが退会・登録終了した後に支払いが届いたら、全額返金して依頼者に知らせる。
func TestUSDPaymentAfterCoachEndedRefunds(t *testing.T) {
	for _, status := range []string{"withdrawn", "ended"} {
		t.Run(status, func(t *testing.T) {
			x := newUSDBlockFixture(t)
			execSQLArgs(t, `UPDATE coach_profiles SET status=$2, on_duty=false WHERE profile_id=$1`, x.coach, status)
			x.complete(t, map[string]any{"country": "US", "state": "KY"})
			x.complete(t, map[string]any{"country": "US", "state": "KY"})
			x.expectRefunded(t, "coach_withdrawn", coachGoneBody)
		})
	}
}
