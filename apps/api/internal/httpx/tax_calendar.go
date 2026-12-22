package httpx

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/push"
	"github.com/hinata/track-talk/apps/api/internal/salestax"
	"github.com/hinata/track-talk/apps/api/internal/taxcalendar"
	"github.com/jackc/pgx/v5"
)

// US wiring A20: tax-calendar persistence, deadline notification and
// deposit-record connection. EIN applications are fax-only (domain and
// DB check). Deposit records are bookkeeping for an operator-executed
// deposit; nothing here files or pays (B5). Deadline notifications use
// the dedupe table shared with A19, and sales-tax filing obligations
// use the same notification key A19 uses, so they never double-notify.

func taxObligationDomain(row db.TaxObligation) taxcalendar.Obligation {
	obligation := taxcalendar.Obligation{
		ID: row.SourceKey, Kind: taxcalendar.ObligationKind(row.Kind),
		Jurisdiction: row.Jurisdiction, DueDate: row.DueDate,
		Route:           taxcalendar.Route(row.Route),
		DepositRequired: row.DepositRequired,
		Status:          taxcalendar.ObligationStatus(row.Status),
		Note:            row.Note,
	}
	if row.CompletedAt != nil {
		obligation.CompletedAt = *row.CompletedAt
	}
	return obligation
}

// validateTaxObligation runs the domain rules (including EIN fax-only)
// before anything is persisted.
func validateTaxObligation(sourceKey, kind, jurisdiction, route string,
	dueDate time.Time, depositRequired bool) error {
	calendar := taxcalendar.NewCalendar()
	return calendar.Add(taxcalendar.Obligation{
		ID: sourceKey, Kind: taxcalendar.ObligationKind(kind),
		Jurisdiction: jurisdiction, DueDate: dueDate,
		Route: taxcalendar.Route(route), DepositRequired: depositRequired,
	})
}

var taxObligationKinds = map[string]bool{
	"sales_tax_registration": true, "sales_tax_filing": true,
	"sales_tax_payment": true, "withholding_deposit": true,
	"form_1042_filing": true, "form_1042s_delivery": true,
	"ein_application": true, "state_tax": true, "eci_pe_review": true,
}

var taxObligationRoutes = map[string]bool{
	"fax": true, "state_portal": true, "tax_accountant": true,
	"bank_deposit": true, "internal_review": true,
}

func (s *Server) adminTaxCalendarOverview(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	obligations, err := s.q.ListTaxObligations(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	basis, err := s.q.ListTaxBasisRecords(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	deposits, err := s.q.ListTaxDepositRecords(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	// 0件のとき sqlc は nil を返し JSON では null になる。管理画面は配列として読むので空配列で返す（本番点検 12/22）。
	if obligations == nil {
		obligations = []db.TaxObligation{}
	}
	if basis == nil {
		basis = []db.TaxBasisRecord{}
	}
	if deposits == nil {
		deposits = []db.TaxDepositRecord{}
	}
	now := time.Now().UTC()
	calendar := taxcalendar.NewCalendar()
	for _, row := range obligations {
		_ = calendar.Add(taxObligationDomain(row))
	}
	upcoming := calendar.Upcoming(now, 30)
	overdue := calendar.Overdue(now)
	form1099Required, form1099Basis := taxcalendar.Form1099Required()
	JSON(w, http.StatusOK, map[string]any{
		"obligations": obligations, "basis_records": basis,
		"deposit_records": deposits,
		"upcoming_count":  len(upcoming), "overdue_count": len(overdue),
		"form_1099_required":  form1099Required,
		"form_1099_basis":     form1099Basis,
		"rejudgment_triggers": taxcalendar.RejudgmentTriggers(),
	})
}

func (s *Server) adminCreateTaxObligation(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	var req struct {
		SourceKey       string `json:"source_key"`
		Kind            string `json:"kind"`
		Jurisdiction    string `json:"jurisdiction"`
		DueDate         string `json:"due_date"`
		Route           string `json:"route"`
		DepositRequired bool   `json:"deposit_required"`
		Note            string `json:"note"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "読めませんでした")
		return
	}
	dueDate, err := time.Parse("2006-01-02", req.DueDate)
	if err != nil || !taxObligationKinds[req.Kind] || !taxObligationRoutes[req.Route] ||
		strings.TrimSpace(req.SourceKey) == "" {
		Error(w, http.StatusUnprocessableEntity, "validation_error", "税務義務の入力が正しくありません")
		return
	}
	if err := validateTaxObligation(req.SourceKey, req.Kind, req.Jurisdiction,
		req.Route, dueDate, req.DepositRequired); err != nil {
		Error(w, http.StatusUnprocessableEntity, "validation_error", "EIN申請はfax経路のみです")
		return
	}
	var row db.TaxObligation
	duplicate := false
	err = s.tx(r.Context(), func(q *db.Queries) error {
		var err error
		row, err = q.InsertTaxObligation(r.Context(), db.InsertTaxObligationParams{
			ID: uuid.New(), SourceKey: req.SourceKey, Kind: req.Kind,
			Jurisdiction: req.Jurisdiction, DueDate: dueDate, Route: req.Route,
			DepositRequired: req.DepositRequired, Note: req.Note,
			UpdatedBy: &admin.ID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			duplicate = true
			return nil
		}
		if err != nil {
			return err
		}
		return recordAdminActionKey(r.Context(), q, r, admin.ID,
			"tax_calendar.obligation.create", "tax_obligation", req.SourceKey, nil,
			map[string]any{"kind": req.Kind, "due_date": req.DueDate})
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"obligation": row, "duplicate": duplicate})
}

func (s *Server) adminUpdateTaxObligationStatus(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
		return
	}
	var req struct {
		Status string `json:"status"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "読めませんでした")
		return
	}
	switch req.Status {
	case "pending", "done", "not_applicable":
	default:
		Error(w, http.StatusUnprocessableEntity, "validation_error", "状態が正しくありません")
		return
	}
	var completedAt *time.Time
	if req.Status == "done" {
		now := time.Now().UTC()
		completedAt = &now
	}
	var row db.TaxObligation
	err = s.tx(r.Context(), func(q *db.Queries) error {
		var err error
		row, err = q.UpdateTaxObligationStatus(r.Context(), db.UpdateTaxObligationStatusParams{
			Status: req.Status, CompletedAt: completedAt,
			UpdatedBy: &admin.ID, ID: id,
		})
		if err != nil {
			return err
		}
		return recordAdminAction(r.Context(), q, r, admin.ID,
			"tax_calendar.obligation.status", "tax_obligation", id, nil,
			map[string]any{"status": req.Status})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "not_found", "税務義務が見つかりませんでした")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, row)
}

func (s *Server) adminCreateTaxBasisRecord(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	var req struct {
		Kind      string `json:"kind"`
		Statement string `json:"statement"`
		Trigger   string `json:"trigger"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "読めませんでした")
		return
	}
	// ECI/PE and Form 1099 basis records stay separated (domain rule).
	records := &taxcalendar.BasisRecords{}
	if err := records.Record(taxcalendar.BasisRecord{
		Kind: taxcalendar.BasisKind(req.Kind), Statement: req.Statement,
		RecordedAt: time.Now().UTC(), Trigger: req.Trigger,
	}); err != nil {
		Error(w, http.StatusUnprocessableEntity, "validation_error", "根拠記録の入力が正しくありません")
		return
	}
	var row db.TaxBasisRecord
	err := s.tx(r.Context(), func(q *db.Queries) error {
		var err error
		row, err = q.InsertTaxBasisRecord(r.Context(), db.InsertTaxBasisRecordParams{
			Kind: req.Kind, Statement: req.Statement, Trigger: req.Trigger,
			RecordedBy: &admin.ID,
		})
		if err != nil {
			return err
		}
		return recordAdminActionKey(r.Context(), q, r, admin.ID,
			"tax_calendar.basis.create", "tax_basis", req.Kind, nil,
			map[string]any{"trigger": req.Trigger})
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, row)
}

// coachTaxProfileFromMatrix maps the A18 coach-matrix record to the
// payment gate profile. A missing record is unconfirmed (fail closed);
// confirmation results are never fabricated here (B4/B5).
func coachTaxProfileFromMatrix(coachID string, row *db.CoachMatrixRecord) taxcalendar.CoachTaxProfile {
	if row == nil {
		return taxcalendar.CoachTaxProfile{
			CoachID: coachID, TaxStatus: taxcalendar.TaxStatusUnconfirmed,
		}
	}
	return taxcalendar.CoachTaxProfile{
		CoachID: coachID, TaxStatus: taxcalendar.TaxStatus(row.TaxStatus),
		WorkCountry:          row.WorkCountry,
		WithholdingSetupDone: row.WithholdingSetupDone,
	}
}

// adminAssessTaxPayment is the pre-payment withholding/1042 gate. The
// A18 coach matrix is the only source: tax status, work country and
// withholding setup are read by coach_id, never taken from the request
// body, so an unconfirmed coach cannot be assessed as confirmed.
func (s *Server) adminAssessTaxPayment(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	var req struct {
		CoachID string `json:"coach_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "読めませんでした")
		return
	}
	coachID, err := uuid.Parse(req.CoachID)
	if err != nil {
		Error(w, http.StatusUnprocessableEntity, "validation_error", "コーチIDが正しくありません")
		return
	}
	source := "coach_matrix"
	var row *db.CoachMatrixRecord
	if found, err := s.q.GetCoachMatrix(r.Context(), coachID); err == nil {
		row = &found
	} else if errors.Is(err, pgx.ErrNoRows) {
		source = "coach_matrix_missing"
	} else {
		MapDBError(w, err)
		return
	}
	decision := taxcalendar.AssessPayment(coachTaxProfileFromMatrix(req.CoachID, row))
	JSON(w, http.StatusOK, map[string]any{
		"allowed":                decision.Allowed,
		"requires_withholding":   decision.RequiresWithholding,
		"withholding_rate_pct":   decision.WithholdingRatePct,
		"requires_form_1042":     decision.RequiresForm1042,
		"requires_ein":           decision.RequiresEIN,
		"requires_deposit_route": decision.RequiresDepositRoute,
		"reasons":                decision.Reasons,
		"source":                 source,
	})
}

// adminRecordTaxDeposit records an operator-executed deposit against a
// deposit-required pending obligation. It never executes a deposit.
func (s *Server) adminRecordTaxDeposit(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	var req struct {
		ObligationID   string `json:"obligation_id"`
		AmountCents    int64  `json:"amount_cents"`
		Currency       string `json:"currency"`
		Reference      string `json:"reference"`
		IdempotencyKey string `json:"idempotency_key"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "読めませんでした")
		return
	}
	obligationID, err := uuid.Parse(req.ObligationID)
	if err != nil || req.AmountCents <= 0 || strings.TrimSpace(req.IdempotencyKey) == "" ||
		strings.TrimSpace(req.Reference) == "" {
		Error(w, http.StatusUnprocessableEntity, "validation_error", "預託記録の入力が正しくありません")
		return
	}
	if req.Currency == "" {
		req.Currency = "USD"
	}
	var row db.TaxDepositRecord
	duplicate := false
	err = s.tx(r.Context(), func(q *db.Queries) error {
		obligation, err := q.GetTaxObligation(r.Context(), obligationID)
		if err != nil {
			return err
		}
		if !obligation.DepositRequired || obligation.Status != "pending" {
			return errors.New("deposit not applicable")
		}
		row, err = q.InsertTaxDepositRecord(r.Context(), db.InsertTaxDepositRecordParams{
			ObligationID: obligationID, AmountCents: req.AmountCents,
			Currency: strings.ToUpper(req.Currency), Reference: req.Reference,
			IdempotencyKey: req.IdempotencyKey, CreatedBy: &admin.ID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			duplicate = true
			return nil
		}
		if err != nil {
			return err
		}
		return recordAdminAction(r.Context(), q, r, admin.ID,
			"tax_calendar.deposit.record", "tax_obligation", obligationID, nil,
			map[string]any{"amount_cents": req.AmountCents, "currency": req.Currency})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "not_found", "税務義務が見つかりませんでした")
		return
	}
	if err != nil && strings.Contains(err.Error(), "deposit not applicable") {
		Error(w, http.StatusUnprocessableEntity, "deposit_not_applicable", "預託対象の未了義務ではありません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"deposit": row, "duplicate": duplicate})
}

// taxDeadlineNotificationKey shares A19's key shape for sales-tax
// filings so the same deadline is never notified twice.
// salesTaxFilingSourceKey is deterministic and identical to A19's
// deadline-notification key, so a filing synced from A19 registrations
// and notified by either check is notified exactly once.
func salesTaxFilingSourceKey(obligation salestax.FilingObligation) string {
	return fmt.Sprintf("sales_tax_filing:%s:%s:%s", obligation.State,
		obligation.PeriodEnd.Format("2006-01-02"),
		obligation.DueDate.Format("2006-01-02"))
}

func taxDeadlineNotificationKey(row db.TaxObligation) string {
	if row.Kind == "sales_tax_filing" &&
		strings.HasPrefix(row.SourceKey, "sales_tax_filing:") {
		return row.SourceKey
	}
	return "tax_obligation:" + row.SourceKey
}

// syncSalesTaxFilingObligations materializes A19 registration filing
// calendar entries as tax obligations (idempotent by source_key).
// Registrations are operator-entered only; nothing is seeded (B1).
func (s *Server) syncSalesTaxFilingObligations(w http.ResponseWriter,
	r *http.Request, adminID uuid.UUID, now time.Time) (int, bool) {
	_, filings, err := s.salesTaxFilingObligations(r.Context(), now)
	if err != nil {
		MapDBError(w, err)
		return 0, false
	}
	synced := 0
	err = s.tx(r.Context(), func(q *db.Queries) error {
		for _, filing := range filings {
			_, err := q.InsertTaxObligation(r.Context(), db.InsertTaxObligationParams{
				ID: uuid.New(), SourceKey: salesTaxFilingSourceKey(filing),
				Kind: "sales_tax_filing", Jurisdiction: filing.State,
				DueDate: filing.DueDate, Route: "state_portal",
				DepositRequired: false,
				Note: fmt.Sprintf("period %s to %s kind %s",
					filing.PeriodStart.Format("2006-01-02"),
					filing.PeriodEnd.Format("2006-01-02"), filing.Kind),
				UpdatedBy: &adminID,
			})
			if err == nil {
				synced++
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		return nil
	})
	if err != nil {
		MapDBError(w, err)
		return 0, false
	}
	return synced, true
}

func (s *Server) adminTaxCalendarDeadlineCheck(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	now := time.Now().UTC()
	synced, ok := s.syncSalesTaxFilingObligations(w, r, admin.ID, now)
	if !ok {
		return
	}
	obligations, err := s.q.ListTaxObligations(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	calendar := taxcalendar.NewCalendar()
	bySourceKey := map[string]db.TaxObligation{}
	for _, row := range obligations {
		_ = calendar.Add(taxObligationDomain(row))
		bySourceKey[row.SourceKey] = row
	}
	upcoming := calendar.Upcoming(now, 30)
	type notice struct{ key, title string }
	var notices []notice
	err = s.tx(r.Context(), func(q *db.Queries) error {
		for _, obligation := range upcoming {
			row := bySourceKey[obligation.ID]
			key := taxDeadlineNotificationKey(row)
			if _, err := q.InsertTaxCalendarDeadlineNotification(r.Context(),
				db.InsertTaxCalendarDeadlineNotificationParams{
					NotificationKey: key, Kind: row.Kind, DueDate: row.DueDate,
				}); err == nil {
				notices = append(notices, notice{key, fmt.Sprintf(
					"税務期限 %s %s %s", row.Kind, row.Jurisdiction,
					row.DueDate.Format("2006-01-02"))})
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		return recordAdminActionKey(r.Context(), q, r, admin.ID,
			"tax_calendar.deadline_check", "tax_calendar", "deadlines", nil,
			map[string]any{"notices": len(notices), "synced_filings": synced})
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	if ids, err := s.q.ListAdminProfileIDs(r.Context()); err == nil {
		for _, n := range notices {
			for _, id := range ids {
				s.notify(r.Context(), id, notifyImportant, push.Message{
					Title: n.title, URL: "/admin/tax-calendar", Tag: n.key,
				}, 7*24*time.Hour)
			}
		}
	}
	JSON(w, http.StatusOK, map[string]any{
		"upcoming": len(upcoming), "notices": len(notices),
		"synced_filings": synced,
	})
}
