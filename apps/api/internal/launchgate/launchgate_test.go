package launchgate

import (
	"strings"
	"testing"
	"time"
)

var testAt = time.Date(2026, 12, 13, 3, 0, 0, 0, time.UTC)

func passAll(t *testing.T, c *Checklist) {
	t.Helper()
	for _, g := range AllGates() {
		err := c.Record(GateCheck{
			Gate: g, Status: GatePass, Evidence: "evidence-" + string(g),
			CheckedBy: "operator", At: testAt,
		})
		if err != nil {
			t.Fatalf("record %s: %v", g, err)
		}
	}
}

func completePayment(t *testing.T) *PaymentVerification {
	t.Helper()
	p := NewPaymentVerification()
	for _, s := range AllPaymentScenarios() {
		err := p.Record(PaymentCheck{
			Scenario: s, Passed: true, EvidenceRef: "order-ref-" + string(s),
			CheckedBy: "operator", At: testAt,
		})
		if err != nil {
			t.Fatalf("record %s: %v", s, err)
		}
	}
	return p
}

// TestChecklistAuditLog は Issue 指定1項目目:
// 開放判定チェックリスト全項目が確認され監査ログに残ること。
func TestChecklistAuditLog(t *testing.T) {
	c := NewChecklist()
	if ready, unsatisfied := c.Evaluate("operator", testAt); ready || len(unsatisfied) != len(AllGates()) {
		t.Fatalf("initial checklist must not be ready: ready=%v unsatisfied=%v", ready, unsatisfied)
	}
	// コーチ価格はゲートにしない。
	for _, g := range AllGates() {
		if strings.Contains(string(g), "price") {
			t.Fatalf("coach price must not be a launch gate: %s", g)
		}
	}
	// 受容不可項目はリスク受容で充足にできない。
	err := c.Record(GateCheck{
		Gate: GateSalesTax, Status: GateAccepted, Evidence: "accept",
		CheckedBy: "operator", At: testAt,
	})
	if err == nil {
		t.Fatal("sales tax gate must not be risk-acceptable")
	}
	// 根拠なし pass は拒否。
	err = c.Record(GateCheck{
		Gate: GateSevenCoaches, Status: GatePass,
		CheckedBy: "operator", At: testAt,
	})
	if err == nil {
		t.Fatal("pass without evidence must be rejected")
	}
	// 受容可項目（保険）は受容記録で充足できる。
	err = c.Record(GateCheck{
		Gate: GateInsurance, Status: GateAccepted,
		Evidence: "risk acceptance record with max loss",
		CheckedBy: "operator", At: testAt,
	})
	if err != nil {
		t.Fatalf("insurance risk acceptance: %v", err)
	}
	for _, g := range AllGates() {
		if g == GateInsurance {
			continue
		}
		err := c.Record(GateCheck{
			Gate: g, Status: GatePass, Evidence: "evidence-" + string(g),
			CheckedBy: "operator", At: testAt,
		})
		if err != nil {
			t.Fatalf("record %s: %v", g, err)
		}
	}
	if ready, unsatisfied := c.Evaluate("operator", testAt); !ready || len(unsatisfied) != 0 {
		t.Fatalf("all gates satisfied must be ready: ready=%v unsatisfied=%v", ready, unsatisfied)
	}
	log := c.AuditLog()
	// gate_check 10件 + evaluation 2件。
	if len(log) != len(AllGates())+2 {
		t.Fatalf("audit log entries = %d, want %d", len(log), len(AllGates())+2)
	}
	if log[len(log)-1].Action != "launch_evaluation" || log[len(log)-1].Detail != "ready" {
		t.Fatalf("last audit entry = %+v", log[len(log)-1])
	}
}

// TestRealPaymentVerification は Issue 指定2項目目:
// 実決済（購入・返金・部分返金・チャージバック演習）が確認できること。
// ここでは記録と完了判定の仕組みを検証する（実決済自体は判定時実施）。
func TestRealPaymentVerification(t *testing.T) {
	p := NewPaymentVerification()
	if p.Complete() {
		t.Fatal("empty verification must not be complete")
	}
	for _, s := range AllPaymentScenarios() {
		if s == ScenarioChargebackDrill {
			continue
		}
		err := p.Record(PaymentCheck{
			Scenario: s, Passed: true, EvidenceRef: "ref",
			CheckedBy: "operator", At: testAt,
		})
		if err != nil {
			t.Fatalf("record %s: %v", s, err)
		}
	}
	if p.Complete() {
		t.Fatal("missing chargeback drill must not be complete")
	}
	// 証拠参照なし合格は拒否。
	err := p.Record(PaymentCheck{
		Scenario: ScenarioChargebackDrill, Passed: true,
		CheckedBy: "operator", At: testAt,
	})
	if err == nil {
		t.Fatal("passed scenario without evidence_ref must be rejected")
	}
	err = p.Record(PaymentCheck{
		Scenario: ScenarioChargebackDrill, Passed: true, EvidenceRef: "drill-ref",
		CheckedBy: "operator", At: testAt,
	})
	if err != nil {
		t.Fatalf("record chargeback drill: %v", err)
	}
	if !p.Complete() {
		t.Fatal("all scenarios passed must be complete")
	}
}

// TestSwitchEnableOperatorOnly は Issue 指定3項目目:
// 購入スイッチON操作が運営者のみで記録されること。
func TestSwitchEnableOperatorOnly(t *testing.T) {
	sw := NewSwitch()
	if sw.Enabled() || sw.CanStartNewSale() {
		t.Fatal("switch must default OFF and block new sales")
	}
	c := NewChecklist()
	operator := Actor{ID: "operator", Role: RoleOperator}
	delegate := Actor{ID: "delegate", Role: RoleDelegate}
	// ゲート未充足では運営者でも ON にできない。
	if err := sw.Enable(operator, c, testAt); err == nil {
		t.Fatal("enable with unsatisfied gates must be rejected")
	}
	passAll(t, c)
	// 代行担当は ON にできない。
	if err := sw.Enable(delegate, c, testAt); err == nil {
		t.Fatal("delegate must not enable US purchases")
	}
	if err := sw.Enable(operator, c, testAt); err != nil {
		t.Fatalf("operator enable: %v", err)
	}
	if !sw.CanStartNewSale() {
		t.Fatal("new sale must be allowed after enable")
	}
	found := false
	for _, e := range sw.AuditLog() {
		if e.Action == "us_purchase_enabled" && e.Actor == "operator" {
			found = true
		}
	}
	if !found {
		t.Fatal("enable operation must be recorded in audit log")
	}
}

// TestTier1Drill は Issue 指定4項目目:
// Tier 1停止・切り戻しが演習できること。
func TestTier1Drill(t *testing.T) {
	res := DrillTier1(testAt)
	if !res.OK {
		t.Fatalf("tier1 drill failed: %v", res.Steps)
	}
	// 演習は実状態を変えない。
	sw := NewSwitch()
	if sw.Enabled() || sw.Stopped() {
		t.Fatal("drill must not mutate a real switch")
	}
}

// TestReleaseRecordSeparation は Issue 指定5項目目:
// merged・deployed・liveが分離記録されること。
func TestReleaseRecordSeparation(t *testing.T) {
	r := &ReleaseRecord{}
	if err := r.RecordDeployed("sha1", "rev1", testAt); err == nil {
		t.Fatal("deployed before merged must be rejected")
	}
	if err := r.RecordLive("sha1", testAt); err == nil {
		t.Fatal("live before deployed must be rejected")
	}
	if err := r.RecordMerged("sha1", testAt); err != nil {
		t.Fatalf("record merged: %v", err)
	}
	if r.DeployedSHA != "" || r.LiveSHA != "" {
		t.Fatal("merged must not imply deployed or live")
	}
	if err := r.RecordDeployed("sha1", "rev1", testAt.Add(time.Hour)); err != nil {
		t.Fatalf("record deployed: %v", err)
	}
	if r.LiveSHA != "" {
		t.Fatal("deployed must not imply live")
	}
	if err := r.RecordLive("sha1", testAt.Add(2*time.Hour)); err != nil {
		t.Fatalf("record live: %v", err)
	}

	// 最終突合: 全て揃えば食い違いなし。
	c := NewChecklist()
	passAll(t, c)
	sw := NewSwitch()
	if err := sw.Enable(Actor{ID: "operator", Role: RoleOperator}, c, testAt); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if problems := Reconcile(c, completePayment(t), sw, r); len(problems) != 0 {
		t.Fatalf("reconcile problems = %v, want none", problems)
	}
	// live SHA が deployed と違えば突合で検出する。
	r.LiveSHA = "sha2"
	problems := Reconcile(c, completePayment(t), sw, r)
	found := false
	for _, p := range problems {
		if p == "live_sha_differs_from_deployed_sha" {
			found = true
		}
	}
	if !found {
		t.Fatalf("reconcile must detect live/deployed sha mismatch: %v", problems)
	}
}

// TestDailyRotation は §11.1 の掲載順ローテーション:
// 承認順リストを経過日数 mod 母数だけ左へ回し、母数0では表示しない。
func TestDailyRotation(t *testing.T) {
	coaches := []RotationCoach{
		{ID: "b", ApprovalSeq: 2, Eligible: true},
		{ID: "a", ApprovalSeq: 1, Eligible: true},
		{ID: "c", ApprovalSeq: 3, Eligible: true},
		{ID: "x", ApprovalSeq: 0, Eligible: false},
	}
	base := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC) // JST 19:00
	if got := DailyRotation(coaches, base, base); strings.Join(got, ",") != "a,b,c" {
		t.Fatalf("day0 rotation = %v", got)
	}
	next := base.Add(24 * time.Hour)
	if got := DailyRotation(coaches, base, next); strings.Join(got, ",") != "b,c,a" {
		t.Fatalf("day1 rotation = %v", got)
	}
	if got := DailyRotation(coaches, base, base.Add(72*time.Hour)); strings.Join(got, ",") != "a,b,c" {
		t.Fatalf("day3 rotation = %v", got)
	}
	if got := DailyRotation(nil, base, next); got != nil {
		t.Fatalf("no eligible coaches must yield nil, got %v", got)
	}
}
