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
	// ABC・IRS・FLSA を合格・対象外にするには勤務地（米国なら州）が先に要る。
	for _, work := range []coachmatrix.WorkLocation{{}, {Country: "US"}} {
		bad = completeCoachMatrixRecord()
		bad.Work = work
		if _, err := applyCoachMatrixUpdate(nil, bad, now); err == nil {
			t.Fatalf("classification pass without work location accepted: %+v", work)
		}
		bad.Judgments.ABC, bad.Judgments.IRS, bad.Judgments.FLSA = coachmatrix.JudgmentPending, coachmatrix.JudgmentPending, coachmatrix.JudgmentPending
		if _, err := applyCoachMatrixUpdate(nil, bad, now); err != nil {
			t.Fatalf("pending classification without work location rejected: %v", err)
		}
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

func TestNYAggregate(t *testing.T) {
	ctx := t.Context()
	s := commerceTestServer(t)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	q := db.New(tx)
	id := uuid.New()
	now := time.Date(2026, 12, 15, 16, 0, 0, 0, time.UTC)
	row := db.CoachMatrixRecord{CoachID: id, WorkCountry: "US", WorkState: "NY"}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("CREATE TEMP TABLE coach_payouts(coach_id uuid,paid_at timestamptz,amount_yen int,status text)")
	exec("CREATE TEMP TABLE coach_remittances(coach_id uuid,sent_at timestamptz,amount_minor bigint,currency text,status text)")
	exec("CREATE TEMP TABLE ttm_rates(currency text,published_on date,rate_micros bigint)")
	exec("CREATE TEMP TABLE ny_aggregate_notice_state(coach_id uuid primary key,kind text,notified_at timestamptz,effective_cents bigint)")
	exec(`INSERT INTO coach_payouts VALUES ($1,$2,151,'paid'),($1,$2,10000,'failed'),($1,$2::timestamptz+interval '1 second',500,'paid')`, id, now)
	exec(`INSERT INTO coach_remittances VALUES ($1,$2,79897,'USD','sent'),($1,$2::timestamptz-interval '1 second',500,'USD','sent'),($1,$2,400,'USD','pending')`, id, now.Add(-120*24*time.Hour))
	exec(`INSERT INTO coach_remittances VALUES ($1,$2,1,'GBP','sent')`, id, now)
	read := func() coachmatrix.CoachRecord {
		t.Helper()
		r, e := nyRecord(ctx, q, row, "", now)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	rec := read()
	_, reasons := rec.Sellable()
	if !slices.Contains(reasons, "ny_aggregate_unverifiable") || nyNoticeKind(rec) != "unverifiable" {
		t.Fatal(reasons)
	}
	exec(`INSERT INTO ttm_rates VALUES ('USD','2026-12-02',150000000),('GBP','2026-12-16',190000000)`)
	rec = read()
	_, reasons = rec.Sellable()
	if rec.NYEffectiveCents != 80000 || rec.NYAutomaticCents != 80000 || rec.NYPaymentAggregateCents != 0 || !slices.Contains(reasons, "ny_written_contract_required") {
		t.Fatal(rec, reasons)
	}
	row.NyPaymentAggregateCents = 81000
	if read().NYEffectiveCents != 81000 {
		t.Fatal("manual floor")
	}
	row.NyWrittenContractDone = true
	if nyNoticeKind(read()) != "" {
		t.Fatal("contract complete")
	}
	row.WorkState = "FL"
	if read().NYAutomaticCents != 0 {
		t.Fatal("not NY")
	}
	rec.NYEffectiveCents = 60000
	if nyNoticeKind(rec) != "" {
		t.Fatal("600 exactly")
	}
	rec.NYEffectiveCents++
	if nyNoticeKind(rec) != "over_600" {
		t.Fatal("over 600")
	}
	claim := func(kind string, want int64) {
		t.Helper()
		n, err := q.ClaimNYNotice(ctx, db.ClaimNYNoticeParams{CoachID: id, Kind: kind, NotifiedAt: now, EffectiveCents: rec.NYEffectiveCents})
		if err != nil || n != want {
			t.Fatalf("claim %d %v", n, err)
		}
	}
	claim("over_600", 1)
	claim("over_600", 0)
	claim("unverifiable", 1)
	claim("unverifiable", 0)
	if err := q.ClearNYNotice(ctx, id); err != nil {
		t.Fatal(err)
	}
	claim("over_600", 1)
}
