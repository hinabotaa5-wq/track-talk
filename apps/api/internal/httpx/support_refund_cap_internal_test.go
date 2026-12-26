package httpx

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/stripe"
)

func TestStripeRefundedTotalSkipsFailedAndCanceled(t *testing.T) {
	refunds := []stripe.Refund{
		{ID: "re_1", Amount: 1000, Status: "succeeded"},
		{ID: "re_2", Amount: 500, Status: "pending"},
		{ID: "re_3", Amount: 300, Status: "requires_action"},
		{ID: "re_4", Amount: 2000, Status: "failed"},
		{ID: "re_5", Amount: 4000, Status: "canceled"},
	}
	for _, r := range refunds[1:3] {
		if _, err := stripeRefundedTotal([]stripe.Refund{refunds[0], r}, 10000); err != errExternalRefundPending {
			t.Fatalf("%s: %v", r.Status, err)
		}
	}
	if got, err := stripeRefundedTotal(append(refunds[3:], refunds[0]), 10000); err != nil || got != 1000 {
		t.Fatalf("total=%d err=%v", got, err)
	}
}

func TestCapSupportRefund(t *testing.T) {
	intent := "pi_support_cap"
	cases := []struct {
		name    string
		refunds []stripe.Refund
		amount  int32
		want    int32
	}{
		{"返金なしならそのまま", nil, 9000, 9000},
		{"先の一部返金を超えない", []stripe.Refund{{ID: "re_a", Amount: 3000, Status: "succeeded"}}, 9000, 7000},
		{"残りより少ない額はそのまま", []stripe.Refund{{ID: "re_a", Amount: 3000, Status: "succeeded"}}, 5000, 5000},
		{"失敗した返金は数えない", []stripe.Refund{{ID: "re_a", Amount: 9000, Status: "failed"}}, 9000, 9000},
		{"全額返金済みなら0", []stripe.Refund{{ID: "re_a", Amount: 10000, Status: "succeeded"}}, 9000, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/refunds" || r.URL.Query().Get("payment_intent") != intent {
					t.Errorf("unexpected request %s", r.URL.String())
				}
				data := tc.refunds
				if data == nil {
					data = []stripe.Refund{}
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"data": data, "has_more": false})
			}))
			defer srv.Close()
			s := &Server{stripe: stripe.Client{Secret: "sk_test_cap", APIBase: srv.URL, HTTP: srv.Client()}}
			pay := db.CoachingPayment{ID: uuid.New(), AmountYen: 10000, PaymentIntentID: &intent}
			got, err := s.capSupportRefund(context.Background(), pay, tc.amount)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("capped = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestCapSupportRefundWithoutStripe(t *testing.T) {
	s := &Server{}
	intent := "pi_x"
	got, err := s.capSupportRefund(context.Background(), db.CoachingPayment{AmountYen: 10000, PaymentIntentID: &intent}, 9000)
	if err != nil || got != 9000 {
		t.Fatalf("got %d, %v", got, err)
	}
}
