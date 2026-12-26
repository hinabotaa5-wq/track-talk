package httpx_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

func settlementFixture(t *testing.T, inPerson bool, prior string) (http.Handler, *fakeStripe, string) {
	t.Helper()
	h, f := setupStripeConfig(t, func(c *config.Config) { c.OpsAlertEmail = testOperatorNoticeTo })
	var id string
	if inPerson {
		coach, plan := inPersonPlan(t, h)
		_, user := demoUser(t, h, time.Date(1995, 1, 1, 0, 0, 0, 0, time.UTC))
		id = applyInPerson(t, h, user, coach, plan)
		checkout(t, h, user, id)
		payInPerson(t, h, id)
	} else {
		_, _, id = activeSupport(t, h, true)
	}
	var intent string
	queryRowArgs(t, "SELECT payment_intent_id FROM coaching_payments WHERE contract_id=$1 AND status='paid'", []any{id}, &intent)
	f.mu.Lock()
	defer f.mu.Unlock()
	if prior != "" {
		f.refunds = append(f.refunds, url.Values{"payment_intent": {intent}, "amount": {prior}})
		f.refundIDs = append(f.refundIDs, "re_external")
	}
	return h, f, id
}

func TestSupportZeroBalance(t *testing.T) {
	for _, tc := range []struct {
		name             string
		inPerson, manual bool
	}{{"support", false, false}, {"session", true, false}, {"manual support", false, true}, {"manual session", true, true}} {
		t.Run(tc.name, func(t *testing.T) {
			h, f, id := settlementFixture(t, tc.inPerson, "9000")
			if tc.manual {
				if rec := doJSON(t, h, "POST", "/v1/admin/coaching/contracts/"+id+"/refund", adminToken(t, h), map[string]any{"kind": "full"}); rec.Code != 200 {
					t.Fatalf("manual %d", rec.Code)
				}
			} else {
				execSQLArgs(t, "UPDATE coaching_contracts SET ends_at=now()-interval '49 hours' WHERE id=$1", id)
				if tick(t, h, "tick-secret").Code != 200 {
					t.Fatal("settlement tick")
				}
			}
			var ok bool
			queryRowArgs(t, `SELECT ct.fulfillment_state='settled' AND pay.status='refunded' AND pay.refunded_yen=pay.amount_yen AND NOT EXISTS(SELECT FROM coach_earnings WHERE contract_id=ct.id) FROM coaching_contracts ct JOIN coaching_payments pay ON pay.contract_id=ct.id WHERE ct.id=$1`, []any{id}, &ok)
			if !ok {
				t.Fatal("unexpected settlement, payment or earnings")
			}
			f.mu.Lock()
			n := f.refundRequests
			f.mu.Unlock()
			if tick(t, h, "tick-secret").Code != 200 {
				t.Fatal("next tick")
			}
			f.mu.Lock()
			after := f.refundRequests
			f.mu.Unlock()
			if n != after || len(f.refundList()) != 1 {
				t.Fatal("repeated Stripe request")
			}
			var alerts int
			for _, m := range identityViewMails(uuid.MustParse(id)) {
				if strings.Contains(m.Text, "精算済み") {
					alerts++
				}
			}
			if alerts != 1 {
				t.Fatalf("alerts %d", alerts)
			}
		})
	}
}

func TestSupportExternalAndAppRefundTotal(t *testing.T) {
	for _, inPerson := range []bool{false, true} {
		h, f, id := settlementFixture(t, inPerson, "3000")
		execSQLArgs(t, "UPDATE coaching_contracts SET ends_at=now()-interval '49 hours' WHERE id=$1", id)
		if tick(t, h, "tick-secret").Code != 200 {
			t.Fatal("tick")
		}
		refunds := f.refundList()
		if len(refunds) != 2 || refunds[1].Get("amount") != "6000" {
			t.Fatal("expected remaining balance only")
		}
		var ok bool
		queryRowArgs(t, `SELECT status='refunded' AND refunded_yen=9000 AND NOT EXISTS(SELECT FROM coach_earnings WHERE contract_id=$1) FROM coaching_payments WHERE contract_id=$1`, []any{id}, &ok)
		if !ok {
			t.Fatal("external refund missing from balance")
		}
	}
}
