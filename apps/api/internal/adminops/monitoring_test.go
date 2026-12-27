package adminops

import (
	"errors"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)

func sampleRecords() []Record {
	return []Record{
		{ID: "ord-1", CoachID: "coach-a", Country: "US", State: "FL", Product: "standard",
			Status: "delivered", Currency: "USD", Amount: 6500, CreatedAt: t0,
			Sensitive: map[string]string{"email": "buyer@example.invalid", "health": "redacted"}},
		{ID: "ord-2", CoachID: "coach-b", Country: "JP", Product: "premium",
			Status: "paid", Currency: "JPY", Amount: 7000, CreatedAt: t0.Add(time.Hour),
			Sensitive: map[string]string{"address": "somewhere"}},
		{ID: "ord-3", CoachID: "coach-a", Country: "US", State: "NY", Product: "standard",
			Status: "paid", Currency: "USD", Amount: 2000, CreatedAt: t0.Add(2 * time.Hour)},
	}
}

// Issue test 1: search, detail, and export work only within permission,
// and sensitive fields never leave through any of them.
func TestSearchDetailExportPermission(t *testing.T) {
	records := sampleRecords()

	for _, role := range []Role{RoleCoach, RoleUser, RoleSystem, Role("unknown")} {
		if _, err := Search(role, records, Query{}); !errors.Is(err, ErrForbidden) {
			t.Fatalf("search as %s: err = %v, want ErrForbidden", role, err)
		}
		if _, err := Detail(role, records, "ord-1"); !errors.Is(err, ErrForbidden) {
			t.Fatalf("detail as %s: err = %v, want ErrForbidden", role, err)
		}
		if _, err := Export(role, records); !errors.Is(err, ErrForbidden) {
			t.Fatalf("export as %s: err = %v, want ErrForbidden", role, err)
		}
	}
	// The delegate may search and view detail but not export.
	if _, err := Export(RoleDelegate, records); !errors.Is(err, ErrForbidden) {
		t.Fatalf("export as delegate: err = %v, want ErrForbidden", err)
	}

	got, err := Search(RoleDelegate, records, Query{Country: "US"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "ord-3" || got[1].ID != "ord-1" {
		t.Fatalf("search US = %+v, want ord-3 then ord-1 (newest first)", got)
	}
	for _, r := range got {
		if r.Sensitive != nil {
			t.Fatalf("search leaked sensitive fields for %s", r.ID)
		}
	}

	one, err := Detail(RoleOperator, records, "ord-1")
	if err != nil {
		t.Fatal(err)
	}
	if one.Sensitive != nil {
		t.Fatal("detail leaked sensitive fields")
	}
	if _, err := Detail(RoleOperator, records, "ord-x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("detail missing: err = %v, want ErrNotFound", err)
	}

	csv, err := Export(RoleOperator, records)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(csv, strings.Join(ExportColumns, ",")+"\r\n") {
		t.Fatalf("export header mismatch:\n%s", csv)
	}
	for _, leak := range []string{"buyer@example.invalid", "redacted", "somewhere", "email", "health", "address"} {
		if strings.Contains(csv, leak) {
			t.Fatalf("export leaked %q:\n%s", leak, csv)
		}
	}
	if !strings.Contains(csv, "ord-1,coach-a,US,FL,standard,delivered,USD,6500,") {
		t.Fatalf("export row missing:\n%s", csv)
	}
}

// Search limits are capped and text matching is case-insensitive.
func TestSearchLimitAndText(t *testing.T) {
	records := sampleRecords()
	got, err := Search(RoleOperator, records, Query{Text: "COACH-A", Limit: 10000})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("text search = %d records, want 2", len(got))
	}
	got, err = Search(RoleOperator, records, Query{Limit: 1, Offset: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "ord-2" {
		t.Fatalf("paged search = %+v, want ord-2", got)
	}
}

// Export neutralizes spreadsheet formula injection and quotes cells.
func TestExportEscaping(t *testing.T) {
	records := []Record{{ID: "=cmd", CoachID: "a,b", Country: "US", Product: "standard",
		Status: "paid", Currency: "USD", Amount: 100, CreatedAt: t0}}
	csv, err := Export(RoleOperator, records)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(csv, "'=cmd,\"a,b\",") {
		t.Fatalf("export escaping mismatch:\n%s", csv)
	}
}

// Issue test 2: a Tier 1 stop blocks new sales only; existing fulfillment
// and refunds continue. The delegate may stop; a reason is mandatory.
func TestTier1StopScope(t *testing.T) {
	var gate SalesGate
	var log AuditLog

	if err := gate.Stop(RoleUser, "u1", "incident", t0, &log); !errors.Is(err, ErrForbidden) {
		t.Fatalf("stop as user: err = %v, want ErrForbidden", err)
	}
	if err := gate.Stop(RoleDelegate, "d1", "  ", t0, &log); !errors.Is(err, ErrReasonRequired) {
		t.Fatalf("stop without reason: err = %v, want ErrReasonRequired", err)
	}
	if err := gate.Stop(RoleDelegate, "d1", "safety report", t0, &log); err != nil {
		t.Fatal(err)
	}
	if gate.CanStartNewSale() {
		t.Fatal("new sale allowed during Tier 1 stop")
	}
	if !gate.CanFulfillExisting() {
		t.Fatal("existing fulfillment blocked by Tier 1 stop")
	}
	if !gate.CanRefund() {
		t.Fatal("refund blocked by Tier 1 stop")
	}
	// Re-stopping keeps the original record and adds no audit entry.
	if err := gate.Stop(RoleOperator, "op1", "second", t0.Add(time.Hour), &log); err != nil {
		t.Fatal(err)
	}
	if gate.StoppedBy != "d1" || gate.Reason != "safety report" {
		t.Fatalf("re-stop rewrote the stop record: %+v", gate)
	}
	entries := log.Entries()
	if len(entries) != 1 || entries[0].Action != ActionStopSales || entries[0].Role != RoleDelegate {
		t.Fatalf("audit entries = %+v, want one delegate stop", entries)
	}
}

// Issue test 3: the ON operation is operator-only, requires the full
// checklist, and leaves the checklist confirmation in the audit log.
func TestResumeOperatorOnlyWithChecklistAudit(t *testing.T) {
	var gate SalesGate
	var log AuditLog
	if err := gate.Stop(RoleDelegate, "d1", "incident", t0, &log); err != nil {
		t.Fatal(err)
	}

	if err := gate.Resume(RoleDelegate, "d1", ResumeChecklist, t0.Add(time.Hour), &log); !errors.Is(err, ErrForbidden) {
		t.Fatalf("resume as delegate: err = %v, want ErrForbidden", err)
	}
	partial := ResumeChecklist[:len(ResumeChecklist)-1]
	if err := gate.Resume(RoleOperator, "op1", partial, t0.Add(time.Hour), &log); !errors.Is(err, ErrChecklist) {
		t.Fatalf("resume with partial checklist: err = %v, want ErrChecklist", err)
	}
	if !gate.Stopped {
		t.Fatal("gate resumed despite incomplete checklist")
	}

	if err := gate.Resume(RoleOperator, "op1", ResumeChecklist, t0.Add(2*time.Hour), &log); err != nil {
		t.Fatal(err)
	}
	if gate.Stopped || !gate.CanStartNewSale() {
		t.Fatalf("gate still stopped after ON: %+v", gate)
	}
	entries := log.Entries()
	if len(entries) != 2 {
		t.Fatalf("audit entries = %d, want stop + resume", len(entries))
	}
	on := entries[1]
	if on.Action != ActionResumeSales || on.Role != RoleOperator || on.ActorID != "op1" {
		t.Fatalf("ON audit entry = %+v", on)
	}
	if len(on.Checklist) != len(ResumeChecklist) {
		t.Fatalf("ON checklist in audit = %v, want %v", on.Checklist, ResumeChecklist)
	}
	for i, item := range ResumeChecklist {
		if on.Checklist[i] != item {
			t.Fatalf("ON checklist[%d] = %q, want %q", i, on.Checklist[i], item)
		}
	}
	// Mutating a returned copy must not rewrite the log.
	entries[1].Checklist[0] = "tampered"
	if log.Entries()[1].Checklist[0] == "tampered" {
		t.Fatal("audit log mutated through returned copy")
	}
	// Resuming when not stopped is an error, not a silent no-op.
	if err := gate.Resume(RoleOperator, "op1", ResumeChecklist, t0.Add(3*time.Hour), &log); !errors.Is(err, ErrNotStopped) {
		t.Fatalf("resume while running: err = %v, want ErrNotStopped", err)
	}
}

// Issue test 4: an approved refund awaiting execution for 14 days warns;
// younger approvals and executed refunds do not.
func TestRefundBacklogWarning14Days(t *testing.T) {
	now := t0.Add(20 * 24 * time.Hour)
	refunds := []RefundWait{
		{OrderID: "ord-old", ApprovedAt: t0},                                      // 20 days: warn
		{OrderID: "ord-edge", ApprovedAt: now.Add(-RefundExecutionWarnAfter)},     // exactly 14: warn
		{OrderID: "ord-young", ApprovedAt: now.Add(-13 * 24 * time.Hour)},         // 13 days: no
		{OrderID: "ord-done", ApprovedAt: t0, ExecutedAt: t0.Add(24 * time.Hour)}, // executed: no
	}
	m := Snapshot(now, 7, 2, refunds)
	if m.PendingRefunds != 3 {
		t.Fatalf("pending refunds = %d, want 3", m.PendingRefunds)
	}
	if m.OpenOrders != 7 || m.SupportAwaitingReply != 2 {
		t.Fatalf("metrics = %+v", m)
	}
	if len(m.Warnings) != 2 {
		t.Fatalf("warnings = %+v, want 2", m.Warnings)
	}
	if m.Warnings[0].Target != "ord-old" || m.Warnings[1].Target != "ord-edge" {
		t.Fatalf("warning order = %+v, want oldest first", m.Warnings)
	}
	for _, w := range m.Warnings {
		if w.Kind != "refund_execution_backlog" {
			t.Fatalf("warning kind = %q", w.Kind)
		}
	}
	if m.OldestRefundWait != 20*24*time.Hour {
		t.Fatalf("oldest wait = %v, want 480h", m.OldestRefundWait)
	}

	// Before the threshold there is no warning at all.
	early := Snapshot(t0.Add(13*24*time.Hour), 0, 0, []RefundWait{{OrderID: "ord-old", ApprovedAt: t0}})
	if len(early.Warnings) != 0 {
		t.Fatalf("early warnings = %+v, want none", early.Warnings)
	}
}

// The permission matrix is fail-closed and matches the documented split.
func TestPermissionMatrix(t *testing.T) {
	actions := []Action{ActionSearch, ActionDetail, ActionExport, ActionViewMetrics,
		ActionViewAudit, ActionStopSales, ActionResumeSales}
	for _, a := range actions {
		if !Can(RoleOperator, a) {
			t.Fatalf("operator cannot %s", a)
		}
		for _, role := range []Role{RoleCoach, RoleUser, RoleSystem} {
			if Can(role, a) {
				t.Fatalf("%s can %s", role, a)
			}
		}
	}
	for _, a := range []Action{ActionSearch, ActionDetail, ActionViewMetrics, ActionStopSales} {
		if !Can(RoleDelegate, a) {
			t.Fatalf("delegate cannot %s", a)
		}
	}
	for _, a := range []Action{ActionExport, ActionViewAudit, ActionResumeSales} {
		if Can(RoleDelegate, a) {
			t.Fatalf("delegate can %s", a)
		}
	}
	if Can(RoleOperator, Action("unknown")) || Can(Role("unknown"), ActionSearch) {
		t.Fatal("unknown role/action allowed")
	}
}

func TestRefundSourceWarning(t *testing.T) {
	now := time.Now()
	m := Snapshot(now, 0, 0, []RefundWait{{OrderID: "a", Source: "release", ApprovedAt: now.Add(-RefundExecutionWarnAfter)}, {OrderID: "b", Source: "support"}})
	if len(m.Warnings) != 2 || m.Warnings[0].Message != "添削支払い a：支払いから14日未解放" || m.Warnings[1].Message != "大会サポート・対面 b：起点不明" {
		t.Fatal(m)
	}
}
