package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/coachmatrix"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

// US wiring A18 (US-07): persistence, admin surface and the US purchase
// gate for the coach judgment matrix. A coach with no record is
// unconfirmed and cannot be sold to US buyers; confirmation itself is
// operator work (B4) and no result is fabricated here. JP sales do not
// consult the matrix.

func pendingJudgments() coachmatrix.Judgments {
	return coachmatrix.Judgments{
		ABC: coachmatrix.JudgmentPending, IRS: coachmatrix.JudgmentPending,
		FLSA: coachmatrix.JudgmentPending, Insurance: coachmatrix.JudgmentPending,
		Freelance: coachmatrix.JudgmentPending, Contract: coachmatrix.JudgmentPending,
		FinalConsent: coachmatrix.JudgmentPending,
	}
}

func defaultCoachMatrixRecord(coachID uuid.UUID, name string) coachmatrix.CoachRecord {
	return coachmatrix.CoachRecord{
		ID: coachID.String(), Name: name,
		TaxStatus: coachmatrix.TaxStatusUnconfirmed,
		Judgments: pendingJudgments(),
	}
}

func coachMatrixDomain(row db.CoachMatrixRecord, name string) coachmatrix.CoachRecord {
	record := coachmatrix.CoachRecord{
		ID: row.CoachID.String(), Name: name,
		Work: coachmatrix.WorkLocation{
			Country: row.WorkCountry, State: row.WorkState, City: row.WorkCity,
		},
		ResidenceCountry:        row.ResidenceCountry,
		TaxStatus:               coachmatrix.TaxStatus(row.TaxStatus),
		WithholdingSetupDone:    row.WithholdingSetupDone,
		FinalConsentVersion:     row.FinalConsentVersion,
		NYPaymentAggregateCents: row.NyPaymentAggregateCents,
		NYWrittenContractDone:   row.NyWrittenContractDone,
		ReassessmentPending:     row.ReassessmentPending,
		Judgments: coachmatrix.Judgments{
			ABC: coachmatrix.Judgment(row.Abc), IRS: coachmatrix.Judgment(row.Irs),
			FLSA: coachmatrix.Judgment(row.Flsa), Insurance: coachmatrix.Judgment(row.Insurance),
			Freelance:    coachmatrix.Judgment(row.Freelance),
			Contract:     coachmatrix.Judgment(row.Contract),
			FinalConsent: coachmatrix.Judgment(row.FinalConsent),
		},
	}
	if row.FinalConsentAt != nil {
		record.FinalConsentAt = *row.FinalConsentAt
	}
	_ = json.Unmarshal(row.Events, &record.Events)
	return record
}

type coachMatrixView struct {
	CoachID        uuid.UUID               `json:"coach_id"`
	Name           string                  `json:"name"`
	Status         string                  `json:"status"`
	Record         coachmatrix.CoachRecord `json:"record"`
	HasRecord      bool                    `json:"has_record"`
	Sellable       bool                    `json:"sellable"`
	Reasons        []string                `json:"reasons"`
	PaymentReady   bool                    `json:"payment_ready"`
	PaymentReasons []string                `json:"payment_reasons"`
}

func coachMatrixViewOf(coachID uuid.UUID, name, status string,
	record coachmatrix.CoachRecord, hasRecord bool) coachMatrixView {
	sellable, reasons := record.Sellable()
	paymentReady, paymentReasons := record.PaymentReady()
	if reasons == nil {
		reasons = []string{}
	}
	if paymentReasons == nil {
		paymentReasons = []string{}
	}
	return coachMatrixView{
		CoachID: coachID, Name: name, Status: status, Record: record,
		HasRecord: hasRecord, Sellable: sellable, Reasons: reasons,
		PaymentReady: paymentReady, PaymentReasons: paymentReasons,
	}
}

func (s *Server) adminListCoachMatrix(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	coaches, err := s.q.ListCoachesForMatrix(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	rows, err := s.q.ListCoachMatrixRecords(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	byCoach := map[uuid.UUID]db.CoachMatrixRecord{}
	for _, row := range rows {
		byCoach[row.CoachID] = row
	}
	views := make([]coachMatrixView, 0, len(coaches))
	for _, coach := range coaches {
		if row, ok := byCoach[coach.ProfileID]; ok {
			rec, err := nyRecord(r.Context(), s.q, row, coach.Name, s.now())
			if err != nil {
				MapDBError(w, err)
				return
			}
			views = append(views, coachMatrixViewOf(coach.ProfileID, coach.Name, coach.Status, rec, true))
		} else {
			views = append(views, coachMatrixViewOf(coach.ProfileID, coach.Name,
				coach.Status, defaultCoachMatrixRecord(coach.ProfileID, coach.Name), false))
		}
	}
	JSON(w, http.StatusOK, map[string]any{"coaches": views})
}

type coachMatrixUpdateRequest struct {
	WorkCountry             string                `json:"work_country"`
	WorkState               string                `json:"work_state"`
	WorkCity                string                `json:"work_city"`
	ResidenceCountry        string                `json:"residence_country"`
	TaxStatus               string                `json:"tax_status"`
	WithholdingSetupDone    bool                  `json:"withholding_setup_done"`
	Judgments               coachmatrix.Judgments `json:"judgments"`
	FinalConsentVersion     string                `json:"final_consent_version"`
	FinalConsentAt          *time.Time            `json:"final_consent_at"`
	NYPaymentAggregateCents int64                 `json:"ny_payment_aggregate_cents"`
	NYWrittenContractDone   bool                  `json:"ny_written_contract_done"`
	ReassessmentPending     bool                  `json:"reassessment_pending"`
}

func validJudgment(j coachmatrix.Judgment) bool {
	switch j {
	case coachmatrix.JudgmentPending, coachmatrix.JudgmentPass,
		coachmatrix.JudgmentFail, coachmatrix.JudgmentNotApplicable:
		return true
	}
	return false
}

// applyCoachMatrixUpdate merges one admin submission into the stored
// record. A work-location change forces reassessment (location-dependent
// judgments return to pending) unless the submission itself records the
// reassessment as still pending with fresh judgments entered afterwards;
// the operator clears reassessment_pending in a later update once the
// re-check is done. Final consent passes only with version and time.
func applyCoachMatrixUpdate(existing *coachmatrix.CoachRecord,
	submitted coachmatrix.CoachRecord, now time.Time) (coachmatrix.CoachRecord, error) {
	for _, j := range []coachmatrix.Judgment{
		submitted.Judgments.ABC, submitted.Judgments.IRS, submitted.Judgments.FLSA,
		submitted.Judgments.Insurance, submitted.Judgments.Freelance,
		submitted.Judgments.Contract, submitted.Judgments.FinalConsent,
	} {
		if !validJudgment(j) {
			return coachmatrix.CoachRecord{}, errors.New("invalid judgment")
		}
	}
	// 勤務地（米国なら州まで）が未確認のまま ABC・IRS・FLSA を合格・対象外に
	// しない。勤務地が空だと CA 就労の遮断が働かないため、分類の判定より先に
	// 勤務地を入れる（2026-12-19 運営者決定。勤務地自体は初回支払い前の項目のまま）。
	if !submitted.Work.Confirmed() {
		for _, j := range []coachmatrix.Judgment{
			submitted.Judgments.ABC, submitted.Judgments.IRS, submitted.Judgments.FLSA,
		} {
			if j == coachmatrix.JudgmentPass || j == coachmatrix.JudgmentNotApplicable {
				return coachmatrix.CoachRecord{}, errors.New("invalid classification without confirmed work location")
			}
		}
	}
	switch submitted.TaxStatus {
	case coachmatrix.TaxStatusUnconfirmed, coachmatrix.TaxStatusUSPerson,
		coachmatrix.TaxStatusForeign:
	default:
		return coachmatrix.CoachRecord{}, errors.New("invalid tax status")
	}
	if submitted.NYPaymentAggregateCents < 0 {
		return coachmatrix.CoachRecord{}, errors.New("invalid NY aggregate")
	}
	if strings.TrimSpace(submitted.FinalConsentVersion) != "" &&
		!submitted.FinalConsentAt.IsZero() {
		submitted.Judgments.FinalConsent = coachmatrix.JudgmentPass
	}
	if submitted.Judgments.FinalConsent == coachmatrix.JudgmentPass &&
		(strings.TrimSpace(submitted.FinalConsentVersion) == "" ||
			submitted.FinalConsentAt.IsZero()) {
		return coachmatrix.CoachRecord{}, errors.New("final consent version and time are required")
	}
	if existing != nil {
		submitted.Events = existing.Events
		workChanged := existing.Work != submitted.Work
		if workChanged && existing.Work.Confirmed() {
			submitted.ReassessmentPending = true
			submitted.Judgments.ABC = coachmatrix.JudgmentPending
			submitted.Judgments.IRS = coachmatrix.JudgmentPending
			submitted.Judgments.FLSA = coachmatrix.JudgmentPending
			submitted.Judgments.Freelance = coachmatrix.JudgmentPending
			submitted.Events = append(submitted.Events, coachmatrix.Event{
				At: now, Kind: "work_location_change",
				Detail: "work location changed; reassessment required, sales stopped until complete",
			})
		}
	}
	sellable, reasons := submitted.Sellable()
	detail := "sellable=false reasons=" + strings.Join(reasons, ",")
	if sellable {
		detail = "sellable=true"
	}
	submitted.Events = append(submitted.Events, coachmatrix.Event{
		At: now, Kind: "admin_update", Detail: detail,
	})
	return submitted, nil
}

func (s *Server) adminPutCoachMatrix(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	coachID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
		return
	}
	var req coachMatrixUpdateRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "読めませんでした")
		return
	}
	now := time.Now().UTC()
	submitted := coachmatrix.CoachRecord{
		ID: coachID.String(),
		Work: coachmatrix.WorkLocation{
			Country: strings.ToUpper(strings.TrimSpace(req.WorkCountry)),
			State:   strings.ToUpper(strings.TrimSpace(req.WorkState)),
			City:    strings.TrimSpace(req.WorkCity),
		},
		ResidenceCountry:        strings.ToUpper(strings.TrimSpace(req.ResidenceCountry)),
		TaxStatus:               coachmatrix.TaxStatus(req.TaxStatus),
		WithholdingSetupDone:    req.WithholdingSetupDone,
		Judgments:               req.Judgments,
		FinalConsentVersion:     strings.TrimSpace(req.FinalConsentVersion),
		NYPaymentAggregateCents: req.NYPaymentAggregateCents,
		NYWrittenContractDone:   req.NYWrittenContractDone,
		ReassessmentPending:     req.ReassessmentPending,
	}
	if req.FinalConsentAt != nil {
		submitted.FinalConsentAt = *req.FinalConsentAt
	}
	var view coachMatrixView
	err = s.tx(r.Context(), func(q *db.Queries) error {
		if _, err := q.LockCoachProfileForMatrix(r.Context(), coachID); err != nil {
			return err
		}
		var existing *coachmatrix.CoachRecord
		var before any
		if row, err := q.GetCoachMatrix(r.Context(), coachID); err == nil {
			record, err := nyRecord(r.Context(), q, row, "", now)
			if err != nil {
				return err
			}
			existing = &record
			sellable, reasons := record.Sellable()
			before = map[string]any{"sellable": sellable, "reasons": reasons,
				"tax_status": string(record.TaxStatus)}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if submitted.WorksInNY() {
			totals, err := nyRecord(r.Context(), q, db.CoachMatrixRecord{CoachID: coachID, WorkCountry: submitted.Work.Country, WorkState: submitted.Work.State, NyPaymentAggregateCents: submitted.NYPaymentAggregateCents}, "", now)
			if err != nil {
				return err
			}
			submitted.NYAutomaticCents, submitted.NYEffectiveCents, submitted.NYAggregateUnverifiable = totals.NYAutomaticCents, totals.NYEffectiveCents, totals.NYAggregateUnverifiable
		}
		merged, err := applyCoachMatrixUpdate(existing, submitted, now)
		if err != nil {
			return err
		}
		events, err := json.Marshal(merged.Events)
		if err != nil {
			return err
		}
		var consentAt *time.Time
		if !merged.FinalConsentAt.IsZero() {
			consentAt = &merged.FinalConsentAt
		}
		row, err := q.UpsertCoachMatrix(r.Context(), db.UpsertCoachMatrixParams{
			CoachID: coachID, WorkCountry: merged.Work.Country,
			WorkState: merged.Work.State, WorkCity: merged.Work.City,
			ResidenceCountry:        merged.ResidenceCountry,
			TaxStatus:               string(merged.TaxStatus),
			WithholdingSetupDone:    merged.WithholdingSetupDone,
			Abc:                     string(merged.Judgments.ABC),
			Irs:                     string(merged.Judgments.IRS),
			Flsa:                    string(merged.Judgments.FLSA),
			Insurance:               string(merged.Judgments.Insurance),
			Freelance:               string(merged.Judgments.Freelance),
			Contract:                string(merged.Judgments.Contract),
			FinalConsent:            string(merged.Judgments.FinalConsent),
			FinalConsentVersion:     merged.FinalConsentVersion,
			FinalConsentAt:          consentAt,
			NyPaymentAggregateCents: merged.NYPaymentAggregateCents,
			NyWrittenContractDone:   merged.NYWrittenContractDone,
			ReassessmentPending:     merged.ReassessmentPending,
			Events:                  events, UpdatedBy: &admin.ID,
		})
		if err != nil {
			return err
		}
		computed, err := nyRecord(r.Context(), q, row, "", s.now())
		if err != nil {
			return err
		}
		view = coachMatrixViewOf(coachID, "", "", computed, true)
		return recordAdminAction(r.Context(), q, r, admin.ID,
			"coach_matrix.update", "coach", coachID, before,
			map[string]any{"sellable": view.Sellable, "reasons": view.Reasons,
				"tax_status":   string(merged.TaxStatus),
				"work_country": merged.Work.Country, "work_state": merged.Work.State})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "not_found", "コーチが見つかりませんでした")
		return
	}
	if err != nil {
		// Validation failures from applyCoachMatrixUpdate are plain errors.
		if strings.Contains(err.Error(), "invalid") ||
			strings.Contains(err.Error(), "final consent") {
			Error(w, http.StatusUnprocessableEntity, "validation_error", "判定記録の入力が正しくありません")
			return
		}
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, view)
}

// requireCoachUSSellable is the server-side US purchase gate: a coach
// without a complete matrix record cannot be sold to US buyers.
func requireCoachUSSellable(ctx context.Context, q *db.Queries, coachID uuid.UUID) error {
	row, err := q.GetCoachMatrix(ctx, coachID)
	if errors.Is(err, pgx.ErrNoRows) {
		return &ticketRuleError{"coach_not_us_sellable",
			"このコーチは現在、米国向けの受付をしていません"}
	}
	if err != nil {
		return err
	}
	record, err := nyRecord(ctx, q, row, "", time.Now())
	if err != nil {
		return err
	}
	sellable, _ := record.Sellable()
	if sellable && len(record.PaymentOnlyReasons()) > 0 {
		due, err := q.HasPayableUSDCoachReward(ctx, db.HasPayableUSDCoachRewardParams{
			CoachID: coachID, ClosingOnOrBefore: time.Now(),
		})
		if err != nil {
			return err
		}
		sellable = !due
	}
	if !sellable {
		return &ticketRuleError{"coach_not_us_sellable",
			"このコーチは現在、米国向けの受付をしていません"}
	}
	return nil
}
