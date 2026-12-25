package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/hinata/track-talk/apps/api/internal/commerce"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/push"
	"github.com/hinata/track-talk/apps/api/internal/salestax"
	"github.com/jackc/pgx/v5"
)

// US wiring A19: sales-tax operations. Registrations are operator-entered
// after a real registration exists (never seeded or guessed, B1).
// Nexus thresholds come from the determination table (secondary sources,
// unconfirmed) and can be replaced per state via threshold overrides
// without a deploy. State holds are an additional operational stop on
// top of the code-level blocks; releasing a hold never bypasses the
// WA/CT/NV/AK/CO code blocks. PA/WV remain sellable below threshold and
// are monitored here. No real filing or payment is executed: the
// liability ledger only records operator-entered amounts.

type salesTaxStateView struct {
	State               string   `json:"state"`
	Name                string   `json:"name"`
	Classification      string   `json:"classification"`
	OpenUnderThreshold  bool     `json:"open_under_threshold"`
	RegisterAtThreshold bool     `json:"register_at_threshold"`
	ThresholdCents      int64    `json:"threshold_cents"`
	TxThreshold         int64    `json:"tx_threshold"`
	ThresholdMode       string   `json:"threshold_mode"`
	ThresholdSource     string   `json:"threshold_source"` // table_unconfirmed | override
	NexusPeriod         string   `json:"nexus_period"`
	WindowLabel         string   `json:"window_label"`
	GrossSalesCents     int64    `json:"gross_sales_cents"`
	NetSalesCents       int64    `json:"net_sales_cents"`
	TaxCents            int64    `json:"tax_cents"`
	TxCount             int64    `json:"tx_count"`
	RatioBps            int64    `json:"ratio_bps"`
	AlertLevel          string   `json:"alert_level"`
	Exceeded            bool     `json:"exceeded"`
	HoldActive          bool     `json:"hold_active"`
	HoldReasons         []string `json:"hold_reasons"`
	Registered          bool     `json:"registered"`
}

// assessNexusLevel is the pure threshold assessment. Gross sales (P) are
// used for the ratio so monitoring stays conservative while the sales
// definition is unconfirmed; net (P-C) is reported alongside. Both are
// after executed refunds (see nexusRefundOf): a refunded sale is a
// cancelled sale, not a sale counted toward the threshold.
func assessNexusLevel(thresholdCents, txThreshold int64, mode string,
	grossCents, txCount int64) (ratioBps int64, level string, exceeded bool) {
	if thresholdCents <= 0 || mode == "none" || mode == "" {
		return 0, "", false
	}
	ratioBps = grossCents * 10000 / thresholdCents
	amountHit := grossCents >= thresholdCents
	txHit := txThreshold > 0 && txCount >= txThreshold
	switch mode {
	case "amount_or_tx", string(salestax.NexusAmountOrTx):
		exceeded = amountHit || txHit
	case "amount_and_tx", string(salestax.NexusAmountAndTx):
		exceeded = amountHit && txHit
	default:
		exceeded = amountHit
	}
	switch {
	case exceeded:
		level = string(salestax.AlertExceeded)
	case ratioBps >= 8000:
		level = string(salestax.Alert80)
	case ratioBps >= 5000:
		level = string(salestax.Alert50)
	}
	return ratioBps, level, exceeded
}

func nexusAlertRank(level string) int {
	switch salestax.NexusAlertLevel(level) {
	case salestax.Alert50:
		return 1
	case salestax.Alert80:
		return 2
	case salestax.AlertExceeded:
		return 3
	}
	return 0
}

type nexusAlertCandidate struct {
	State      string
	Level      string
	PeriodKey  string
	RatioBps   int64
	SalesCents int64
	TxCount    int64
}

// nexusAlertPeriodKey is the dedupe period for an alert. A rolling
// 12-month window is labelled by month (rolling12-YYYY-MM) for display,
// but the month must not make the same level notify again every month:
// dedupe is per state and level, so the rolling label collapses to a
// constant. Calendar-year and fiscal-year labels stay distinct, so a
// new measurement period still re-notifies (see migration 000263).
func nexusAlertPeriodKey(periodKey string) string {
	if periodKey == "rolling12" || strings.HasPrefix(periodKey, "rolling12-") {
		return "rolling12"
	}
	return periodKey
}

func nexusAlertDedupeKey(state, periodKey string) string {
	return state + "|" + nexusAlertPeriodKey(periodKey)
}

// newNexusAlertCandidates returns only level transitions not yet
// notified, so 50% and 80% each notify once per state (and measurement
// period, except that a rolling-12 window does not re-notify monthly).
// Previous keys may carry legacy monthly rolling12 labels; they fold
// into the same dedupe key, keeping the highest notified level.
func newNexusAlertCandidates(previous map[string]string,
	current []nexusAlertCandidate) []nexusAlertCandidate {
	notified := map[string]string{}
	for key, level := range previous {
		state, periodKey, ok := strings.Cut(key, "|")
		if !ok {
			continue
		}
		dedupeKey := nexusAlertDedupeKey(state, periodKey)
		if nexusAlertRank(level) > nexusAlertRank(notified[dedupeKey]) {
			notified[dedupeKey] = level
		}
	}
	var out []nexusAlertCandidate
	for _, c := range current {
		key := nexusAlertDedupeKey(c.State, c.PeriodKey)
		if c.Level != "" && nexusAlertRank(c.Level) > nexusAlertRank(notified[key]) {
			out = append(out, c)
		}
	}
	return out
}

// nexusWindow is one measurement window [from, to). A zero bound is open.
// Records without a paid date are counted in every window (conservative).
type nexusWindow struct {
	label string
	from  time.Time
	to    time.Time
}

func (w nexusWindow) contains(t time.Time) bool {
	if t.IsZero() {
		return true
	}
	if !w.from.IsZero() && t.Before(w.from) {
		return false
	}
	if !w.to.IsZero() && !t.Before(w.to) {
		return false
	}
	return true
}

// nexusWindows maps a determination-table measurement period to the
// windows to assess. Calendar-year states assess both the previous year
// (the determination year, e.g. PA collection starts the next April 1)
// and the current year to date (early warning), and the larger total
// drives the alert. Unknown periods fall back to all-time totals so
// monitoring never understates.
func nexusWindows(period string, now time.Time) []nexusWindow {
	now = now.UTC()
	year := func(y int) nexusWindow {
		return nexusWindow{
			label: fmt.Sprintf("%04d", y),
			from:  time.Date(y, 1, 1, 0, 0, 0, 0, time.UTC),
			to:    time.Date(y+1, 1, 1, 0, 0, 0, 0, time.UTC),
		}
	}
	switch {
	case strings.Contains(period, "前暦年"), strings.Contains(period, "当年または前年"):
		return []nexusWindow{year(now.Year() - 1), year(now.Year())}
	case strings.Contains(period, "9月30日"):
		startYear := now.Year()
		if now.Month() < time.October {
			startYear--
		}
		periodOf := func(y int) nexusWindow {
			return nexusWindow{
				label: fmt.Sprintf("%04d-10/%04d-09", y, y+1),
				from:  time.Date(y, 10, 1, 0, 0, 0, 0, time.UTC),
				to:    time.Date(y+1, 10, 1, 0, 0, 0, 0, time.UTC),
			}
		}
		return []nexusWindow{periodOf(startYear - 1), periodOf(startYear)}
	case strings.Contains(period, "直前12か月"), strings.Contains(period, "前12か月"),
		strings.Contains(period, "直前4"):
		return []nexusWindow{{
			label: "rolling12-" + now.Format("2006-01"),
			from:  now.AddDate(-1, 0, 0),
		}}
	default:
		return []nexusWindow{{label: "all"}}
	}
}

func aggregateInWindow(records []salestax.SaleRecord, w nexusWindow) (map[string]salestax.StateSales, error) {
	filtered := make([]salestax.SaleRecord, 0, len(records))
	for _, r := range records {
		if w.contains(r.Date) {
			filtered = append(filtered, r)
		}
	}
	return salestax.AggregateSales(filtered)
}

// nexusRefund is the executed refund of one US order, split on the same
// bases as the nexus records: gross on P, net on P-C (cash excluding tax,
// so the coupon is never deducted twice) and tax on T.
type nexusRefund struct {
	gross int64
	net   int64
	tax   int64
	full  bool
}

// nexusRefundOf recomputes an order's executed refund from its refunded
// units with the refund engine itself (CM-06 gross allocations and the
// cumulative ledger), so the deduction equals what was actually refunded:
// a fully refunded order deducts P / P-C / T exactly, a partial refund
// only the refunded units' share. Refunds are attributed to the order's
// paid date (the sale is cancelled, e.g. 61 Pa. Code §33.3), never to the
// refund date, so no window goes negative and no window loses sales it
// never counted.
func nexusRefundOf(price, coupon, tax int64, units []db.ListUSNexusRefundUnitsRow) (nexusRefund, error) {
	if len(units) == 0 {
		return nexusRefund{}, nil
	}
	weights := make([]int64, len(units))
	for i, u := range units {
		weights[i] = u.Weight
	}
	alloc, err := commerce.GrossAllocations(price, weights)
	if err != nil {
		return nexusRefund{}, err
	}
	var gcum int64
	for i, u := range units {
		if u.Refunded {
			gcum += alloc[i]
		}
	}
	if gcum == 0 {
		return nexusRefund{}, nil
	}
	ledger, err := commerce.NewRefundLedger(commerce.OrderAmounts{
		Currency: "USD", Price: price, Coupon: coupon, Tax: tax,
	}, commerce.USTaxAdjuster{})
	if err != nil {
		return nexusRefund{}, err
	}
	ledger, _, err = ledger.Apply("nexus-refund", gcum)
	if err != nil {
		return nexusRefund{}, err
	}
	return nexusRefund{
		gross: ledger.Gcum, net: ledger.CashCum - ledger.TaxCum,
		tax: ledger.TaxCum, full: ledger.FullyRefunded(),
	}, nil
}

func (s *Server) salesTaxStateViews(ctx context.Context) ([]salesTaxStateView, error) {
	return salesTaxViews(ctx, s.q, time.Now().UTC(), "")
}

// A purchase uses its own transaction and only needs the requested state.
// Monitoring retains the largest gross window, including for PA.
// Sales are net of executed refunds: a fully refunded order is dropped
// (amount and transaction count), a partial refund reduces the amounts.
func salesTaxViews(ctx context.Context, q *db.Queries, now time.Time, purchaseState string) ([]salesTaxStateView, error) {
	sales, err := q.ListUSSalesForNexus(ctx)
	if err != nil {
		return nil, err
	}
	refundRows, err := q.ListUSNexusRefundUnits(ctx)
	if err != nil {
		return nil, err
	}
	refundUnits := map[string][]db.ListUSNexusRefundUnitsRow{}
	for _, u := range refundRows {
		refundUnits[u.OrderID] = append(refundUnits[u.OrderID], u)
	}
	grossRecords := make([]salestax.SaleRecord, 0, len(sales))
	netRecords := make([]salestax.SaleRecord, 0, len(sales))
	for _, row := range sales {
		if purchaseState != "" && row.DeclaredState != purchaseState && row.BillingState != purchaseState {
			continue
		}
		refund, err := nexusRefundOf(row.PriceCents, row.CouponCents, row.TaxCents, refundUnits[row.OrderID])
		if err != nil {
			return nil, fmt.Errorf("nexus refund %s: %w", row.OrderID, err)
		}
		if refund.full {
			continue
		}
		date := time.Time{}
		if row.PaidAt != nil {
			date = *row.PaidAt
		}
		grossRecords = append(grossRecords, salestax.SaleRecord{
			OrderID: row.OrderID, DeclaredState: row.DeclaredState,
			BillingState: row.BillingState, SalesCents: row.PriceCents - refund.gross,
			TaxCents: row.TaxCents - refund.tax, Date: date,
		})
		netRecords = append(netRecords, salestax.SaleRecord{
			OrderID: row.OrderID, DeclaredState: row.DeclaredState,
			BillingState: row.BillingState,
			SalesCents:   row.PriceCents - row.CouponCents - refund.net,
			TaxCents:     row.TaxCents - refund.tax, Date: date,
		})
	}
	// Aggregate per measurement window, cached by period label. Each
	// state is assessed on the window with the largest gross total so
	// calendar-year determinations and early warning both surface.
	type windowTotals struct {
		window nexusWindow
		gross  map[string]salestax.StateSales
		net    map[string]salestax.StateSales
	}
	byPeriod := map[string][]windowTotals{}
	windowsFor := func(period string) ([]windowTotals, error) {
		if cached, ok := byPeriod[period]; ok {
			return cached, nil
		}
		var totals []windowTotals
		for _, w := range nexusWindows(period, now) {
			gross, err := aggregateInWindow(grossRecords, w)
			if err != nil {
				return nil, err
			}
			net, err := aggregateInWindow(netRecords, w)
			if err != nil {
				return nil, err
			}
			totals = append(totals, windowTotals{window: w, gross: gross, net: net})
		}
		byPeriod[period] = totals
		return totals, nil
	}
	holds, err := q.ListSalesTaxStateHolds(ctx)
	if err != nil {
		return nil, err
	}
	holdByState := map[string]db.SalesTaxStateHold{}
	for _, h := range holds {
		holdByState[h.State] = h
	}
	overrides, err := q.ListSalesTaxThresholdOverrides(ctx)
	if err != nil {
		return nil, err
	}
	overrideByState := map[string]db.SalesTaxThresholdOverride{}
	for _, o := range overrides {
		overrideByState[o.State] = o
	}
	registrations, err := q.ListSalesTaxRegistrations(ctx)
	if err != nil {
		return nil, err
	}
	registered := map[string]bool{}
	for _, reg := range registrations {
		if reg.DeregisteredOn == nil && !reg.RegisteredOn.After(now) {
			registered[reg.State] = true
		}
	}
	views := []salesTaxStateView{}
	for _, rule := range salestax.AllRules() {
		if purchaseState != "" && rule.Code != purchaseState {
			continue
		}
		view := salesTaxStateView{
			State: rule.Code, Name: rule.Name,
			Classification:      string(rule.Classification),
			OpenUnderThreshold:  rule.OpenUnderThreshold,
			RegisterAtThreshold: rule.RegisterAtThreshold,
			ThresholdCents:      rule.NexusThresholdCents,
			TxThreshold:         rule.NexusTxThreshold,
			ThresholdMode:       string(rule.NexusMode),
			ThresholdSource:     "table_unconfirmed",
			HoldReasons:         []string{},
			Registered:          registered[rule.Code],
		}
		if o, ok := overrideByState[rule.Code]; ok {
			view.ThresholdCents = o.ThresholdCents
			view.TxThreshold = o.TxThreshold
			view.ThresholdMode = o.Mode
			view.ThresholdSource = "override"
		}
		view.NexusPeriod = rule.NexusPeriod
		totals, err := windowsFor(rule.NexusPeriod)
		if err != nil {
			return nil, err
		}
		for _, t := range totals {
			if purchaseState == "PA" && t.window.from.Year() != now.Year()-1 {
				continue
			}
			g := t.gross[rule.Code]
			if view.WindowLabel == "" || g.SalesCents > view.GrossSalesCents {
				view.WindowLabel = t.window.label
				view.GrossSalesCents = g.SalesCents
				view.TaxCents = g.TaxCents
				view.TxCount = g.TxCount
				view.NetSalesCents = t.net[rule.Code].SalesCents
			}
		}
		view.RatioBps, view.AlertLevel, view.Exceeded = assessNexusLevel(
			view.ThresholdCents, view.TxThreshold, view.ThresholdMode,
			view.GrossSalesCents, view.TxCount)
		if purchaseState == "PA" {
			// PA uses a strict amount threshold, effective the following April.
			view.Exceeded = now.Month() >= time.April && view.GrossSalesCents > view.ThresholdCents
		}
		if h, ok := holdByState[rule.Code]; ok && h.Active {
			view.HoldActive = true
			view.HoldReasons = h.Reasons
		}
		views = append(views, view)
	}
	sort.Slice(views, func(i, j int) bool { return views[i].State < views[j].State })
	return views, nil
}

func salesTaxRegistrationDomain(row db.SalesTaxRegistration) salestax.Registration {
	reg := salestax.Registration{
		State: row.State, RegisteredOn: row.RegisteredOn,
		Frequency:             salestax.FilingFrequency(row.Frequency),
		DueDaysAfterPeriodEnd: int(row.DueDaysAfterPeriodEnd),
		TrailingNexusMonths:   int(row.TrailingNexusMonths),
		EINRequired:           row.EinRequired,
	}
	if row.DeregisteredOn != nil {
		reg.DeregisteredOn = *row.DeregisteredOn
	}
	return reg
}

type filingObligationView struct {
	State       string `json:"state"`
	Kind        string `json:"kind"`
	PeriodStart string `json:"period_start"`
	PeriodEnd   string `json:"period_end"`
	DueDate     string `json:"due_date"`
}

func (s *Server) salesTaxFilingObligations(ctx context.Context,
	now time.Time) ([]filingObligationView, []salestax.FilingObligation, error) {
	rows, err := s.q.ListSalesTaxRegistrations(ctx)
	if err != nil {
		return nil, nil, err
	}
	views := []filingObligationView{}
	var obligations []salestax.FilingObligation
	for _, row := range rows {
		calendar, err := salestax.FilingCalendar(salesTaxRegistrationDomain(row),
			now.AddDate(0, -1, 0), now.AddDate(1, 0, 0))
		if err != nil {
			return nil, nil, err
		}
		for _, obligation := range calendar {
			obligations = append(obligations, obligation)
			views = append(views, filingObligationView{
				State: obligation.State, Kind: string(obligation.Kind),
				PeriodStart: obligation.PeriodStart.Format("2006-01-02"),
				PeriodEnd:   obligation.PeriodEnd.Format("2006-01-02"),
				DueDate:     obligation.DueDate.Format("2006-01-02"),
			})
		}
	}
	return views, obligations, nil
}

func (s *Server) adminSalesTaxOverview(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	views, err := s.salesTaxStateViews(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	alerts, err := s.q.ListSalesTaxNexusAlerts(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	registrations, err := s.q.ListSalesTaxRegistrations(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	liability, err := s.q.ListSalesTaxLiabilityEntries(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	filings, _, err := s.salesTaxFilingObligations(r.Context(), time.Now().UTC())
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{
		"states": views, "alerts": alerts, "registrations": registrations,
		"liability_entries": liability, "filing_obligations": filings,
		"sales_source": "paid_usd_checkouts_declared_and_billing_state",
	})
}

func validSalesTaxState(state string) bool {
	_, ok := salestax.Rule(state)
	return ok
}

func (s *Server) adminPutSalesTaxRegistration(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	state := strings.ToUpper(chi.URLParam(r, "state"))
	var req struct {
		RegisteredOn          string  `json:"registered_on"`
		Frequency             string  `json:"frequency"`
		DueDaysAfterPeriodEnd int32   `json:"due_days_after_period_end"`
		TrailingNexusMonths   int32   `json:"trailing_nexus_months"`
		DeregisteredOn        *string `json:"deregistered_on"`
		EINRequired           bool    `json:"ein_required"`
		Note                  string  `json:"note"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil ||
		!validSalesTaxState(state) {
		Error(w, http.StatusUnprocessableEntity, "validation_error", "入力が正しくありません")
		return
	}
	registeredOn, err := time.Parse("2006-01-02", req.RegisteredOn)
	if err != nil {
		Error(w, http.StatusUnprocessableEntity, "validation_error", "登録日が正しくありません")
		return
	}
	var deregisteredOn *time.Time
	if req.DeregisteredOn != nil && *req.DeregisteredOn != "" {
		parsed, err := time.Parse("2006-01-02", *req.DeregisteredOn)
		if err != nil || parsed.Before(registeredOn) {
			Error(w, http.StatusUnprocessableEntity, "validation_error", "抹消日が正しくありません")
			return
		}
		deregisteredOn = &parsed
	}
	// Validate through the domain calendar before persisting.
	if _, err := salestax.FilingCalendar(salestax.Registration{
		State: state, RegisteredOn: registeredOn,
		Frequency: salestax.FilingFrequency(req.Frequency),
	}, registeredOn, registeredOn.AddDate(1, 0, 0)); err != nil {
		Error(w, http.StatusUnprocessableEntity, "validation_error", "申告頻度が正しくありません")
		return
	}
	var row db.SalesTaxRegistration
	err = s.tx(r.Context(), func(q *db.Queries) error {
		var err error
		row, err = q.UpsertSalesTaxRegistration(r.Context(), db.UpsertSalesTaxRegistrationParams{
			State: state, RegisteredOn: registeredOn, Frequency: req.Frequency,
			DueDaysAfterPeriodEnd: req.DueDaysAfterPeriodEnd,
			TrailingNexusMonths:   req.TrailingNexusMonths,
			DeregisteredOn:        deregisteredOn, EinRequired: req.EINRequired,
			Note: req.Note, UpdatedBy: &admin.ID,
		})
		if err != nil {
			return err
		}
		return recordAdminActionKey(r.Context(), q, r, admin.ID,
			"sales_tax.registration.update", "sales_tax_state", state, nil,
			map[string]any{"frequency": req.Frequency, "registered_on": req.RegisteredOn})
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, row)
}

var salesTaxHoldReasons = map[string]bool{
	"sales_tax_undetermined": true, "health_data": true,
	"threshold_exceeded": true, "operator_hold": true,
}

func (s *Server) adminPutSalesTaxHold(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	state := strings.ToUpper(chi.URLParam(r, "state"))
	var req struct {
		Reasons []string `json:"reasons"`
		Active  bool     `json:"active"`
		Note    string   `json:"note"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil ||
		!validSalesTaxState(state) || len(req.Reasons) == 0 {
		Error(w, http.StatusUnprocessableEntity, "validation_error", "入力が正しくありません")
		return
	}
	for _, reason := range req.Reasons {
		if !salesTaxHoldReasons[reason] {
			Error(w, http.StatusUnprocessableEntity, "validation_error", "停止理由が正しくありません")
			return
		}
	}
	var row db.SalesTaxStateHold
	err := s.tx(r.Context(), func(q *db.Queries) error {
		var err error
		row, err = q.UpsertSalesTaxStateHold(r.Context(), db.UpsertSalesTaxStateHoldParams{
			State: state, Reasons: req.Reasons, Active: req.Active,
			Note: req.Note, UpdatedBy: &admin.ID,
		})
		if err != nil {
			return err
		}
		return recordAdminActionKey(r.Context(), q, r, admin.ID,
			"sales_tax.hold.update", "sales_tax_state", state, nil,
			map[string]any{"active": req.Active, "reasons": req.Reasons})
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, row)
}

func (s *Server) adminPutSalesTaxThreshold(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	state := strings.ToUpper(chi.URLParam(r, "state"))
	var req struct {
		ThresholdCents int64  `json:"threshold_cents"`
		TxThreshold    int64  `json:"tx_threshold"`
		Mode           string `json:"mode"`
		SourceNote     string `json:"source_note"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil ||
		!validSalesTaxState(state) || req.ThresholdCents <= 0 || req.TxThreshold < 0 {
		Error(w, http.StatusUnprocessableEntity, "validation_error", "入力が正しくありません")
		return
	}
	switch req.Mode {
	case "amount_only", "amount_or_tx", "amount_and_tx":
	default:
		Error(w, http.StatusUnprocessableEntity, "validation_error", "閾値モードが正しくありません")
		return
	}
	var row db.SalesTaxThresholdOverride
	err := s.tx(r.Context(), func(q *db.Queries) error {
		var err error
		row, err = q.UpsertSalesTaxThresholdOverride(r.Context(), db.UpsertSalesTaxThresholdOverrideParams{
			State: state, ThresholdCents: req.ThresholdCents,
			TxThreshold: req.TxThreshold, Mode: req.Mode,
			SourceNote: req.SourceNote, UpdatedBy: &admin.ID,
		})
		if err != nil {
			return err
		}
		return recordAdminActionKey(r.Context(), q, r, admin.ID,
			"sales_tax.threshold.update", "sales_tax_state", state, nil,
			map[string]any{"threshold_cents": req.ThresholdCents, "mode": req.Mode})
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, row)
}

func (s *Server) notifyAdminsTaxOps(ctx context.Context, title, tag string) {
	ids, err := s.q.ListAdminProfileIDs(ctx)
	if err != nil {
		return
	}
	for _, id := range ids {
		s.notify(ctx, id, notifyImportant, push.Message{
			Title: title, URL: "/admin/sales-tax", Tag: tag,
		}, 7*24*time.Hour)
	}
}

// runSalesTaxNexusCheck aggregates state sales per measurement window,
// records and notifies new 50%/80%/exceeded transitions once per state
// and level (a rolling-12 window does not re-notify the same level
// monthly; see nexusAlertPeriodKey), and records filing-deadline
// notifications
// (due within 30 days) in the shared dedupe table. It runs from the
// admin endpoint and from the monthly reminder job (Cloud Scheduler,
// 1st of each month), so a previous-calendar-year determination such
// as PA's is confirmed every January without manual work. The audit
// callback, when set, records the admin action inside the same tx.
func (s *Server) runSalesTaxNexusCheck(ctx context.Context,
	audit func(q *db.Queries, newAlerts int, deadlineNotices int) error,
) ([]salesTaxStateView, []nexusAlertCandidate, int, error) {
	views, err := s.salesTaxStateViews(ctx)
	if err != nil {
		return nil, nil, 0, err
	}
	existing, err := s.q.ListSalesTaxNexusAlerts(ctx)
	if err != nil {
		return nil, nil, 0, err
	}
	previous := map[string]string{}
	for _, alert := range existing {
		key := alert.State + "|" + alert.PeriodKey
		if nexusAlertRank(alert.Level) > nexusAlertRank(previous[key]) {
			previous[key] = alert.Level
		}
	}
	var current []nexusAlertCandidate
	for _, view := range views {
		current = append(current, nexusAlertCandidate{
			State: view.State, Level: view.AlertLevel,
			PeriodKey: nexusAlertPeriodKey(view.WindowLabel),
			RatioBps:  view.RatioBps, SalesCents: view.GrossSalesCents,
			TxCount: view.TxCount,
		})
	}
	newAlerts := newNexusAlertCandidates(previous, current)
	now := time.Now().UTC()
	_, obligations, err := s.salesTaxFilingObligations(ctx, now)
	if err != nil {
		return nil, nil, 0, err
	}
	type deadlineNotice struct{ key, title string }
	var notices []deadlineNotice
	err = s.tx(ctx, func(q *db.Queries) error {
		for _, alert := range newAlerts {
			if _, err := q.InsertSalesTaxNexusAlert(ctx, db.InsertSalesTaxNexusAlertParams{
				State: alert.State, Level: alert.Level, PeriodKey: alert.PeriodKey,
				RatioBps: alert.RatioBps, SalesCents: alert.SalesCents,
				TxCount: alert.TxCount,
			}); err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		for _, obligation := range obligations {
			if obligation.DueDate.After(now.AddDate(0, 0, 30)) {
				continue
			}
			key := fmt.Sprintf("sales_tax_filing:%s:%s:%s", obligation.State,
				obligation.PeriodEnd.Format("2006-01-02"),
				obligation.DueDate.Format("2006-01-02"))
			if _, err := q.InsertTaxDeadlineNotification(ctx, db.InsertTaxDeadlineNotificationParams{
				NotificationKey: key, Kind: "sales_tax_filing",
				DueDate: obligation.DueDate,
			}); err == nil {
				notices = append(notices, deadlineNotice{key,
					fmt.Sprintf("sales tax申告期限 %s %s", obligation.State,
						obligation.DueDate.Format("2006-01-02"))})
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		if audit != nil {
			return audit(q, len(newAlerts), len(notices))
		}
		return nil
	})
	if err != nil {
		return nil, nil, 0, err
	}
	for _, alert := range newAlerts {
		title := fmt.Sprintf("nexus閾値 %s %s（%d.%02d%%）", alert.State, alert.Level,
			alert.RatioBps/100, alert.RatioBps%100)
		if alert.Level == string(salestax.Alert80) {
			title += " 登録着手の判断材料を確認"
		}
		s.notifyAdminsTaxOps(ctx, title,
			"sales-tax-nexus-"+alert.State+"-"+alert.PeriodKey+"-"+alert.Level)
	}
	for _, notice := range notices {
		s.notifyAdminsTaxOps(ctx, notice.title, notice.key)
	}
	return views, newAlerts, len(notices), nil
}

func (s *Server) adminSalesTaxNexusCheck(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	views, newAlerts, deadlineNotices, err := s.runSalesTaxNexusCheck(r.Context(),
		func(q *db.Queries, newAlerts int, deadlineNotices int) error {
			return recordAdminActionKey(r.Context(), q, r, admin.ID,
				"sales_tax.nexus_check", "sales_tax", "nexus", nil,
				map[string]any{"new_alerts": newAlerts, "deadline_notices": deadlineNotices})
		})
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{
		"new_alerts": newAlerts, "deadline_notices": deadlineNotices, "states": views,
	})
}

// adminSalesTaxLiability records collected/remitted/adjustment amounts.
// Recording a remittance is bookkeeping only; the real payment to a
// state is operator work outside this endpoint (B1).
func (s *Server) adminSalesTaxLiability(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	var req struct {
		State          string `json:"state"`
		Kind           string `json:"kind"`
		AmountCents    int64  `json:"amount_cents"`
		Reference      string `json:"reference"`
		IdempotencyKey string `json:"idempotency_key"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "読めませんでした")
		return
	}
	req.State = strings.ToUpper(strings.TrimSpace(req.State))
	if !validSalesTaxState(req.State) || req.AmountCents == 0 ||
		strings.TrimSpace(req.IdempotencyKey) == "" {
		Error(w, http.StatusUnprocessableEntity, "validation_error", "入力が正しくありません")
		return
	}
	switch req.Kind {
	case "collected", "remitted":
		if req.AmountCents < 0 {
			Error(w, http.StatusUnprocessableEntity, "validation_error", "金額が正しくありません")
			return
		}
	case "adjustment":
	default:
		Error(w, http.StatusUnprocessableEntity, "validation_error", "種別が正しくありません")
		return
	}
	if req.Kind == "remitted" && strings.TrimSpace(req.Reference) == "" {
		Error(w, http.StatusUnprocessableEntity, "validation_error", "納付記録には参照情報が必要です")
		return
	}
	var row db.SalesTaxLiabilityEntry
	duplicate := false
	err := s.tx(r.Context(), func(q *db.Queries) error {
		// 残高チェックと記録を同じ州で直列化する。ロックなしだと同時の
		// 納付がどちらも同じ残高を見て、超過納付が両方記録され得る。
		if err := q.LockSalesTaxLiability(r.Context(), req.State); err != nil {
			return err
		}
		if req.Kind == "remitted" {
			balance, err := q.SalesTaxLiabilityBalance(r.Context(), req.State)
			if err != nil {
				return err
			}
			if req.AmountCents > balance {
				return errors.New("liability underflow")
			}
		}
		var err error
		row, err = q.InsertSalesTaxLiabilityEntry(r.Context(), db.InsertSalesTaxLiabilityEntryParams{
			State: req.State, Kind: req.Kind, AmountCents: req.AmountCents,
			Reference: req.Reference, IdempotencyKey: req.IdempotencyKey,
			CreatedBy: &admin.ID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			duplicate = true
			return nil
		}
		if err != nil {
			return err
		}
		return recordAdminActionKey(r.Context(), q, r, admin.ID,
			"sales_tax.liability.record", "sales_tax_state", req.State, nil,
			map[string]any{"kind": req.Kind, "amount_cents": req.AmountCents})
	})
	if err != nil && strings.Contains(err.Error(), "liability underflow") {
		Error(w, http.StatusUnprocessableEntity, "liability_underflow", "徴収済み残高を超える納付は記録できません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"entry": row, "duplicate": duplicate})
}
