package httpx_test

// #2156: 支払い済みで回答前の USD 申込みがあるあいだは、依頼者を退会させない（JPY と同じ扱い）。

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestWithdrawBlockedByPaidUSDOrder(t *testing.T) {
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	for _, tc := range []struct {
		name, product, state string
		provisioned, block   bool
	}{
		{"standard paid before answer", "standard", "in_progress", false, true},
		{"premium partly answered", "premium", "in_progress", false, true},
		{"refund pending", "standard", "canceled_awaiting_refund", false, true},
		{"provision completed", "standard", "terminal", true, false},
		{"refunded", "standard", "canceled_refunded", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			uid, tok := demoRequester(t, h, admin)
			orderID := uuid.NewString()
			provisioned := "NULL"
			if tc.provisioned {
				provisioned = "now()"
			}
			execSQLArgs(t, `INSERT INTO commerce_orders(order_id,user_id,coach_id,product,state,is_test,paid_at,provision_completed_at)
				VALUES($1,$2,gen_random_uuid(),$3,$4,false,now(),`+provisioned+`)`, orderID, uid, tc.product, tc.state)
			t.Cleanup(func() { execSQLArgs(t, `DELETE FROM commerce_orders WHERE order_id=$1`, orderID) })
			if !tc.provisioned && tc.state == "in_progress" {
				execSQLArgs(t, `INSERT INTO review_requests(id,requester_id,tier,event,focus,video_public_id,status,due_at)
					VALUES($1,$2,'coach','100m',ARRAY['start'],$3,'in_review',now()+interval '1 day')`, orderID, uid, "vid-"+orderID)
			}
			rec := doJSON(t, h, http.MethodDelete, "/v1/me", tok, map[string]string{"confirm": "退会する"})
			if tc.block {
				if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"review_in_progress"`) {
					t.Fatalf("withdraw %d %s, want 409 review_in_progress", rec.Code, rec.Body.String())
				}
				if n := scalar(t, `SELECT count(*) FROM profiles WHERE id=$1`, uid); n != 1 {
					t.Fatal("profile deleted")
				}
				if tc.state == "in_progress" {
					if n := scalar(t, `SELECT count(*) FROM review_requests WHERE id=$1`, orderID); n != 1 {
						t.Fatal("request deleted")
					}
				}
			} else if rec.Code != http.StatusOK {
				t.Fatalf("withdraw %d %s, want 200", rec.Code, rec.Body.String())
			}
		})
	}
}
