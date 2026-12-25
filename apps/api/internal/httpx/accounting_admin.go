package httpx

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/accounting"
	"github.com/hinata/track-talk/apps/api/internal/db"
)

// Issue #1754（US-12b / A26）: 会計集計・管理出力。
//   - 月次（JST境界）・暦年集計を管理 API（JSON）と CSV の両方で出す。
//     CSV は個人情報を含めない（集計値のみ）。
//   - 集計は記録済み台帳の集計に徹し、金額確定ロジックは変更しない。
//     前受配分基礎は現行台帳どおり P-C（§7.1 の P 基礎との食い違いは
//     運営者判断の残件として分離し、応答にも明示する）。
//   - 出力・照合の操作は admin_actions に記録する（中身は残さない）。
//   - 州別は材料出力のみ（nexus 判定・申告は A19/A20、通知の二重化なし）。

func accountingPeriod(w http.ResponseWriter, r *http.Request) (accounting.Period, bool) {
	label := r.URL.Query().Get("period")
	if label == "" {
		label = time.Now().In(accounting.JST).Format("2006-01")
	}
	period, err := accounting.ParsePeriod(label)
	if err != nil {
		FieldError(w, map[string]string{"period": "period は YYYY-MM または YYYY で指定してください"})
		return accounting.Period{}, false
	}
	return period, true
}

// loadAccountingInput は台帳全行を集計入力へ写す。期首・期末残高の
// 導出に期間外行が要るため全件読む（米国販売開始前で母数は小さい。
// 増えたら期間＋累計クエリへの分割を検討する）。
func (s *Server) loadAccountingInput(ctx context.Context, period accounting.Period) (accounting.Input, error) {
	in := accounting.Input{Period: period, CouponCurrentBalance: map[string]int64{}}
	rows, err := s.pool.Query(ctx, `
		SELECT order_id, coach_id::text, product, contracted_at, declared_country,
		       COALESCE(declared_state, ''), COALESCE(billing_state, ''), currency,
		       price_minor, coupon_minor, tax_minor, charged_minor, status, is_test,
		       -- 率クーポン・紹介コード割引（クーポンなしの割引）は負債でない値引き（#2152）。
		       COALESCE((SELECT c.discount_percent IS NOT NULL FROM commerce_coupons c WHERE c.coupon_id = r.coupon_id), r.coupon_id IS NULL AND r.coupon_minor > 0)
		FROM order_records r ORDER BY contracted_at, order_id`)
	if err != nil {
		return in, err
	}
	for rows.Next() {
		var o accounting.Order
		if err := rows.Scan(&o.OrderID, &o.CoachID, &o.Product, &o.ContractedAt,
			&o.Country, &o.DeclaredState, &o.BillingState, &o.Currency,
			&o.PriceMinor, &o.CouponMinor, &o.TaxMinor, &o.ChargedMinor,
			&o.Status, &o.IsTest, &o.CouponIsDiscount); err != nil {
			rows.Close()
			return in, err
		}
		in.Orders = append(in.Orders, o)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return in, err
	}

	rows, err = s.pool.Query(ctx, `
		SELECT u.order_id, r.currency, u.allocation_minor, u.status,
		       r.contracted_at, u.recognized_at, u.refunded_at, r.is_test
		FROM order_record_units u
		JOIN order_records r ON r.order_id = u.order_id
		ORDER BY u.order_id, u.unit_index`)
	if err != nil {
		return in, err
	}
	for rows.Next() {
		var u accounting.Unit
		if err := rows.Scan(&u.OrderID, &u.Currency, &u.AllocationMinor, &u.Status,
			&u.ContractedAt, &u.RecognizedAt, &u.RefundedAt, &u.IsTest); err != nil {
			rows.Close()
			return in, err
		}
		in.Units = append(in.Units, u)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return in, err
	}

	rows, err = s.pool.Query(ctx, `
		SELECT e.order_id, e.kind, e.occurred_at, e.currency, e.amount_minor,
		       e.jpy_amount, e.sign::bigint, COALESCE(e.stripe_object_id, ''),
		       COALESCE(e.coach_id::text, r.coach_id::text), r.is_test,
		       COALESCE((SELECT c.discount_percent IS NOT NULL FROM commerce_coupons c WHERE c.coupon_id = r.coupon_id), r.coupon_id IS NULL AND r.coupon_minor > 0)
		FROM order_record_events e
		JOIN order_records r ON r.order_id = e.order_id
		ORDER BY e.occurred_at, e.id`)
	if err != nil {
		return in, err
	}
	for rows.Next() {
		var e accounting.Event
		if err := rows.Scan(&e.OrderID, &e.Kind, &e.OccurredAt, &e.Currency,
			&e.AmountMinor, &e.JPYAmount, &e.Sign, &e.StripeObjectID,
			&e.CoachID, &e.IsTest, &e.CouponIsDiscount); err != nil {
			rows.Close()
			return in, err
		}
		in.Events = append(in.Events, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return in, err
	}

	// クーポン発行・活性化・失効・無効化（円は使用も）。commerce 系はイベント台帳、
	// 既存国内系（coaching_coupons、JPY）は付与・終了時刻から写す。
	rows, err = s.pool.Query(ctx, `
		SELECT e.kind, c.currency, e.amount_minor, e.occurred_at
		FROM commerce_coupon_events e
		JOIN commerce_coupons c ON c.coupon_id = e.coupon_id
		WHERE e.kind IN ('issued', 'activated', 'expired', 'canceled')
		UNION ALL
		SELECT 'issued', 'JPY', amount_yen::bigint, granted_at FROM coaching_coupons
		UNION ALL
		SELECT 'activated', 'JPY', amount_yen::bigint, granted_at FROM coaching_coupons
		UNION ALL
		SELECT CASE status WHEN 'expired' THEN 'expired' ELSE 'canceled' END,
		       'JPY', amount_yen::bigint, ended_at
		FROM coaching_coupons WHERE status IN ('expired', 'canceled') AND ended_at IS NOT NULL
		UNION ALL
		-- 円のクーポンの使用（#2491）。円の注文には order_records が無く、注文の C から引かれないため、
		-- 使った時点で額面を負債から引く。率クーポン（discount_percent）は額面0の値引きで負債ではない。
		-- ドルのクーポンの使用は従来どおり order_records の C から引く（ここには入れない）。
		SELECT 'used', 'JPY', amount_yen::bigint, used_at
		FROM coaching_coupons WHERE status = 'used' AND used_at IS NOT NULL AND discount_percent IS NULL
		ORDER BY 4`)
	if err != nil {
		return in, err
	}
	for rows.Next() {
		var f accounting.CouponFlow
		if err := rows.Scan(&f.Kind, &f.Currency, &f.AmountMinor, &f.OccurredAt); err != nil {
			rows.Close()
			return in, err
		}
		in.CouponFlows = append(in.CouponFlows, f)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return in, err
	}

	rows, err = s.pool.Query(ctx, `
		SELECT currency, COALESCE(sum(balance_minor + reserved_minor), 0)::bigint
		FROM commerce_coupons WHERE status IN ('available', 'reserved')
		GROUP BY currency
		UNION ALL
		SELECT 'JPY', COALESCE(sum(amount_yen), 0)::bigint
		FROM coaching_coupons WHERE status IN ('unused', 'reserved')`)
	if err != nil {
		return in, err
	}
	for rows.Next() {
		var currency string
		var balance int64
		if err := rows.Scan(&currency, &balance); err != nil {
			rows.Close()
			return in, err
		}
		in.CouponCurrentBalance[currency] += balance
	}
	rows.Close()
	return in, rows.Err()
}

func (s *Server) recordAccountingAction(r *http.Request, admin db.Profile, action, target string, after map[string]any) error {
	return s.tx(r.Context(), func(q *db.Queries) error {
		return recordAdminActionKey(r.Context(), q, r, admin.ID, action,
			"accounting", target, nil, after)
	})
}

// adminAccountingSummary は月次・暦年集計（JSON）。
func (s *Server) adminAccountingSummary(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	period, ok := accountingPeriod(w, r)
	if !ok {
		return
	}
	in, err := s.loadAccountingInput(r.Context(), period)
	if err != nil {
		MapDBError(w, err)
		return
	}
	summary := accounting.Summarize(in)
	if err := s.recordAccountingAction(r, admin, "accounting.summary_export",
		period.Label, map[string]any{"currencies": len(summary.Currencies)}); err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, summary)
}

// adminAccountingSummaryCSV は同じ集計の CSV（個人情報なし）。
func (s *Server) adminAccountingSummaryCSV(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	period, ok := accountingPeriod(w, r)
	if !ok {
		return
	}
	in, err := s.loadAccountingInput(r.Context(), period)
	if err != nil {
		MapDBError(w, err)
		return
	}
	summary := accounting.Summarize(in)
	if err := s.recordAccountingAction(r, admin, "accounting.summary_csv_export",
		period.Label, map[string]any{"currencies": len(summary.Currencies)}); err != nil {
		MapDBError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition",
		fmt.Sprintf(`attachment; filename="accounting-%s.csv"`, period.Label))
	w.WriteHeader(http.StatusOK)
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"period", "section", "currency", "item", "count", "amount_minor", "jpy_amount"})
	num := func(v int64) string { return strconv.FormatInt(v, 10) }
	for _, cs := range summary.Currencies {
		row := func(section, item string, count, amount, jpy int64) {
			_ = cw.Write([]string{period.Label, section, cs.Currency, item,
				num(count), num(amount), num(jpy)})
		}
		row("orders", "contracted", cs.OrderCount, cs.ChargedMinor, 0)
		row("orders", "price", 0, cs.PriceMinor, 0)
		row("orders", "coupon", 0, cs.CouponMinor, 0)
		row("orders", "tax", 0, cs.TaxMinor, 0)
		kinds := make([]string, 0, len(cs.Events))
		for kind := range cs.Events {
			kinds = append(kinds, kind)
		}
		sort.Strings(kinds)
		for _, kind := range kinds {
			kt := cs.Events[kind]
			row("events", kind, kt.Count, kt.AmountMinor, kt.JPYAmount)
		}
		row("deferred", "opening", 0, cs.Deferred.OpeningMinor, 0)
		row("deferred", "increase", 0, cs.Deferred.IncreaseMinor, 0)
		row("deferred", "recognized", 0, cs.Deferred.RecognizedMinor, 0)
		row("deferred", "refund_drawdown", 0, cs.Deferred.RefundDrawdownMinor, 0)
		row("deferred", "closing", 0, cs.Deferred.ClosingMinor, 0)
		row("sales", "recognized", 0, cs.SalesRecognizedMinor, 0)
		row("sales", "reversal", 0, cs.SalesReversalMinor, 0)
		row("sales", "net", 0, cs.SalesNetMinor, 0)
		row("coupon", "issued", cs.Coupon.IssuedCount, cs.Coupon.IssuedMinor, 0)
		row("coupon", "activated", cs.Coupon.ActivatedCount, cs.Coupon.ActivatedMinor, 0)
		row("coupon", "expired", cs.Coupon.ExpiredCount, cs.Coupon.ExpiredMinor, 0)
		row("coupon", "canceled", cs.Coupon.CanceledCount, cs.Coupon.CanceledMinor, 0)
		row("coupon", "used", 0, cs.Coupon.UsedMinor, 0)
		row("coupon", "returned", 0, cs.Coupon.ReturnedMinor, 0)
		row("coupon", "closing_derived", 0, cs.Coupon.ClosingDerivedMinor, 0)
		row("coupon", "current_balance", 0, cs.Coupon.CurrentBalanceMinor, 0)
		row("tax_payable", "collected", 0, cs.TaxPayable.CollectedMinor, 0)
		row("tax_payable", "adjusted", 0, cs.TaxPayable.AdjustedMinor, 0)
		row("tax_payable", "remitted", 0, cs.TaxPayable.RemittedMinor, 0)
		row("tax_payable", "closing", 0, cs.TaxPayable.ClosingMinor, 0)
		row("coach", "reward", 0, cs.CoachRewardMinor, 0)
		row("coach", "payout", 0, cs.PayoutMinor, 0)
		row("coach", "unpaid_closing", 0, cs.CoachUnpaidClosingMinor, 0)
	}
	for _, st := range summary.States {
		_ = cw.Write([]string{period.Label, "state_" + st.Basis, st.State,
			"orders", num(st.OrderCount), num(st.NetMinor), num(st.TaxMinor)})
		_ = cw.Write([]string{period.Label, "state_" + st.Basis, st.State,
			"count_excluding_fully_refunded", num(st.CountExcludingFullyRefunded),
			num(st.PriceMinor), "0"})
	}
	_ = cw.Write([]string{period.Label, "test_orders", "", "excluded",
		num(summary.TestOrders.OrderCount), num(summary.TestOrders.ChargedMinor), "0"})
	cw.Flush()
}

// adminAccountingEvidenceMissing は注文単位の非居住者証拠欠落一覧。
// 欠落時の販売可否判断はしない（検出のみ、運営者判断）。
func (s *Server) adminAccountingEvidenceMissing(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	period, ok := accountingPeriod(w, r)
	if !ok {
		return
	}
	rows, err := s.pool.Query(r.Context(), `
		SELECT r.order_id, r.declared_country,
		       COALESCE(r.declared_state, ''), COALESCE(r.billing_state, ''),
		       r.payment_id IS NOT NULL,
		       EXISTS (SELECT 1 FROM consent_logs c WHERE c.order_id = r.order_id),
		       EXISTS (SELECT 1 FROM fraud_screening_results f WHERE f.order_id = r.order_id),
		       r.is_test
		FROM order_records r
		WHERE r.contracted_at >= $1 AND r.contracted_at < $2
		ORDER BY r.order_id
		LIMIT 1000`, period.Start, period.End)
	if err != nil {
		MapDBError(w, err)
		return
	}
	defer rows.Close()
	var inputs []accounting.EvidenceInput
	for rows.Next() {
		var in accounting.EvidenceInput
		if err := rows.Scan(&in.OrderID, &in.Country, &in.DeclaredState,
			&in.BillingState, &in.HasPaymentID, &in.HasConsentLog,
			&in.HasScreening, &in.IsTest); err != nil {
			MapDBError(w, err)
			return
		}
		inputs = append(inputs, in)
	}
	if err := rows.Err(); err != nil {
		MapDBError(w, err)
		return
	}
	gaps := accounting.EvidenceGaps(inputs)
	if err := s.recordAccountingAction(r, admin, "accounting.evidence_missing_export",
		period.Label, map[string]any{"gaps": len(gaps)}); err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{
		"period":       period.Label,
		"gaps":         gaps,
		"undetermined": accounting.UndeterminedEvidenceItems,
	})
}

type reconcileReq struct {
	Lines []accounting.StatementLine `json:"lines"`
}

// adminAccountingReconcile は Stripe 明細（手動取込 JSON または CSV）と
// 台帳を突き合わせ、差異を分類して返し、実行記録を残す。
func (s *Server) adminAccountingReconcile(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	period, ok := accountingPeriod(w, r)
	if !ok {
		return
	}
	var lines []accounting.StatementLine
	if r.URL.Query().Get("format") == "csv" {
		body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		if err != nil {
			Error(w, http.StatusBadRequest, "bad_request", "CSV を読み取れませんでした")
			return
		}
		parsed, err := accounting.ParseStatementCSV(bytes.NewReader(body))
		if err != nil {
			FieldError(w, map[string]string{"csv": err.Error()})
			return
		}
		lines = parsed
	} else {
		var req reconcileReq
		if err := DecodeJSON(r, &req); err != nil {
			Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
			return
		}
		lines = req.Lines
	}
	if len(lines) == 0 || len(lines) > 10000 {
		FieldError(w, map[string]string{"lines": "明細は1件以上10000件以下で指定してください"})
		return
	}
	in, err := s.loadAccountingInput(r.Context(), period)
	if err != nil {
		MapDBError(w, err)
		return
	}
	result, err := accounting.Reconcile(period, in.Events, lines)
	if err != nil {
		FieldError(w, map[string]string{"lines": err.Error()})
		return
	}
	summaryJSON, _ := json.Marshal(result.ByCategory)
	var runID int64
	if err := s.pool.QueryRow(r.Context(), `
		INSERT INTO accounting_reconciliation_runs
		    (period_label, period_start, period_end, executed_by,
		     line_count, matched_count, diff_count, summary)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING id`,
		period.Label, period.Start, period.End, admin.ID,
		result.LineCount, result.MatchedCount, len(result.Diffs),
		summaryJSON).Scan(&runID); err != nil {
		MapDBError(w, err)
		return
	}
	if err := s.recordAccountingAction(r, admin, "accounting.reconcile",
		period.Label, map[string]any{
			"run_id": runID, "lines": result.LineCount,
			"matched": result.MatchedCount, "diffs": len(result.Diffs),
		}); err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{
		"period": period.Label, "run_id": runID, "result": result,
	})
}

// adminAccountingReconciliations は照合実行記録の直近一覧。
func (s *Server) adminAccountingReconciliations(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	rows, err := s.pool.Query(r.Context(), `
		SELECT id, period_label, period_start, period_end, line_count,
		       matched_count, diff_count, summary, created_at
		FROM accounting_reconciliation_runs
		ORDER BY id DESC LIMIT 100`)
	if err != nil {
		MapDBError(w, err)
		return
	}
	defer rows.Close()
	runs := []map[string]any{}
	for rows.Next() {
		var id, lineCount, matched, diffs int64
		var label string
		var start, end, created time.Time
		var summary []byte
		if err := rows.Scan(&id, &label, &start, &end, &lineCount,
			&matched, &diffs, &summary, &created); err != nil {
			MapDBError(w, err)
			return
		}
		runs = append(runs, map[string]any{
			"id": id, "period": label, "period_start": start, "period_end": end,
			"line_count": lineCount, "matched_count": matched,
			"diff_count": diffs, "summary": json.RawMessage(summary),
			"created_at": created,
		})
	}
	if err := rows.Err(); err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"runs": runs})
}
