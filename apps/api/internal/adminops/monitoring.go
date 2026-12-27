// Package adminops holds the domain rules for CM-11: admin search, detail,
// and export under role-based access control, the Tier 1 sales stop and its
// delegated authority, the operator-only resume (ON) operation with its
// checklist audit record, and the operational monitoring metrics including
// the 14-day approved-refund execution warning.
//
// Persistence, HTTP handlers, and screens are adapters around these rules.
// The existing admin authorization (requireAdmin) and the append-only
// admin_actions audit table (migration 000216) remain the system of record;
// this package decides who may do what, what a stop does and does not
// block, and what must be recorded. No secret or personal data is ever part
// of an export row: export columns are an allowlist.
package adminops

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Role is who is acting on the admin surface. The operator is the only
// full administrator. A delegate (代行担当) holds stop authority for
// emergencies but cannot resume sales or export records. Coaches, users,
// and the system itself have no admin access.
type Role string

const (
	RoleOperator Role = "operator"
	RoleDelegate Role = "delegate"
	RoleCoach    Role = "coach"
	RoleUser     Role = "user"
	RoleSystem   Role = "system"
)

// Action is one admin operation guarded by the permission matrix.
type Action string

const (
	ActionSearch      Action = "search"
	ActionDetail      Action = "detail"
	ActionExport      Action = "export"
	ActionViewMetrics Action = "view_metrics"
	ActionViewAudit   Action = "view_audit"
	ActionStopSales   Action = "stop_sales"   // Tier 1 stop
	ActionResumeSales Action = "resume_sales" // ON operation
)

var ErrForbidden = errors.New("adminops: forbidden")

// Can reports whether role may perform action. The matrix is fail-closed:
// unknown roles and unknown actions are denied.
//
//   - operator: everything.
//   - delegate: search, detail, metrics, and the Tier 1 stop. Resuming
//     sales (ON), exporting records, and reading the audit log stay with
//     the operator.
//   - coach / user / system: nothing.
func Can(role Role, action Action) bool {
	switch role {
	case RoleOperator:
		switch action {
		case ActionSearch, ActionDetail, ActionExport, ActionViewMetrics,
			ActionViewAudit, ActionStopSales, ActionResumeSales:
			return true
		}
	case RoleDelegate:
		switch action {
		case ActionSearch, ActionDetail, ActionViewMetrics, ActionStopSales:
			return true
		}
	}
	return false
}

// Authorize returns ErrForbidden unless Can allows the pair.
func Authorize(role Role, action Action) error {
	if !Can(role, action) {
		return fmt.Errorf("%w: %s may not %s", ErrForbidden, role, action)
	}
	return nil
}

// Record is one order record as the admin surface sees it. Sensitive holds
// fields that must never leave through search results, detail views, or
// exports (email, address, payment identifiers, health text); the package
// strips them from every view it returns.
type Record struct {
	ID        string
	CoachID   string
	Country   string // declared residence country, e.g. "US", "JP"
	State     string // declared US state, empty outside the US
	Product   string // "standard" or "premium"
	Status    string
	Currency  string
	Amount    int64 // charged amount A in minor units
	CreatedAt time.Time
	Sensitive map[string]string
}

// Public returns the record with Sensitive removed. Search, detail, and
// export only ever hand out public records.
func (r Record) Public() Record {
	r.Sensitive = nil
	return r
}

// Query filters admin search. Empty fields match everything.
type Query struct {
	Text    string // case-insensitive substring over ID, coach, country, state, product, status
	Country string
	Status  string
	CoachID string
	Limit   int // 0 means the default; capped at MaxSearchLimit
	Offset  int
}

const (
	DefaultSearchLimit = 50
	MaxSearchLimit     = 200
)

// Search returns public records matching q, newest first, within the
// caller's permission. Unauthorized callers get ErrForbidden and no data.
func Search(role Role, records []Record, q Query) ([]Record, error) {
	if err := Authorize(role, ActionSearch); err != nil {
		return nil, err
	}
	limit := q.Limit
	if limit <= 0 {
		limit = DefaultSearchLimit
	}
	if limit > MaxSearchLimit {
		limit = MaxSearchLimit
	}
	offset := q.Offset
	if offset < 0 {
		offset = 0
	}
	text := strings.ToLower(strings.TrimSpace(q.Text))
	var matched []Record
	for _, r := range records {
		if q.Country != "" && r.Country != q.Country {
			continue
		}
		if q.Status != "" && r.Status != q.Status {
			continue
		}
		if q.CoachID != "" && r.CoachID != q.CoachID {
			continue
		}
		if text != "" {
			hay := strings.ToLower(strings.Join(
				[]string{r.ID, r.CoachID, r.Country, r.State, r.Product, r.Status}, " "))
			if !strings.Contains(hay, text) {
				continue
			}
		}
		matched = append(matched, r.Public())
	}
	sort.Slice(matched, func(i, j int) bool {
		if !matched[i].CreatedAt.Equal(matched[j].CreatedAt) {
			return matched[i].CreatedAt.After(matched[j].CreatedAt)
		}
		return matched[i].ID < matched[j].ID
	})
	if offset >= len(matched) {
		return nil, nil
	}
	matched = matched[offset:]
	if len(matched) > limit {
		matched = matched[:limit]
	}
	return matched, nil
}

var ErrNotFound = errors.New("adminops: record not found")

// Detail returns one public record by ID within the caller's permission.
func Detail(role Role, records []Record, id string) (Record, error) {
	if err := Authorize(role, ActionDetail); err != nil {
		return Record{}, err
	}
	for _, r := range records {
		if r.ID == id {
			return r.Public(), nil
		}
	}
	return Record{}, ErrNotFound
}

// ExportColumns is the export allowlist, in order. Nothing outside this
// list can appear in an export, whatever a record carries.
var ExportColumns = []string{
	"id", "coach_id", "country", "state", "product", "status",
	"currency", "amount", "created_at",
}

// Export renders records as CSV for the operator only. Cells are escaped
// per RFC 4180 and neutralized against spreadsheet formula injection.
func Export(role Role, records []Record) (string, error) {
	if err := Authorize(role, ActionExport); err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString(strings.Join(ExportColumns, ","))
	b.WriteString("\r\n")
	for _, r := range records {
		cells := []string{
			r.ID, r.CoachID, r.Country, r.State, r.Product, r.Status,
			r.Currency, fmt.Sprintf("%d", r.Amount),
			r.CreatedAt.UTC().Format(time.RFC3339),
		}
		for i, c := range cells {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(csvCell(c))
		}
		b.WriteString("\r\n")
	}
	return b.String(), nil
}

func csvCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		s = "'" + s
	}
	if strings.ContainsAny(s, ",\"\r\n") {
		return "\"" + strings.ReplaceAll(s, "\"", "\"\"") + "\""
	}
	return s
}

// AuditEntry is one append-only audit record. Checklist carries the
// confirmed item keys for operations that require a checklist (the ON
// operation); it is empty otherwise.
type AuditEntry struct {
	At        time.Time
	ActorID   string
	Role      Role
	Action    Action
	Target    string
	Reason    string
	Checklist []string
}

// AuditLog is append-only by construction: it exposes Record and Entries
// (a copy) and no update or delete. The adapter persists entries into the
// existing admin_actions table.
type AuditLog struct {
	entries []AuditEntry
}

var ErrInvalidAudit = errors.New("adminops: invalid audit entry")

// Record validates and appends one entry. The checklist is copied so later
// mutation by the caller cannot rewrite history.
func (l *AuditLog) Record(e AuditEntry) error {
	if e.At.IsZero() || strings.TrimSpace(e.ActorID) == "" || e.Action == "" {
		return ErrInvalidAudit
	}
	e.Checklist = append([]string(nil), e.Checklist...)
	l.entries = append(l.entries, e)
	return nil
}

// Entries returns a copy of the log in record order. Reading the log is
// itself permission-guarded at the adapter via ActionViewAudit.
func (l *AuditLog) Entries() []AuditEntry {
	out := make([]AuditEntry, len(l.entries))
	for i, e := range l.entries {
		e.Checklist = append([]string(nil), e.Checklist...)
		out[i] = e
	}
	return out
}

// SalesGate is the Tier 1 stop state. Stopping blocks new sales only:
// existing fulfillment and refunds always continue, so a stop can never
// strand a paid order or an approved refund.
type SalesGate struct {
	Stopped   bool
	StoppedBy string
	StopRole  Role
	Reason    string
	StoppedAt time.Time
}

// CanStartNewSale is the only thing a Tier 1 stop blocks.
func (g SalesGate) CanStartNewSale() bool { return !g.Stopped }

// CanFulfillExisting is never blocked by a stop.
func (g SalesGate) CanFulfillExisting() bool { return true }

// CanRefund is never blocked by a stop.
func (g SalesGate) CanRefund() bool { return true }

var (
	ErrReasonRequired = errors.New("adminops: stop reason required")
	ErrNotStopped     = errors.New("adminops: sales are not stopped")
	ErrChecklist      = errors.New("adminops: resume checklist incomplete")
)

// Stop engages the Tier 1 stop. The operator and the delegate may stop;
// a reason is mandatory so the audit record explains itself. Stopping an
// already stopped gate keeps the original stop record.
func (g *SalesGate) Stop(role Role, actorID, reason string, at time.Time, log *AuditLog) error {
	if err := Authorize(role, ActionStopSales); err != nil {
		return err
	}
	if strings.TrimSpace(reason) == "" {
		return ErrReasonRequired
	}
	if g.Stopped {
		return nil
	}
	*g = SalesGate{Stopped: true, StoppedBy: actorID, StopRole: role, Reason: reason, StoppedAt: at}
	if log != nil {
		return log.Record(AuditEntry{
			At: at, ActorID: actorID, Role: role,
			Action: ActionStopSales, Target: "sales", Reason: reason,
		})
	}
	return nil
}

// ResumeChecklist is the fixed confirmation list for the ON operation.
// Every item must be confirmed before sales resume; the confirmation is
// written to the audit log with the operation.
var ResumeChecklist = []string{
	"cause_resolved",       // the reason for the stop is resolved
	"refunds_reviewed",     // approved refunds and execution backlog reviewed
	"fulfillment_reviewed", // existing orders' fulfillment state reviewed
	"coaches_notified",     // affected coaches notified of the resume
	"monitoring_checked",   // monitoring metrics show no active warning left unaddressed
}

// Resume is the ON operation: operator only, checklist fully confirmed,
// and the confirmation recorded in the audit log. A delegate who stopped
// sales cannot resume them.
func (g *SalesGate) Resume(role Role, actorID string, confirmed []string, at time.Time, log *AuditLog) error {
	if err := Authorize(role, ActionResumeSales); err != nil {
		return err
	}
	if !g.Stopped {
		return ErrNotStopped
	}
	done := make(map[string]bool, len(confirmed))
	for _, c := range confirmed {
		done[c] = true
	}
	var missing []string
	for _, item := range ResumeChecklist {
		if !done[item] {
			missing = append(missing, item)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("%w: missing %s", ErrChecklist, strings.Join(missing, ","))
	}
	reason := g.Reason
	*g = SalesGate{}
	if log != nil {
		return log.Record(AuditEntry{
			At: at, ActorID: actorID, Role: role,
			Action: ActionResumeSales, Target: "sales",
			Reason:    "resumed after stop: " + reason,
			Checklist: append([]string(nil), ResumeChecklist...),
		})
	}
	return nil
}

// RefundWait is one refund obligation awaiting execution.
type RefundWait struct {
	Source     string
	OrderID    string
	ApprovedAt time.Time
	ExecutedAt time.Time // zero while execution is pending
}

// RefundExecutionWarnAfter is the approved-refund execution backlog
// warning threshold: an approved refund still unexecuted 14 days after
// approval raises a warning.
const RefundExecutionWarnAfter = 14 * 24 * time.Hour

// Warning is one monitoring warning.
type Warning struct {
	Source  string
	Kind    string
	Target  string
	Age     time.Duration
	Message string
}

// Metrics is the operational monitoring snapshot the admin surface shows.
type Metrics struct {
	OpenOrders           int
	PendingRefunds       int
	OldestRefundWait     time.Duration
	SupportAwaitingReply int
	Warnings             []Warning
}

// Snapshot は起点不明も即警告する。未返信は営業日で判定せず全件を数える。
func Snapshot(now time.Time, openOrders, supportAwaitingReply int, refunds []RefundWait) Metrics {
	m := Metrics{OpenOrders: openOrders, SupportAwaitingReply: supportAwaitingReply}
	for _, r := range refunds {
		if !r.ExecutedAt.IsZero() {
			continue
		}
		age := now.Sub(r.ApprovedAt)
		if r.ApprovedAt.IsZero() {
			age = -24 * time.Hour
		} else if age < 0 {
			age = 0
		}
		m.PendingRefunds++
		if age > m.OldestRefundWait {
			m.OldestRefundWait = age
		}
		if age >= RefundExecutionWarnAfter || r.ApprovedAt.IsZero() {
			detail := fmt.Sprintf("%d日間滞留", int(age.Hours()/24))
			if r.Source == "release" {
				detail = fmt.Sprintf("支払いから%d日未解放", int(age.Hours()/24))
			}
			if r.ApprovedAt.IsZero() {
				detail = "起点不明"
			}

			m.Warnings = append(m.Warnings, Warning{
				Kind:   "refund_execution_backlog",
				Target: r.OrderID,
				Age:    age,
				Source: r.Source, Message: fmt.Sprintf("%s %s：%s", RefundLabel(r.Source), r.OrderID, detail),
			})
		}
	}
	sort.Slice(m.Warnings, func(i, j int) bool {
		if m.Warnings[i].Age != m.Warnings[j].Age {
			return m.Warnings[i].Age > m.Warnings[j].Age
		}
		return m.Warnings[i].Target < m.Warnings[j].Target
	})
	return m
}

func RefundLabel(source string) string {
	return map[string]string{"us": "米国単位", "review": "円建て添削", "release": "添削支払い", "consultation": "追加質問", "support": "大会サポート・対面", "plan": "未開始・重複・無応答の支払い"}[source]
}
