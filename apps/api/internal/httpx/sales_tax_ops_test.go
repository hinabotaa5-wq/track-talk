package httpx

import (
	"testing"
	"time"
)

func TestAssessNexusLevelThresholds(t *testing.T) {
	// PA/WV style amount-only threshold: below 50% no alert, 50/80/exceeded
	// transitions at the documented ratios.
	cases := []struct {
		gross int64
		level string
	}{
		{4_000_000, ""},
		{5_000_000, "notify_50"},
		{8_000_000, "notify_80_register"},
		{10_000_000, "exceeded"},
	}
	for _, tc := range cases {
		_, level, _ := assessNexusLevel(10_000_000, 0, "amount_only", tc.gross, 1)
		if level != tc.level {
			t.Fatalf("gross %d level %q want %q", tc.gross, level, tc.level)
		}
	}
	// Replaceable threshold: a lower override changes the assessment.
	_, level, exceeded := assessNexusLevel(1_000_000, 0, "amount_only", 900_000, 1)
	if level != "notify_80_register" || exceeded {
		t.Fatalf("override level=%q exceeded=%v", level, exceeded)
	}
	// amount_and_tx needs both; amount_or_tx needs either.
	if _, _, exceeded := assessNexusLevel(10_000_000, 200, "amount_and_tx", 10_000_000, 10); exceeded {
		t.Fatal("amount_and_tx exceeded on amount alone")
	}
	if _, _, exceeded := assessNexusLevel(10_000_000, 200, "amount_or_tx", 10, 200); !exceeded {
		t.Fatal("amount_or_tx not exceeded on tx alone")
	}
}

func TestNewNexusAlertCandidatesDedup(t *testing.T) {
	previous := map[string]string{"PA|2026": "notify_50", "WV|2026": "notify_80_register"}
	current := []nexusAlertCandidate{
		{State: "PA", Level: "notify_80_register", PeriodKey: "2026"},
		{State: "WV", Level: "notify_80_register", PeriodKey: "2026"},
		{State: "KY", Level: "notify_50", PeriodKey: "2026"},
		{State: "FL", Level: "", PeriodKey: "2026"},
	}
	got := newNexusAlertCandidates(previous, current)
	if len(got) != 2 || got[0].State != "PA" || got[1].State != "KY" {
		t.Fatalf("got %+v", got)
	}
	// Same level again: no re-notification.
	if again := newNexusAlertCandidates(
		map[string]string{"PA|2026": "notify_80_register", "WV|2026": "notify_80_register", "KY|2026": "notify_50"}, current,
	); len(again) != 0 {
		t.Fatalf("re-notified %+v", again)
	}
}

func TestNewNexusAlertCandidatesRolling12MonthChange(t *testing.T) {
	// Issue #2497: a rolling-12 state's window label changes monthly
	// (rolling12-YYYY-MM), but the same level must not notify again
	// just because the month rolled over.
	previous := map[string]string{"KY|rolling12-2026-12": "notify_80_register"}
	sameLevelNextMonth := []nexusAlertCandidate{
		{State: "KY", Level: "notify_80_register", PeriodKey: "rolling12-2027-01"},
	}
	if got := newNexusAlertCandidates(previous, sameLevelNextMonth); len(got) != 0 {
		t.Fatalf("same level re-notified on month change: %+v", got)
	}
	// Legacy monthly rows from several months fold to the highest level.
	legacy := map[string]string{
		"KY|rolling12-2026-11": "notify_50",
		"KY|rolling12-2026-12": "notify_80_register",
	}
	if got := newNexusAlertCandidates(legacy, sameLevelNextMonth); len(got) != 0 {
		t.Fatalf("legacy monthly rows not folded: %+v", got)
	}
	// A level rise in the new month still notifies: 50% -> 80%, and
	// 80% -> exceeded.
	rise := []nexusAlertCandidate{
		{State: "KY", Level: "notify_80_register", PeriodKey: "rolling12-2027-01"},
	}
	if got := newNexusAlertCandidates(
		map[string]string{"KY|rolling12-2026-12": "notify_50"}, rise,
	); len(got) != 1 {
		t.Fatalf("50%% -> 80%% rise did not notify: %+v", got)
	}
	exceeded := []nexusAlertCandidate{
		{State: "KY", Level: "exceeded", PeriodKey: "rolling12-2027-01"},
	}
	if got := newNexusAlertCandidates(previous, exceeded); len(got) != 1 {
		t.Fatalf("threshold exceeded did not notify: %+v", got)
	}
	// Dedupe is per state: another state at the same level notifies.
	otherState := []nexusAlertCandidate{
		{State: "TN", Level: "notify_80_register", PeriodKey: "rolling12-2027-01"},
	}
	if got := newNexusAlertCandidates(previous, otherState); len(got) != 1 {
		t.Fatalf("other state suppressed: %+v", got)
	}
	// The stored period key for rolling windows is month-free; other
	// period labels are untouched.
	if got := nexusAlertPeriodKey("rolling12-2027-01"); got != "rolling12" {
		t.Fatalf("rolling period key %q", got)
	}
	for _, label := range []string{"2027", "2026-10/2027-09", "all"} {
		if got := nexusAlertPeriodKey(label); got != label {
			t.Fatalf("period key %q became %q", label, got)
		}
	}
}

func TestSalesTaxHoldReasonsDistinguished(t *testing.T) {
	// NV is a health-data stop only; WA/CT carry both reasons. The seed
	// rows and code blocks must keep that distinction.
	if block := stateSaleBlockFor("NV"); block == nil ||
		len(block.Reasons) != 1 || block.Reasons[0] != healthDataStateSuspended {
		t.Fatalf("NV block %+v", block)
	}
	for _, state := range []string{"WA", "CT"} {
		block := stateSaleBlockFor(state)
		if block == nil || len(block.Reasons) != 2 {
			t.Fatalf("%s block %+v", state, block)
		}
	}
	for _, state := range []string{"AK", "CO"} {
		block := stateSaleBlockFor(state)
		if block == nil || len(block.Reasons) != 1 ||
			block.Reasons[0] != salesTaxStateSuspended {
			t.Fatalf("%s block %+v", state, block)
		}
	}
	for _, state := range []string{"PA", "WV"} {
		if block := stateSaleBlockFor(state); block != nil {
			t.Fatalf("%s should be sellable below threshold: %+v", state, block)
		}
	}
}

func TestNexusWindows(t *testing.T) {
	now := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	// PA style previous-calendar-year: January assesses the year just
	// ended (determination) and the new year (early warning).
	windows := nexusWindows("前暦年", now)
	if len(windows) != 2 || windows[0].label != "2026" || windows[1].label != "2027" {
		t.Fatalf("PA windows %+v", windows)
	}
	if !windows[0].contains(time.Date(2026, 12, 31, 23, 0, 0, 0, time.UTC)) ||
		windows[0].contains(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatal("previous-year window boundary wrong")
	}
	// Rolling 12 months and unknown periods.
	if got := nexusWindows("直前12か月", now); len(got) != 1 || got[0].label != "rolling12-2027-01" {
		t.Fatalf("rolling windows %+v", got)
	}
	if got := nexusWindows("", now); len(got) != 1 || got[0].label != "all" {
		t.Fatalf("fallback windows %+v", got)
	}
	// A new measurement period re-notifies even at the same level.
	previous := map[string]string{"PA|2026": "exceeded"}
	current := []nexusAlertCandidate{{State: "PA", Level: "notify_50", PeriodKey: "2027"}}
	if got := newNexusAlertCandidates(previous, current); len(got) != 1 {
		t.Fatalf("new period should re-notify, got %+v", got)
	}
}
