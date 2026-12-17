package httpx_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// 本体 #1960: ops の新規販売停止が販売経路へ実際に効くこと。
// 停止中は新規申込作成・未払い Checkout の開き直し・相談/契約の
// 支払い画面作成が sales_stopped で拒否され、米国販売式の Tier1 にも
// 同期する。再開（チェックリスト全項目）で通常に戻る。
func TestSalesStopBlocksCheckoutPaths(t *testing.T) {
	h := setup(t)
	_, tadmin := auditAdmin(t, h)
	user := uuid.New()
	tuser := token(t, user)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tuser, nil); rec.Code != http.StatusOK {
		t.Fatalf("user me %d", rec.Code)
	}

	// 支払い待ちの契約（開き直し経路の検証用）。
	coach := uuid.New()
	tcoach := token(t, coach)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tcoach, nil); rec.Code != http.StatusOK {
		t.Fatalf("coach me %d", rec.Code)
	}
	execSQLArgs(t, `INSERT INTO coach_profiles
		(profile_id, tier, events, best_record, achievements, years, status, reviewed_at)
		VALUES ($1, 'coach', ARRAY['100m'], '10.50', 'achievements', 5, 'approved', now())`, coach)
	planID := uuid.New()
	execSQLArgs(t, `INSERT INTO coaching_plans
		(id, coach_id, kind, title, description, duration_days, price_yen, capacity)
		VALUES ($1, $2, 'period', 'plan', 'description', 30, 10000, 5)`, planID, coach)
	contractID := uuid.New()
	execSQLArgs(t, `INSERT INTO coaching_contracts
		(id, plan_id, coach_id, requester_id, plan_kind, plan_title, duration_days,
		 price_yen, event, goal, current_record, message, minor, respond_by,
		 status, payment_required, start_by)
		VALUES ($1, $2, $3, $4, 'period', 'plan', 30,
		 10000, '100m', 'goal', '12', 'hello', false, now() + interval '1 day',
		 'accepted', true, now() + interval '1 day')`, contractID, planID, coach, user)

	resume := func() {
		t.Helper()
		rec := doJSON(t, h, http.MethodPost, "/v1/admin/ops/sales-resume", tadmin,
			map[string]any{"checklist": []string{
				"cause_resolved", "refunds_reviewed", "fulfillment_reviewed",
				"coaches_notified", "monitoring_checked",
			}})
		if rec.Code != http.StatusOK {
			t.Fatalf("resume %d %s", rec.Code, rec.Body.String())
		}
	}
	// 前のテストの停止が残っていたら解除してから始める。終了時も必ず
	// 解除し、後続テストへ停止状態を持ち越さない。
	if rec := doJSON(t, h, http.MethodGet, "/v1/admin/ops/monitoring", tadmin, nil); rec.Code == http.StatusOK &&
		strings.Contains(rec.Body.String(), `"stopped":true`) {
		resume()
	}
	stopped := false
	t.Cleanup(func() {
		if stopped {
			resume()
		}
	})

	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/ops/sales-stop", tadmin,
		map[string]any{"reason": "sales stop wiring test"}); rec.Code != http.StatusOK {
		t.Fatalf("stop %d %s", rec.Code, rec.Body.String())
	}
	stopped = true

	// 米国販売式の Tier1 にも同期している。
	rec := doJSON(t, h, http.MethodGet, "/v1/admin/launch-gates", tadmin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("launch gates %d %s", rec.Code, rec.Body.String())
	}
	var gates struct {
		Tier1Stopped bool `json:"tier1_stopped"`
		CanSell      bool `json:"can_sell"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &gates); err != nil {
		t.Fatal(err)
	}
	if !gates.Tier1Stopped || gates.CanSell {
		t.Fatalf("tier1 not synced: %+v", gates)
	}

	// 監視表示と実態が一致する（can_start_new_sale=false）。
	rec = doJSON(t, h, http.MethodGet, "/v1/admin/ops/monitoring", tadmin, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"can_start_new_sale":false`) {
		t.Fatalf("monitoring gate %d %s", rec.Code, rec.Body.String())
	}

	// 停止中は新規申込・開き直し・相談/契約の支払い画面が拒否される。
	for _, path := range []string{
		"/v1/coaching/requests",
		"/v1/coaching/requests/" + uuid.NewString() + "/checkout",
		"/v1/coaching/consultations/" + uuid.NewString() + "/checkout",
		"/v1/coaching/contracts/" + contractID.String() + "/checkout",
	} {
		rec := doJSON(t, h, http.MethodPost, path, tuser, map[string]any{"method": "card"})
		if rec.Code != http.StatusUnprocessableEntity ||
			!strings.Contains(rec.Body.String(), "sales_stopped") {
			t.Fatalf("stopped POST %s = %d %s", path, rec.Code, rec.Body.String())
		}
	}

	// 再開すると Tier1 も解除され、申込作成は sales_stopped では止まらない。
	resume()
	stopped = false
	rec = doJSON(t, h, http.MethodGet, "/v1/admin/launch-gates", tadmin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("launch gates after resume %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &gates); err != nil {
		t.Fatal(err)
	}
	if gates.Tier1Stopped {
		t.Fatalf("tier1 still stopped after resume: %+v", gates)
	}
	rec = doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tuser, map[string]any{})
	if strings.Contains(rec.Body.String(), "sales_stopped") {
		t.Fatalf("create after resume still sales_stopped: %d %s", rec.Code, rec.Body.String())
	}
}
