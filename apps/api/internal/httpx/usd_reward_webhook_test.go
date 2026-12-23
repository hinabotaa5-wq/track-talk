package httpx_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestUSDRewardWebhooks(t *testing.T) {
	for _, kind := range []string{"refund", "dispute", "late"} {
		t.Run(kind, func(t *testing.T) {
			x := newUSDPremiumRewardFixture(t)
			x.setTerms(t, 7000)
			pi := "pi_" + uuid.NewString()
			execSQLArgs(t, "UPDATE order_records SET payment_id=$1 WHERE order_id=$2", pi, x.orderID)
			t.Cleanup(func() {
				execSQLArgs(t, "DELETE FROM usd_reward_adjustments WHERE reward_id IN (SELECT id FROM coach_reward_records WHERE order_id=$1)", x.orderID)
				execSQLArgs(t, "DELETE FROM usd_reward_events WHERE order_id=$1", x.orderID)
				execSQLArgs(t, "DELETE FROM fraud_disputes WHERE payment_intent_id=$1", pi)
			})
			if kind != "late" {
				x.respond(t)
			}
			logs := captureLogs(t)
			send := func(event, id, status, reason string, amount int64) {
				t.Helper()
				obj := map[string]any{"id": id, "status": status, "reason": reason, "currency": "usd", "payment_intent": pi, "amount": amount}
				rec := stripeWebhook(t, x.h, testWebhookSecret, event, obj)
				if rec.Code != http.StatusOK {
					t.Fatalf("%s: %d", event, rec.Code)
				}
			}
			check := func(status string) {
				t.Helper()
				if scalar(t, "SELECT count(*) FROM coach_reward_records WHERE order_id=$1 AND status=$2", x.orderID, status) != 2 {
					t.Fatalf("expected two %s rewards", status)
				}
			}
			if kind == "refund" {
				send("refund.created", "re_1_"+pi, "succeeded", "requested_by_customer", 100)
				check("accrued")
				if !strings.Contains(logs.String(), "tax_review") {
					t.Fatal("missing tax review")
				}
				send("refund.updated", "re_2_"+pi, "succeeded", "requested_by_customer", x.total-100)
				send("refund.updated", "re_2_"+pi, "succeeded", "requested_by_customer", x.total-100)
				check("cancelled")
				return
			}
			if kind == "dispute" {
				for _, reason := range []string{"product_not_received", ""} {
					send("charge.dispute.closed", "dp_"+reason+pi, "lost", reason, x.total)
					check("accrued")
				}
				if !strings.Contains(logs.String(), "manual_review") {
					t.Fatal("missing review")
				}
				send("charge.dispute.updated", "dp_f_"+pi, "under_review", "fraudulent", x.total)
				check("accrued")
			}
			send("charge.dispute.closed", "dp_f_"+pi, "lost", "fraudulent", x.total)
			if kind == "late" {
				if !strings.Contains(logs.String(), "missing_reward") {
					t.Fatal("missing reward not logged")
				}
				x.respond(t)
			}
			check("cancelled")
			send("charge.dispute.closed", "dp_f_"+pi, "won", "fraudulent", x.total)
			send("charge.dispute.closed", "dp_f_"+pi, "won", "fraudulent", x.total)
			check("accrued")
		})
	}
}
