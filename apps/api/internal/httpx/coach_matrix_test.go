package httpx

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/coachmatrix"
)

func completeCoachMatrixRecord() coachmatrix.CoachRecord {
	return coachmatrix.CoachRecord{
		ID:        uuid.NewString(),
		Work:      coachmatrix.WorkLocation{Country: "US", State: "FL", City: "Orlando"},
		TaxStatus: coachmatrix.TaxStatusUSPerson,
		Judgments: coachmatrix.Judgments{
			ABC: coachmatrix.JudgmentPass, IRS: coachmatrix.JudgmentPass,
			FLSA: coachmatrix.JudgmentPass, Insurance: coachmatrix.JudgmentPass,
			Freelance: coachmatrix.JudgmentPass, Contract: coachmatrix.JudgmentPass,
			FinalConsent: coachmatrix.JudgmentPass,
		},
		FinalConsentVersion: "v1",
		FinalConsentAt:      time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC),
	}
}

func TestCoachMatrixDefaultNotSellable(t *testing.T) {
	record := defaultCoachMatrixRecord(uuid.New(), "Coach")
	sellable, reasons := record.Sellable()
	if sellable {
		t.Fatal("unconfirmed coach sellable")
	}
	for _, want := range []string{"abc_pending", "final_consent_incomplete"} {
		if !slices.Contains(reasons, want) {
			t.Fatalf("reasons %v missing %s", reasons, want)
		}
	}
	// 就労地・税務身分は販売前遮断ではなく初回支払い前確認
	// （2026-12-14 02:06 決定）。
	for _, notWant := range []string{"work_location_unconfirmed", "tax_status_unconfirmed"} {
		if slices.Contains(reasons, notWant) {
			t.Fatalf("sellable reasons %v must not contain %s", reasons, notWant)
		}
	}
	paymentReady, paymentReasons := record.PaymentReady()
	if paymentReady {
		t.Fatal("unconfirmed coach payment ready")
	}
	for _, want := range []string{"work_location_unconfirmed", "tax_status_unconfirmed"} {
		if !slices.Contains(paymentReasons, want) {
			t.Fatalf("payment reasons %v missing %s", paymentReasons, want)
		}
	}
}

func TestCoachMatrixCompleteSellableAndCaliforniaBlocked(t *testing.T) {
	record := completeCoachMatrixRecord()
	if sellable, reasons := record.Sellable(); !sellable {
		t.Fatalf("complete record not sellable: %v", reasons)
	}
	record.Work.State = "CA"
	sellable, reasons := record.Sellable()
	if sellable || !slices.Contains(reasons, "california_work_not_allowed") {
		t.Fatalf("CA coach sellable=%v reasons=%v", sellable, reasons)
	}
}

func TestApplyCoachMatrixUpdateWorkChangeForcesReassessment(t *testing.T) {
	now := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	existing := completeCoachMatrixRecord()
	submitted := existing
	submitted.Work = coachmatrix.WorkLocation{Country: "US", State: "AZ", City: "Phoenix"}
	merged, err := applyCoachMatrixUpdate(&existing, submitted, now)
	if err != nil {
		t.Fatal(err)
	}
	if !merged.ReassessmentPending || merged.Judgments.ABC != coachmatrix.JudgmentPending ||
		merged.Judgments.IRS != coachmatrix.JudgmentPending {
		t.Fatalf("merged = %+v", merged)
	}
	if sellable, _ := merged.Sellable(); sellable {
		t.Fatal("reassessment-pending coach sellable")
	}
	// Final consent pass without version/time is rejected, never fabricated.
	bad := completeCoachMatrixRecord()
	bad.FinalConsentVersion = ""
	bad.FinalConsentAt = time.Time{}
	if _, err := applyCoachMatrixUpdate(nil, bad, now); err == nil {
		t.Fatal("consent pass without version/time accepted")
	}
	// Invalid judgment values are rejected.
	bad = completeCoachMatrixRecord()
	bad.Judgments.ABC = "maybe"
	if _, err := applyCoachMatrixUpdate(nil, bad, now); err == nil {
		t.Fatal("invalid judgment accepted")
	}
}
