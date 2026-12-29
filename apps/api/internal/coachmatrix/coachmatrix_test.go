package coachmatrix

import (
	"strings"
	"testing"
	"time"
)

var testAt = time.Date(2026, 12, 13, 3, 0, 0, 0, time.UTC)

func passJudgments() Judgments {
	return Judgments{
		ABC: JudgmentPass, IRS: JudgmentPass, FLSA: JudgmentPass,
		Insurance: JudgmentPass, Freelance: JudgmentPass,
		Contract: JudgmentPass, FinalConsent: JudgmentPass,
	}
}

func sellableRecord() CoachRecord {
	return CoachRecord{
		ID: "coach-us-tx", Name: "Coach US TX",
		Work:                WorkLocation{Country: "US", State: "TX", City: "Sample City"},
		TaxStatus:           TaxStatusUSPerson,
		Judgments:           passJudgments(),
		FinalConsentVersion: "us-coach-addendum-2026-12-13",
		FinalConsentAt:      testAt,
	}
}

// TestSeedSevenCoachesRecorded は Issue 指定1項目目:
// 7名全員の就労州一覧と判定結果が記録されること。
func TestSeedSevenCoachesRecorded(t *testing.T) {
	g := SeedRegistry()
	if got := len(g.IDs()); got != 7 {
		t.Fatalf("seed coaches = %d, want 7", got)
	}
	wantWork := map[string]WorkLocation{
		"coach-jp-1":      {Country: "JP"},
		"coach-us-tx":     {Country: "US", State: "TX"},
		"coach-us-il":     {Country: "US", State: "IL"},
		"coach-gb-1":      {Country: "GB"},
		"coach-us-ny":     {Country: "US", State: "NY"},
		"coach-unknown-1": {},
		"coach-jp-2":      {Country: "JP"},
	}
	for id, want := range wantWork {
		r, ok := g.Get(id)
		if !ok {
			t.Fatalf("coach %q not recorded", id)
		}
		if r.Work != want {
			t.Errorf("%s work = %+v, want %+v", id, r.Work, want)
		}
		if r.Judgments.ABC != JudgmentPending {
			t.Errorf("%s abc judgment = %q, want pending", id, r.Judgments.ABC)
		}
		if ok, _ := r.Sellable(); ok {
			t.Errorf("%s sellable before confirmation, want not sellable", id)
		}
	}
	if g.AllSellable() {
		t.Error("AllSellable = true before confirmation, want false")
	}
}

// TestCaliforniaCoachNotSellable は Issue 指定2項目目:
// CA就労コーチが販売可能にならないこと。
func TestCaliforniaCoachNotSellable(t *testing.T) {
	r := sellableRecord()
	r.Work = WorkLocation{Country: "US", State: "CA", City: "Los Angeles"}
	ok, reasons := r.Sellable()
	if ok {
		t.Fatal("CA coach sellable, want not sellable")
	}
	if !contains(reasons, "california_work_not_allowed") {
		t.Errorf("reasons = %v, want california_work_not_allowed", reasons)
	}

	g := NewRegistry()
	if err := g.Add(r); err != nil {
		t.Fatal(err)
	}
	if err := g.CompleteReassessment(r.ID, passJudgments(), TaxStatusUSPerson, testAt); err == nil {
		t.Error("CompleteReassessment for CA coach succeeded, want error")
	}
}

// TestTaxStatusUnconfirmedNotSellable は 2026-12-14 02:06 決定の形:
// 税務身分未確認でも他条件が揃えば販売可で、支払いは不可。
func TestTaxStatusUnconfirmedNotSellable(t *testing.T) {
	r := sellableRecord()
	r.TaxStatus = TaxStatusUnconfirmed
	ok, reasons := r.Sellable()
	if !ok {
		t.Fatalf("tax-unconfirmed coach not sellable: %v, want sellable", reasons)
	}
	if contains(reasons, "tax_status_unconfirmed") {
		t.Errorf("Sellable reasons = %v, want no tax_status_unconfirmed", reasons)
	}
	if ok, reasons := r.PaymentReady(); ok ||
		!contains(reasons, "tax_status_unconfirmed") {
		t.Errorf("PaymentReady = %v %v, want tax_status_unconfirmed", ok, reasons)
	}

	// 外国人×米国役務は、販売可能でも源泉体制が揃うまで支払えない。
	r.TaxStatus = TaxStatusForeign
	if ok, _ := r.Sellable(); !ok {
		t.Error("foreign coach with confirmed status not sellable, want sellable")
	}
	if ok, reasons := r.PaymentReady(); ok ||
		!contains(reasons, "withholding_setup_incomplete") {
		t.Errorf("PaymentReady = %v %v, want withholding_setup_incomplete", ok, reasons)
	}
	r.WithholdingSetupDone = true
	if ok, _ := r.PaymentReady(); !ok {
		t.Error("PaymentReady = false after withholding setup, want true")
	}
}

// TestWorkLocationUnconfirmedSellableButNotPaymentReady は
// 就労地未確認でも販売可・支払い不可で、確定すれば支払い側の
// 理由が消えることを確認します。
func TestWorkLocationUnconfirmedSellableButNotPaymentReady(t *testing.T) {
	r := sellableRecord()
	r.Work = WorkLocation{}
	if ok, reasons := r.Sellable(); !ok {
		t.Fatalf("work-unconfirmed coach not sellable: %v, want sellable", reasons)
	}
	if ok, reasons := r.PaymentReady(); ok ||
		!contains(reasons, "work_location_unconfirmed") {
		t.Errorf("PaymentReady = %v %v, want work_location_unconfirmed", ok, reasons)
	}
	r.Work = WorkLocation{Country: "US", State: "TX"}
	if ok, reasons := r.PaymentReady(); !ok {
		t.Errorf("PaymentReady after confirming work = %v %v, want true", ok, reasons)
	}
}

// TestWorkLocationChangeStopsSalesUntilReassessment は Issue 指定4項目目:
// 就労州変更時の再判定手順が記録され再判定まで販売停止すること。
func TestWorkLocationChangeStopsSalesUntilReassessment(t *testing.T) {
	g := NewRegistry()
	r := sellableRecord()
	if err := g.Add(r); err != nil {
		t.Fatal(err)
	}
	if got, _ := g.Get(r.ID); func() bool { ok, _ := got.Sellable(); return !ok }() {
		t.Fatal("precondition: coach should be sellable")
	}

	next := WorkLocation{Country: "US", State: "GA", City: "Atlanta"}
	if err := g.RecordWorkLocationChange(r.ID, next, testAt); err != nil {
		t.Fatal(err)
	}
	got, _ := g.Get(r.ID)
	if ok, reasons := got.Sellable(); ok ||
		!contains(reasons, "reassessment_pending") {
		t.Errorf("after change Sellable = %v %v, want reassessment_pending", ok, reasons)
	}
	found := false
	for _, e := range got.Events {
		if e.Kind == "work_location_change" &&
			strings.Contains(e.Detail, "reassessment required") &&
			strings.Contains(e.Detail, "sales stopped") {
			found = true
		}
	}
	if !found {
		t.Errorf("reassessment procedure not recorded: %+v", got.Events)
	}

	if err := g.CompleteReassessment(r.ID, passJudgments(), TaxStatusUSPerson, testAt); err != nil {
		t.Fatal(err)
	}
	got, _ = g.Get(r.ID)
	if ok, reasons := got.Sellable(); !ok {
		t.Errorf("after reassessment Sellable = false %v, want true", reasons)
	}
	if got.FinalConsentVersion == "" || got.FinalConsentAt.IsZero() {
		t.Error("final consent record lost by reassessment")
	}
}

// TestFinalConsentRecorded は Issue 指定5項目目:
// 最終同意の版・日時が記録されること。
func TestFinalConsentRecorded(t *testing.T) {
	g := SeedRegistry()
	if err := g.RecordFinalConsent("coach-jp-1", "", testAt); err == nil {
		t.Error("empty version accepted, want error")
	}
	if err := g.RecordFinalConsent("coach-jp-1", "us-coach-addendum-2026-12-13", time.Time{}); err == nil {
		t.Error("zero time accepted, want error")
	}
	if err := g.RecordFinalConsent("coach-jp-1", "us-coach-addendum-2026-12-13", testAt); err != nil {
		t.Fatal(err)
	}
	r, _ := g.Get("coach-jp-1")
	if r.FinalConsentVersion != "us-coach-addendum-2026-12-13" ||
		!r.FinalConsentAt.Equal(testAt) ||
		r.Judgments.FinalConsent != JudgmentPass {
		t.Errorf("final consent not recorded: %+v", r)
	}
	found := false
	for _, e := range r.Events {
		if e.Kind == "final_consent" && e.At.Equal(testAt) {
			found = true
		}
	}
	if !found {
		t.Errorf("final consent event not recorded: %+v", r.Events)
	}
}

// TestNYWrittenContractGate は NY 合算800ドル以上で書面契約なしでは
// 販売可能にならないことを確認します。
func TestNYWrittenContractGate(t *testing.T) {
	r := sellableRecord()
	r.ID, r.Name = "coach-us-ny", "Coach US NY"
	r.Work = WorkLocation{Country: "US", State: "NY"}
	r.NYPaymentAggregateCents = NYWrittenContractThresholdCents - 1
	if ok, _ := r.Sellable(); !ok {
		t.Error("below NY threshold not sellable, want sellable")
	}
	r.NYPaymentAggregateCents = NYWrittenContractThresholdCents
	if ok, reasons := r.Sellable(); ok ||
		!contains(reasons, "ny_written_contract_required") {
		t.Errorf("at NY threshold Sellable = %v %v, want ny_written_contract_required", ok, reasons)
	}
	r.NYWrittenContractDone = true
	if ok, _ := r.Sellable(); !ok {
		t.Error("with NY written contract not sellable, want sellable")
	}
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// TestFinalConsentNotRequiredForSale は 2026-12-20 02:23 運営者決定:
// 最終同意が未記録でも、ほかの条件が揃えば販売可能。
func TestFinalConsentNotRequiredForSale(t *testing.T) {
	r := sellableRecord()
	r.Judgments.FinalConsent = JudgmentPending
	r.FinalConsentVersion = ""
	r.FinalConsentAt = time.Time{}
	ok, reasons := r.Sellable()
	if !ok {
		t.Fatalf("Sellable = false %v, want true without final consent", reasons)
	}
	if ok, reasons := r.PaymentReady(); !ok {
		t.Fatalf("PaymentReady = false %v, want true without final consent", reasons)
	}
}
