package httpx_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/hinata/track-talk/apps/api/internal/config"
)

// A23: ゲート不足・未知値・空一覧では販売不可、全充足＋スイッチON
// （テスト内）でのみ販売可。B項目の充足は捏造できない。
func TestLaunchGateFailClosedMatrix(t *testing.T) {
	h := setupConfig(t, func(cfg *config.Config) { cfg.USPurchaseEnabled = true })
	tadmin := adminToken(t, h)
	get := func() map[string]any {
		t.Helper()
		rec := doJSON(t, h, http.MethodGet, "/v1/admin/launch-gates", tadmin, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("get gates %d %s", rec.Code, rec.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	// テスト用seedで全充足＋Tier1非停止＋スイッチONなら販売可。
	if out := get(); out["can_sell"] != true {
		t.Fatalf("seeded can_sell %+v", out)
	}
	// 空一覧（全削除）は販売不可。
	execSQL(t, `DELETE FROM launch_gate_checks`)
	if out := get(); out["can_sell"] != false {
		t.Fatalf("empty can_sell %+v", out)
	}
	// 根拠なしpass・受容不可項目のaccepted・未知ゲートは記録できない。
	for _, tc := range []struct{ gate, status, evidence string }{
		{"insurance", "pass", ""},
		{"sales_tax_table_and_registration", "accepted", "risk accepted"},
		{"unknown_gate", "pass", "evidence"},
		// 外した項目には新しい記録を付けられない。
		{"coach_tax_status", "pass", "evidence"},
		{"ein_1042_path", "pass", "evidence"},
		{"abc_and_work_states", "pass", "evidence"},
		{"insurance", "bogus", "evidence"},
	} {
		rec := doJSON(t, h, http.MethodPost, "/v1/admin/launch-gates/"+tc.gate, tadmin,
			map[string]any{"status": tc.status, "evidence": tc.evidence})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("record %v = %d %s", tc, rec.Code, rec.Body.String())
		}
	}
	// 外した項目の古い行が DB に残っていても、読み込みは失敗せず、判定にも出ない。
	execSQL(t, `INSERT INTO launch_gate_checks (gate_id, status, evidence, checked_by)
		VALUES ('coach_tax_status', 'pending', '', 'legacy'), ('ein_1042_path', 'pass', 'legacy', 'legacy')
		ON CONFLICT (gate_id) DO NOTHING`)
	if out := get(); fmt.Sprint(out["unsatisfied"]) == "" || strings.Contains(fmt.Sprint(out["unsatisfied"]), "coach_tax_status") ||
		strings.Contains(fmt.Sprint(out["gates"]), "ein_1042_path") {
		t.Fatalf("retired gates must be ignored %+v", out)
	}
	// 全ゲートを根拠付きで記録しても、Tier1状態が未知なら販売不可。
	execSQL(t, `DELETE FROM launch_gate_state`)
	gates := []string{
		"seven_coaches_sellable", "sales_tax_table_and_registration",
		"insurance", "vendor_dpa_disclosure", "delegate_stop_authority",
		"real_payment_verification", "ci_all_green",
	}
	for _, gate := range gates {
		rec := doJSON(t, h, http.MethodPost, "/v1/admin/launch-gates/"+gate, tadmin,
			map[string]any{"status": "pass", "evidence": "checked in test"})
		if rec.Code != http.StatusOK {
			t.Fatalf("record %s %d %s", gate, rec.Code, rec.Body.String())
		}
	}
	if out := get(); out["can_sell"] != false || out["tier1_known"] != false {
		t.Fatalf("unknown tier1 %+v", out)
	}
	// Tier1停止中は販売不可、解除で販売可。
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/launch-gates/tier1", tadmin,
		map[string]any{"stopped": true, "reason": "drill"}); rec.Code != http.StatusOK {
		t.Fatalf("tier1 stop %d", rec.Code)
	}
	if out := get(); out["can_sell"] != false {
		t.Fatalf("tier1 stopped %+v", out)
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/launch-gates/tier1", tadmin,
		map[string]any{"stopped": false, "reason": "drill done"}); rec.Code != http.StatusOK {
		t.Fatalf("tier1 resume %d", rec.Code)
	}
	if out := get(); out["can_sell"] != true {
		t.Fatalf("all satisfied %+v", out)
	}
	// 1項目でもfailなら販売不可。
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/launch-gates/insurance", tadmin,
		map[string]any{"status": "fail", "evidence": "quote denied"}); rec.Code != http.StatusOK {
		t.Fatalf("fail record %d", rec.Code)
	}
	if out := get(); out["can_sell"] != false {
		t.Fatalf("one fail %+v", out)
	}
	// 未知の状態値がDBにある場合もfail-closed（管理一覧が読めない）。
	execSQL(t, `UPDATE launch_gate_checks SET status='pending' WHERE gate_id='insurance'`)
	execSQL(t, `DO $$ DECLARE c text; BEGIN
		FOR c IN SELECT conname FROM pg_constraint
			WHERE conrelid='launch_gate_checks'::regclass AND contype='c' LOOP
			EXECUTE 'ALTER TABLE launch_gate_checks DROP CONSTRAINT ' || quote_ident(c);
		END LOOP;
	END $$`)
	execSQL(t, `UPDATE launch_gate_checks SET status='bogus' WHERE gate_id='insurance'`)
	rec := doJSON(t, h, http.MethodGet, "/v1/admin/launch-gates", tadmin, nil)
	execSQL(t, `UPDATE launch_gate_checks SET status='pending' WHERE gate_id='insurance'`)
	execSQL(t, `ALTER TABLE launch_gate_checks ADD CHECK (status IN ('pending','pass','fail','accepted')), ADD CHECK (status NOT IN ('pass','accepted') OR evidence <> '')`)
	if rec.Code == http.StatusOK {
		t.Fatalf("unknown status must fail closed, got %d %s", rec.Code, rec.Body.String())
	}
}
