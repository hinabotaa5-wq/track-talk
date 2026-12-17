package httpx

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/coachmatrix"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5/pgconn"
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

func TestCoachMatrixPayableReadFailure(t *testing.T) {
	s := commerceTestServer(t)
	ctx := t.Context()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	// Temporary relations isolate a broken reward read from all other connections.
	for _, stmt := range []string{
		"CREATE TEMP TABLE coach_matrix_records (LIKE public.coach_matrix_records INCLUDING DEFAULTS)",
		"CREATE TEMP TABLE coach_reward_records (id uuid)",
	} {
		if _, err := tx.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	id := uuid.New()
	_, err = tx.Exec(ctx, `INSERT INTO coach_matrix_records
		(coach_id, abc,irs,flsa,insurance,freelance,contract,final_consent,final_consent_version,final_consent_at)
		VALUES ($1,'pass','pass','pass','pass','pass','pass','pass','test',now())`, id)
	if err != nil {
		t.Fatal(err)
	}
	err = requireCoachUSSellable(ctx, db.New(tx), id)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42703" {
		t.Fatalf("expected missing reward column error, got %v", err)
	}
}
