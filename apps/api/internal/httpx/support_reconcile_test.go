package httpx_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/jackc/pgx/v5/pgxpool"
)

func settlementFixture(t *testing.T, inPerson bool, prior string, clock ...func() time.Time) (http.Handler, *fakeStripe, string) {
	t.Helper()
	h, f := setupStripeConfig(t, func(c *config.Config) {
		c.OpsAlertEmail = testOperatorNoticeTo
		if len(clock) > 0 {
			c.Clock = clock[0]
		}
	})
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

// Stripe のスタブから別接続で同じロックを取得し、問い合わせ中の競合を再現する。
func TestSupportRefundOutsidePayoutLock(t *testing.T) {
	for _, inPerson := range []bool{false, true} {
		h, f, id := settlementFixture(t, inPerson, "")
		execSQLArgs(t, "UPDATE coaching_contracts SET ends_at=now()-interval '49 hours' WHERE id=$1", id)
		// 支払から1分超でも、再試行が未開始返金の別キーに流れないこと。
		execSQLArgs(t, "UPDATE coaching_payments SET paid_at=now()-interval '3 days' WHERE contract_id=$1", id)
		pool, err := pgxpool.New(t.Context(), testDSN(t))
		if err != nil {
			t.Fatal(err)
		}
		defer pool.Close()
		var calls int
		f.mu.Lock()
		f.onRefundRequest = func(method string) {
			calls++
			var free bool
			if err := pool.QueryRow(t.Context(), "SELECT pg_try_advisory_xact_lock(hashtext('coach_payouts'))").Scan(&free); err != nil || !free {
				t.Errorf("payout lock held during %s", method)
				return
			}
			// 1回目は準備中、2回目は返金作成後の記録前に更新。次回は同じ操作IDで再開する。
			if calls == 1 || method == "POST" {
				ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
				defer cancel()
				if _, err := pool.Exec(ctx, "UPDATE coaching_contracts SET updated_at=clock_timestamp() WHERE id=$1", id); err != nil {
					t.Error(err)
				}
			}
		}
		f.mu.Unlock()
		for _, want := range []string{"open", "refund_pending", "settled", "settled"} {
			if tick(t, h, "tick-secret").Code != 200 {
				t.Fatal("tick")
			}
			var got string
			queryRowArgs(t, "SELECT fulfillment_state FROM coaching_contracts WHERE id=$1", []any{id}, &got)
			if got != want {
				t.Fatalf("got %s want %s", got, want)
			}
		}
		if len(f.refundList()) != 1 {
			t.Fatal("duplicate refund")
		}
	}
}

// 作成成功直後の一覧に返金が見えなければ金額を推測せず、次の tick で同じ操作を確認する。
func TestSupportWaitsForRefundList(t *testing.T) {
	h, f, id := settlementFixture(t, false, "3000")
	execSQLArgs(t, "UPDATE coaching_contracts SET ends_at=now()-interval '49 hours' WHERE id=$1", id)
	f.mu.Lock()
	f.onRefundRequest = func(method string) {
		if method == "POST" {
			f.hideRefunds = true
		}
	}
	f.mu.Unlock()
	if tick(t, h, "tick-secret").Code != 200 {
		t.Fatal("tick")
	}
	var amount int
	queryRowArgs(t, "SELECT refunded_yen FROM coaching_payments WHERE contract_id=$1", []any{id}, &amount)
	if amount != 0 {
		t.Fatal("recorded before confirmation")
	}
	f.mu.Lock()
	f.hideRefunds = false
	f.mu.Unlock()
	if tick(t, h, "tick-secret").Code != 200 {
		t.Fatal("retry")
	}
	queryRowArgs(t, "SELECT refunded_yen FROM coaching_payments WHERE contract_id=$1", []any{id}, &amount)
	if amount != 9000 || len(f.refundList()) != 2 {
		t.Fatal("failed to reconcile on retry")
	}
}

func TestExternalRefundWaitsForFinalStatus(t *testing.T) {
	for _, tc := range []struct {
		prior, status, final string
		requests             int
	}{
		{"9000", "pending", "failed", 2}, {"3000", "requires_action", "succeeded", 2}, {"9000", "pending", "succeeded", 1},
	} {
		t.Run(tc.prior+tc.final, func(t *testing.T) {
			h, f, id := settlementFixture(t, false, tc.prior)
			f.mu.Lock()
			f.refundKeepStatus = true
			f.refundStatuses = map[string]string{"re_external": tc.status}
			f.mu.Unlock()
			execSQLArgs(t, "UPDATE coaching_contracts SET ends_at=now()-interval '49 hours' WHERE id=$1", id)
			check := func(state string, yen int, calls int) {
				t.Helper()
				if tick(t, h, "tick-secret").Code != 200 {
					t.Fatal("tick")
				}
				var got string
				var amount int
				queryRowArgs(t, "SELECT ct.fulfillment_state,pay.refunded_yen FROM coaching_contracts ct JOIN coaching_payments pay ON pay.contract_id=ct.id WHERE ct.id=$1", []any{id}, &got, &amount)
				if got != state || amount != yen || len(f.refundList()) != calls {
					t.Fatalf("state=%s refunded=%d calls=%d", got, amount, len(f.refundList()))
				}
			}
			check("open", 0, 1)
			f.mu.Lock()
			f.refundStatuses["re_external"] = tc.final
			f.mu.Unlock()
			check("settled", 9000, tc.requests)
			check("settled", 9000, tc.requests)
		})
	}
}

func TestSupportRefundBalanceChangedAfterReservation(t *testing.T) {
	for _, person := range []bool{false, true} {
		for _, prior := range []string{"3000", "9000"} {
			h, f, id := settlementFixture(t, person, prior)
			execSQLArgs(t, `UPDATE coaching_contracts SET fulfillment_state='refund_pending',status='refunded',
 support_refund_amount_yen=9000,support_refund_attempt_id=gen_random_uuid(),support_refund_reason='support_unprovided',
 updated_at=now()-interval '2 days' WHERE id=$1`, id)
			for range 2 {
				if tick(t, h, "tick-secret").Code != 200 {
					t.Fatal("tick")
				}
			}
			if len(identityViewMails(uuid.MustParse(id))) != 1 {
				t.Fatal("expected one alert")
			}
			list := doJSON(t, h, "GET", "/v1/admin/coaching/contracts", adminToken(t, h), nil)
			if list.Code != 200 || !strings.Contains(list.Body.String(), `"refund_amount_yen":9000`) {
				t.Fatal("保存金額が一覧にない", list.Code)
			}
			var rotated bool
			queryRowArgs(t, "SELECT fulfillment_state='refund_pending' AND updated_at>now()-interval '1 hour' FROM coaching_contracts WHERE id=$1", []any{id}, &rotated)
			if !rotated || len(f.refundList()) != 1 {
				t.Fatal("must rotate without submitting an excessive refund")
			}
			rec := doJSON(t, h, "POST", "/v1/admin/coaching/contracts/"+id+"/refund", adminToken(t, h), map[string]any{"kind": "full"})
			var settled bool
			queryRowArgs(t, "SELECT fulfillment_state='settled' FROM coaching_contracts WHERE id=$1", []any{id}, &settled)
			r := f.refundList()
			if rec.Code != 200 || !settled || prior == "9000" && len(r) != 1 || prior == "3000" && (len(r) != 2 || r[1].Get("amount") != "6000") {
				t.Fatalf("manual %v %s: %d", person, prior, rec.Code)
			}
		}
	}
}

func TestInPersonRemainingSnapshot(t *testing.T) {
	start := time.Now().UTC().Truncate(time.Second)
	var advanced atomic.Bool
	h, f, id := settlementFixture(t, true, "", func() time.Time {
		if advanced.Load() {
			return start.Add(24 * time.Hour)
		}
		return start
	})
	execSQLArgs(t, "UPDATE coaching_contracts SET starts_at=$2, ends_at=$3, duration_days=30 WHERE id=$1", id, start.Add(-15*24*time.Hour), start.Add(15*24*time.Hour))
	f.mu.Lock()
	f.onRefundRequest = func(method string) {
		if method == "GET" {
			advanced.Store(true)
		}
	}
	f.mu.Unlock()
	rec := doJSON(t, h, "POST", "/v1/admin/coaching/contracts/"+id+"/refund", adminToken(t, h), map[string]any{"kind": "remaining"})
	refunds := f.refundList()
	if rec.Code != 200 || !advanced.Load() || len(refunds) != 1 || refunds[0].Get("amount") != "4500" {
		t.Fatalf("remaining refund: %d", rec.Code)
	}
}

func TestSupportPendingAlert(t *testing.T) {
	for _, prior := range []string{"", "3000"} {
		h, f, id := settlementFixture(t, false, prior)
		execSQLArgs(t, "UPDATE coaching_contracts SET ends_at=now()-interval '49 hours' WHERE id=$1", id)
		for i, hours := range []int{23, 23, 25, 25} {
			f.mu.Lock()
			f.refundResultStatus = "pending"
			f.refundCreated = time.Now().Add(-time.Duration(hours) * time.Hour).Unix()
			f.mu.Unlock()
			if tick(t, h, "tick-secret").Code != 200 || len(identityViewMails(uuid.MustParse(id))) != i/2 || len(f.refundList()) != 1 {
				t.Fatalf("pending alert step %d", i)
			}
		}
	}
}

func TestSupportRefundBalanceChangedAgain(t *testing.T) {
	h, f, id := settlementFixture(t, false, "3000")
	execSQLArgs(t, `UPDATE coaching_contracts SET fulfillment_state='refund_pending',status='refunded',support_refund_amount_yen=9000,support_refund_attempt_id=gen_random_uuid(),support_refund_reason='support_unprovided' WHERE id=$1`, id)
	check := func(n int, saved, left string) {
		t.Helper()
		for range 2 {
			if tick(t, h, "tick-secret").Code != 200 {
				t.Fatal("tick")
			}
		}
		m := identityViewMails(uuid.MustParse(id))
		if len(m) != n || !strings.Contains(m[n-1].Text, "保存済み返金額: "+saved+"円") || !strings.Contains(m[n-1].Text, "返金可能残額: "+left+"円") {
			t.Fatal("残額通知", len(m), n)
		}
	}
	add := func(key string) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.refunds = append(f.refunds, url.Values{"payment_intent": {f.refunds[0].Get("payment_intent")}, "amount": {"1000"}})
		f.refundIDs = append(f.refundIDs, key)
	}
	check(1, "9000", "6000")
	execSQLArgs(t, "UPDATE coaching_contracts SET support_refund_amount_yen=6000,support_refund_attempt_id=gen_random_uuid() WHERE id=$1", id)
	add("re_second")
	check(2, "6000", "5000")
	add("re_third")
	check(3, "6000", "4000")
}
