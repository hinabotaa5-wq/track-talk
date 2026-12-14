package accounting

import (
	"encoding/csv"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

// StatementLine は Stripe 明細1行（手動取込）。金額は最小単位の絶対値。
type StatementLine struct {
	ObjectID    string `json:"object_id"`
	Kind        string `json:"kind"` // payment | refund | stripe_fee | chargeback | payout
	Currency    string `json:"currency"`
	AmountMinor int64  `json:"amount_minor"`
}

// DiffCategory は照合差異の分類（月次締め手順書の処理区分と対応）。
type DiffCategory string

const (
	DiffMissingInLedger    DiffCategory = "missing_in_ledger"    // 記録漏れ
	DiffMissingInStatement DiffCategory = "missing_in_statement" // 明細に無い台帳行
	DiffAmountMismatch     DiffCategory = "amount_mismatch"      // 金額不一致
	DiffCurrencyMismatch   DiffCategory = "currency_mismatch"    // 通貨不一致
	DiffTiming             DiffCategory = "timing_difference"    // 時期ずれ（期間外に記録あり）
)

// Diff は差異1件。個人情報は含めない（Stripe オブジェクトIDのみ）。
type Diff struct {
	Category       DiffCategory `json:"category"`
	ObjectID       string       `json:"object_id"`
	Kind           string       `json:"kind"`
	Currency       string       `json:"currency,omitempty"`
	StatementMinor int64        `json:"statement_minor,omitempty"`
	LedgerMinor    int64        `json:"ledger_minor,omitempty"`
}

// ReconcileResult は照合結果。
type ReconcileResult struct {
	LineCount    int            `json:"line_count"`
	MatchedCount int            `json:"matched_count"`
	Diffs        []Diff         `json:"diffs"`
	ByCategory   map[string]int `json:"by_category"`
}

var statementKinds = map[string]bool{
	"payment": true, "refund": true, "stripe_fee": true,
	"chargeback": true, "payout": true,
}

// Reconcile は期間内の台帳イベント（Stripe オブジェクトIDを持つもの）と
// 明細を突き合わせる。allEvents は期間外も含む全台帳イベントで、
// 時期ずれ（期間外に同IDの記録がある）の判定に使う。
func Reconcile(period Period, allEvents []Event, lines []StatementLine) (ReconcileResult, error) {
	type key struct{ id, kind string }
	inPeriod := map[key]Event{}
	outside := map[key]bool{}
	for _, e := range allEvents {
		if e.StripeObjectID == "" || !statementKinds[e.Kind] || e.IsTest {
			continue
		}
		k := key{e.StripeObjectID, e.Kind}
		if period.contains(e.OccurredAt) {
			inPeriod[k] = e
		} else {
			outside[k] = true
		}
	}
	res := ReconcileResult{LineCount: len(lines), ByCategory: map[string]int{}}
	seen := map[key]bool{}
	add := func(d Diff) {
		res.Diffs = append(res.Diffs, d)
		res.ByCategory[string(d.Category)]++
	}
	for _, l := range lines {
		if l.ObjectID == "" || !statementKinds[l.Kind] || l.AmountMinor < 0 ||
			(l.Currency != "JPY" && l.Currency != "USD" && l.Currency != "GBP") {
			return ReconcileResult{}, fmt.Errorf("accounting: invalid statement line %+v", l)
		}
		k := key{l.ObjectID, l.Kind}
		if seen[k] {
			return ReconcileResult{}, fmt.Errorf("accounting: duplicate statement line %s/%s", l.ObjectID, l.Kind)
		}
		seen[k] = true
		e, ok := inPeriod[k]
		if !ok {
			if outside[k] {
				add(Diff{Category: DiffTiming, ObjectID: l.ObjectID, Kind: l.Kind,
					Currency: l.Currency, StatementMinor: l.AmountMinor})
			} else {
				add(Diff{Category: DiffMissingInLedger, ObjectID: l.ObjectID, Kind: l.Kind,
					Currency: l.Currency, StatementMinor: l.AmountMinor})
			}
			continue
		}
		switch {
		case e.Currency != l.Currency:
			add(Diff{Category: DiffCurrencyMismatch, ObjectID: l.ObjectID, Kind: l.Kind,
				Currency: l.Currency, StatementMinor: l.AmountMinor, LedgerMinor: e.AmountMinor})
		case e.AmountMinor != l.AmountMinor:
			add(Diff{Category: DiffAmountMismatch, ObjectID: l.ObjectID, Kind: l.Kind,
				Currency: l.Currency, StatementMinor: l.AmountMinor, LedgerMinor: e.AmountMinor})
		default:
			res.MatchedCount++
		}
	}
	for k, e := range inPeriod {
		if !seen[k] {
			add(Diff{Category: DiffMissingInStatement, ObjectID: k.id, Kind: k.kind,
				Currency: e.Currency, LedgerMinor: e.AmountMinor})
		}
	}
	sort.Slice(res.Diffs, func(i, j int) bool {
		if res.Diffs[i].Category != res.Diffs[j].Category {
			return res.Diffs[i].Category < res.Diffs[j].Category
		}
		if res.Diffs[i].ObjectID != res.Diffs[j].ObjectID {
			return res.Diffs[i].ObjectID < res.Diffs[j].ObjectID
		}
		return res.Diffs[i].Kind < res.Diffs[j].Kind
	})
	if res.Diffs == nil {
		res.Diffs = []Diff{}
	}
	return res, nil
}

// ParseStatementCSV は手動取込 CSV（object_id,kind,currency,amount_minor）
// を読む。個人情報の列は受け付けない（4列固定）。
func ParseStatementCSV(r io.Reader) ([]StatementLine, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = 4
	cr.TrimLeadingSpace = true
	rows, err := cr.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("accounting: read statement csv: %w", err)
	}
	var out []StatementLine
	for i, row := range rows {
		if i == 0 && strings.EqualFold(strings.TrimSpace(row[0]), "object_id") {
			continue
		}
		amount, err := strconv.ParseInt(strings.TrimSpace(row[3]), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("accounting: line %d: amount_minor must be an integer", i+1)
		}
		out = append(out, StatementLine{
			ObjectID:    strings.TrimSpace(row[0]),
			Kind:        strings.TrimSpace(row[1]),
			Currency:    strings.ToUpper(strings.TrimSpace(row[2])),
			AmountMinor: amount,
		})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("accounting: statement csv has no rows")
	}
	return out, nil
}

// EvidenceInput は注文単位の非居住者証拠の有無（§7.2）。収集経路は
// A1/A2/A8 の所有で、ここは欠落検出のみ。参照先が未実装の項目は
// Undetermined に入れ、欠落と混同しない。
type EvidenceInput struct {
	OrderID       string
	Country       string
	DeclaredState string
	BillingState  string
	HasPaymentID  bool
	HasConsentLog bool // consent_logs に注文IDつき記録がある（規約版を含む）
	HasScreening  bool // fraud_screening_results に記録がある
	IsTest        bool
}

// EvidenceGap は欠落注文1件。個人情報は含めない（注文IDと項目名のみ）。
type EvidenceGap struct {
	OrderID      string   `json:"order_id"`
	Missing      []string `json:"missing"`
	Undetermined []string `json:"undetermined"`
}

// UndeterminedEvidenceItems は参照先が未実装で判定できない証拠項目。
// 氏名・米国住所・カード発行国・購入時IP履歴は注文記録に参照が無く、
// 収集・参照形の確定は後続の所有（PR本文に明記）。
var UndeterminedEvidenceItems = []string{
	"name", "us_address", "card_country", "purchase_ip_history",
}

// EvidenceGaps は米国注文の証拠欠落を検出する。JP 等の非米国注文と
// テスト注文は対象外（誤検出しない）。
func EvidenceGaps(inputs []EvidenceInput) []EvidenceGap {
	var out []EvidenceGap
	for _, in := range inputs {
		if in.Country != "US" || in.IsTest {
			continue
		}
		var missing []string
		if in.DeclaredState == "" {
			missing = append(missing, "declared_state")
		}
		if in.BillingState == "" {
			missing = append(missing, "billing_state")
		}
		if !in.HasPaymentID {
			missing = append(missing, "payment_id")
		}
		if !in.HasConsentLog {
			missing = append(missing, "consent_log")
		}
		if !in.HasScreening {
			missing = append(missing, "screening")
		}
		if len(missing) == 0 {
			continue
		}
		out = append(out, EvidenceGap{
			OrderID:      in.OrderID,
			Missing:      missing,
			Undetermined: UndeterminedEvidenceItems,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].OrderID < out[j].OrderID })
	if out == nil {
		out = []EvidenceGap{}
	}
	return out
}
