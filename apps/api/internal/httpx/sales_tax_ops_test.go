package httpx

import "testing"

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
	previous := map[string]string{"PA": "notify_50", "WV": "notify_80_register"}
	current := []nexusAlertCandidate{
		{State: "PA", Level: "notify_80_register"},
		{State: "WV", Level: "notify_80_register"},
		{State: "KY", Level: "notify_50"},
		{State: "FL", Level: ""},
	}
	got := newNexusAlertCandidates(previous, current)
	if len(got) != 2 || got[0].State != "PA" || got[1].State != "KY" {
		t.Fatalf("got %+v", got)
	}
	// Same level again: no re-notification.
	if again := newNexusAlertCandidates(
		map[string]string{"PA": "notify_80_register", "WV": "notify_80_register", "KY": "notify_50"}, current,
	); len(again) != 0 {
		t.Fatalf("re-notified %+v", again)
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
