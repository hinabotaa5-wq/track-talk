package httpx_test

import (
	"github.com/google/uuid"
	"net/http"
	"strings"
	"testing"
)

func TestStandardRewardUSD(t *testing.T) {
	for _, scenario := range []string{"refund", "dispute", "conflict", "ineligible"} {
		t.Run(scenario, func(t *testing.T) {
			discount := scenario != "dispute"
			x := usdStandardFixtureCoupon(t, "GB", 5005, discount)
			x.complete(t, map[string]any{"country": "US", "state": "KY"})
			if (x.couponMn > 0) != discount {
				t.Fatal("unexpected discount")
			}
			var unit string
			queryRowArgs(t, "SELECT unit_id FROM commerce_units WHERE order_id=$1", []any{x.orderID}, &unit)
			manual := func(amount int) {
				rec := doJSON(t, x.h, http.MethodPost, "/v1/admin/coaching/rewards/accrue", x.admin, map[string]any{"coach_id": x.coach, "order_id": x.orderID, "unit_id": unit, "unit_kind": "single", "product": "standard", "base_currency": "USD", "base_amount_minor": amount})
				if rec.Code != 201 {
					t.Fatal(rec.Code, rec.Body)
				}
			}
			if scenario == "conflict" {
				manual(3000)
			}
			if scenario == "ineligible" {
				execSQLArgs(t, "UPDATE order_records SET coach_id=$2 WHERE order_id=$1", x.orderID, uuid.New())
			}
			logs := captureLogs(t)
			returnReview(t, x.h, x.coachTok, x.orderID)
			rows := rewardRows(t, x.orderID)
			switch scenario {
			case "conflict", "ineligible":
				if !strings.Contains(logs.String(), "order="+x.orderID+" unit="+unit+" reason="+scenario) {
					t.Fatalf("missing %s log", scenario)
				}
				if scenario == "conflict" && (len(rows) != 1 || rows[0].base != 3000) || scenario == "ineligible" && len(rows) != 0 {
					t.Fatal(rows)
				}
				return
			}
			if len(rows) != 1 || rows[0].unitID != unit || rows[0].base != 5005 || rows[0].reward != 3504 || rows[0].rate != 7000 {
				t.Fatal(rows)
			}
			if replay := doJSON(t, x.h, http.MethodPost, "/v1/coaching/requests/"+x.orderID+"/response", x.coachTok, responseBody()); replay.Code != http.StatusConflict {
				t.Fatal("unexpected replay status", replay.Code)
			}
			manual(5005)
			if len(rewardRows(t, x.orderID)) != 1 {
				t.Fatal("duplicate")
			}
			pi := "pi_" + uuid.NewString()
			execSQLArgs(t, "UPDATE order_records SET payment_id=$2 WHERE order_id=$1", x.orderID, pi)
			t.Cleanup(func() {
				execSQLArgs(t, "DELETE FROM usd_reward_adjustments WHERE reward_id IN (SELECT id FROM coach_reward_records WHERE order_id=$1)", x.orderID)
				execSQLArgs(t, "DELETE FROM usd_reward_events WHERE order_id=$1", x.orderID)
				execSQLArgs(t, "DELETE FROM fraud_disputes WHERE payment_intent_id=$1", pi)
			})
			event, id, status, reason := "refund.updated", "re_"+pi, "succeeded", "requested_by_customer"
			if scenario == "dispute" {
				event, id, status, reason = "charge.dispute.closed", "dp_"+pi, "lost", "fraudulent"
			}
			rec := stripeWebhook(t, x.h, testWebhookSecret, event, map[string]any{"id": id, "status": status, "reason": reason, "currency": "usd", "payment_intent": pi, "amount": x.total})
			if rec.Code != 200 || scalar(t, "SELECT count(*) FROM coach_reward_records WHERE order_id=$1 AND status='cancelled' AND cancellation_minor=3504", x.orderID) != 1 {
				t.Fatal("missing cancellation", rec.Code)
			}
		})
	}
}
