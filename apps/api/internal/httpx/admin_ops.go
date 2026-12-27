package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/adminops"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

// A16 (CM-11): adminops 配線。
//   - 判定は既存 internal/adminops そのまま (権限マトリクス fail-closed、
//     検索/詳細/出力の機微除去と CSV 許可リスト、Tier1 停止は新規販売のみ
//     停止し履行・返金継続、再開は運営のみ+固定チェックリスト、
//     返金14日滞留警告)。
//   - 認可は既存 requireAdmin。運営者は adminops.RoleOperator として扱う。
//     代行担当の確定・停止受入試験は B7 で、ここでは行わない。
//   - 停止状態は新規テーブルを作らず、最新の admin_actions 停止/再開記録
//     から導出する。操作は admin_actions に記録し、秘密・個人情報を
//     過剰に残さない (理由、チェックリスト項目名と集計値だけ)。
//   - 本体 #1960: ops の新規販売停止は全販売 (日本・米国) の緊急停止として
//     販売経路へ実配線する。新規申込作成と未払い Checkout の開き直しは
//     requireSalesOpen で拒否し、停止/再開は launch_gate_state.tier1_stopped
//     にも同一トランザクションで同期して米国販売式にも効かせる。
//     launch-gates/tier1 API 単独の停止は米国だけを止める従来の役割で、
//     ops 表示 (全販売) には含めない。ops 再開は Tier1 も解除する。
//     停止前に発行済みの Checkout URL での支払い完了は既存注文の履行として
//     従来どおり処理し、返金も継続する (セッションの一括失効はしない)。

const (
	opsSalesStopAction   = "ops.sales_stop"
	opsSalesResumeAction = "ops.sales_resume"
)

// salesGateFromActions derives the current gate from the latest recorded
// stop/resume action. No record means sales are open.
func (s *Server) salesGate(ctx context.Context, q *db.Queries) (adminops.SalesGate, error) {
	latest, err := q.LatestSalesGateAction(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return adminops.SalesGate{}, nil
	}
	if err != nil {
		return adminops.SalesGate{}, err
	}
	if latest.Action != opsSalesStopAction {
		return adminops.SalesGate{}, nil
	}
	gate := adminops.SalesGate{
		Stopped: true, StoppedBy: latest.ActorID.String(),
		StopRole: adminops.RoleOperator, StoppedAt: latest.CreatedAt,
	}
	var after struct {
		Reason string `json:"reason"`
	}
	if len(latest.AfterState) > 0 {
		_ = json.Unmarshal(latest.AfterState, &after)
		gate.Reason = after.Reason
	}
	return gate, nil
}

// requireSalesOpen は、ops の新規販売停止中なら新規販売を拒否する
// (本体 #1960)。新規申込の作成と未払い Checkout の開き直しの入口で呼ぶ。
// 停止状態が読めない場合は fail-closed でエラーを返し、販売を通さない。
// 既存注文の履行・返金・支払い完了の確定はここを通さない。
func (s *Server) requireSalesOpen(ctx context.Context, q *db.Queries) error {
	gate, err := s.salesGate(ctx, q)
	if err != nil {
		return err
	}
	if !gate.CanStartNewSale() {
		return &ticketRuleError{code: "sales_stopped", message: "現在、新規のお申し込みを受け付けていません"}
	}
	return nil
}

func salesGateJSON(gate adminops.SalesGate) map[string]any {
	return map[string]any{
		"stopped":              gate.Stopped,
		"stopped_by":           gate.StoppedBy,
		"reason":               gate.Reason,
		"stopped_at":           gate.StoppedAt,
		"can_start_new_sale":   gate.CanStartNewSale(),
		"can_fulfill_existing": gate.CanFulfillExisting(),
		"can_refund":           gate.CanRefund(),
		"resume_checklist":     adminops.ResumeChecklist,
	}
}

func (s *Server) adminOpsMonitoring(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	if err := adminops.Authorize(adminops.RoleOperator, adminops.ActionViewMetrics); err != nil {
		Error(w, http.StatusForbidden, "forbidden", "権限がありません")
		return
	}
	data, err := opsSnapshot(r.Context(), s.q)
	if err != nil {
		MapDBError(w, err)
		return
	}
	gate, err := s.salesGate(r.Context(), s.q)
	if err != nil {
		MapDBError(w, err)
		return
	}
	data["sales_gate"] = salesGateJSON(gate)
	JSON(w, http.StatusOK, data)
}

func opsSnapshot(ctx context.Context, q *db.Queries) (map[string]any, error) {
	c, err := q.OpsCounts(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.OpsRefunds(ctx)
	if err != nil {
		return nil, err
	}
	pending, failed := int64(0), int64(0)
	var oldest int32
	breakdown, manual := []map[string]any{}, []map[string]any{}
	var waits []adminops.RefundWait
	for _, row := range rows {
		entry := map[string]any{"source": row.Category, "label": adminops.RefundLabel(row.Category), "count": row.Total, "oldest_days": row.Oldest, "unknown_start": row.UnknownStart}
		if row.Manual {
			failed += row.Total
			manual = append(manual, entry)
		} else {
			pending += row.Total
			oldest = max(oldest, row.Oldest)
			breakdown = append(breakdown, entry)
		}
		var alerts []struct {
			Target string
			Since  time.Time
		}
		if err := json.Unmarshal(row.Alerts, &alerts); err != nil {
			return nil, err
		}
		for _, a := range alerts {
			waits = append(waits, adminops.RefundWait{Source: row.Category, OrderID: a.Target, ApprovedAt: a.Since})
		}
	}
	warnings := []map[string]any{}
	for _, w := range adminops.Snapshot(time.Now(), 0, 0, waits).Warnings {
		warnings = append(warnings, map[string]any{"source": w.Source, "kind": w.Kind, "target": w.Target, "age_days": int(w.Age.Hours() / 24), "message": w.Message})
	}
	return map[string]any{
		"open_orders": c.Us + c.JpyReview + c.Contracts, "open_orders_breakdown": map[string]int64{"us": c.Us, "jpy_review": c.JpyReview, "contracts": c.Contracts},
		"pending_refunds": pending, "pending_refunds_breakdown": breakdown, "oldest_refund_wait_days": oldest,
		"failed_refunds": failed, "failed_refunds_breakdown": manual,
		"support_awaiting_reply": c.Awaiting, "support_oldest_days": c.Oldest, "warnings": warnings, "warning_count": len(warnings),
	}, nil
}

func (s *Server) adminOrderRecords(ctx context.Context) ([]adminops.Record, error) {
	rows, err := s.q.ListAdminOrderRecords(ctx)
	if err != nil {
		return nil, err
	}
	records := make([]adminops.Record, 0, len(rows))
	for _, row := range rows {
		state := ""
		if row.DeclaredState != nil {
			state = *row.DeclaredState
		}
		sensitive := map[string]string{"user_id": row.UserID.String()}
		if row.PaymentID != nil {
			sensitive["payment_id"] = *row.PaymentID
		}
		if row.CheckoutID != nil {
			sensitive["checkout_id"] = *row.CheckoutID
		}
		records = append(records, adminops.Record{
			ID: row.OrderID, CoachID: row.CoachID.String(),
			Country: row.DeclaredCountry, State: state, Product: row.Product,
			Status: row.Status, Currency: row.Currency, Amount: row.ChargedMinor,
			CreatedAt: row.ContractedAt, Sensitive: sensitive,
		})
	}
	return records, nil
}

func adminRecordJSON(record adminops.Record) map[string]any {
	return map[string]any{
		"id": record.ID, "coach_id": record.CoachID, "country": record.Country,
		"state": record.State, "product": record.Product, "status": record.Status,
		"currency": record.Currency, "amount": record.Amount,
		"created_at": record.CreatedAt,
	}
}

func (s *Server) adminOpsSearchOrders(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	records, err := s.adminOrderRecords(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	query := r.URL.Query()
	limit, _ := strconv.Atoi(query.Get("limit"))
	offset, _ := strconv.Atoi(query.Get("offset"))
	found, err := adminops.Search(adminops.RoleOperator, records, adminops.Query{
		Text: query.Get("q"), Country: query.Get("country"),
		Status: query.Get("status"), CoachID: query.Get("coach_id"),
		Limit: limit, Offset: offset,
	})
	if err != nil {
		Error(w, http.StatusForbidden, "forbidden", "権限がありません")
		return
	}
	out := make([]map[string]any, 0, len(found))
	for _, record := range found {
		out = append(out, adminRecordJSON(record))
	}
	JSON(w, http.StatusOK, map[string]any{"records": out})
}

func (s *Server) adminOpsOrderDetail(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	records, err := s.adminOrderRecords(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	record, err := adminops.Detail(adminops.RoleOperator, records, r.PathValue("id"))
	if errors.Is(err, adminops.ErrNotFound) {
		Error(w, http.StatusNotFound, "not_found", "注文記録が見つかりません")
		return
	}
	if err != nil {
		Error(w, http.StatusForbidden, "forbidden", "権限がありません")
		return
	}
	JSON(w, http.StatusOK, map[string]any{"record": adminRecordJSON(record)})
}

func (s *Server) adminOpsExportOrders(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	records, err := s.adminOrderRecords(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	csv, err := adminops.Export(adminops.RoleOperator, records)
	if err != nil {
		Error(w, http.StatusForbidden, "forbidden", "権限がありません")
		return
	}
	// 出力操作自体を監査に残す (中身は残さない)。
	if err := s.tx(r.Context(), func(q *db.Queries) error {
		return recordAdminActionKey(r.Context(), q, r, admin.ID, "ops.orders_export",
			"order_records", "all", nil, map[string]any{"rows": len(records)})
	}); err != nil {
		MapDBError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="order-records.csv"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(csv))
}

type salesStopReq struct {
	Reason string `json:"reason"`
}

// adminOpsStopSales engages the Tier 1 stop: new sales only.
// Existing fulfillment and refunds continue (adminops.SalesGate).
func (s *Server) adminOpsStopSales(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	var req salesStopReq
	if err := DecodeJSON(r, &req); err != nil || strings.TrimSpace(req.Reason) == "" {
		FieldError(w, map[string]string{"reason": "停止理由を入力してください"})
		return
	}
	var gate adminops.SalesGate
	err := s.tx(r.Context(), func(q *db.Queries) error {
		current, err := s.salesGate(r.Context(), q)
		if err != nil {
			return err
		}
		log := &adminops.AuditLog{}
		if err := current.Stop(adminops.RoleOperator, admin.ID.String(),
			strings.TrimSpace(req.Reason), time.Now(), log); err != nil {
			return err
		}
		gate = current
		// 米国販売式の Tier1 にも同期する (本体 #1960)。既に停止中でも
		// 同期して、2系統の乖離を直す。
		if _, err := q.UpsertLaunchGateState(r.Context(), db.UpsertLaunchGateStateParams{
			Tier1Stopped: true, Reason: gate.Reason, UpdatedBy: admin.ID.String(),
		}); err != nil {
			return err
		}
		if len(log.Entries()) == 0 {
			return nil // already stopped: keep the original record
		}
		return recordAdminActionKey(r.Context(), q, r, admin.ID, opsSalesStopAction,
			"sales", "sales",
			map[string]any{"stopped": false},
			map[string]any{"stopped": true, "reason": gate.Reason})
	})
	if errors.Is(err, adminops.ErrForbidden) {
		Error(w, http.StatusForbidden, "forbidden", "権限がありません")
		return
	}
	if errors.Is(err, adminops.ErrReasonRequired) {
		FieldError(w, map[string]string{"reason": "停止理由を入力してください"})
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"sales_gate": salesGateJSON(gate)})
}

type salesResumeReq struct {
	Checklist []string `json:"checklist"`
}

// adminOpsResumeSales is the ON operation: operator only, full checklist.
func (s *Server) adminOpsResumeSales(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	var req salesResumeReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	var gate adminops.SalesGate
	err := s.tx(r.Context(), func(q *db.Queries) error {
		current, err := s.salesGate(r.Context(), q)
		if err != nil {
			return err
		}
		log := &adminops.AuditLog{}
		if err := current.Resume(adminops.RoleOperator, admin.ID.String(),
			req.Checklist, time.Now(), log); err != nil {
			return err
		}
		gate = current
		// ops 再開は米国販売式の Tier1 も解除する (本体 #1960)。
		if _, err := q.UpsertLaunchGateState(r.Context(), db.UpsertLaunchGateStateParams{
			Tier1Stopped: false, Reason: "", UpdatedBy: admin.ID.String(),
		}); err != nil {
			return err
		}
		snapshot, err := opsSnapshot(r.Context(), q)
		if err != nil {
			return err
		}
		delete(snapshot, "warnings")
		return recordAdminActionKey(r.Context(), q, r, admin.ID, opsSalesResumeAction,
			"sales", "sales",
			map[string]any{"stopped": true},
			map[string]any{"stopped": false, "checklist": adminops.ResumeChecklist, "monitoring": snapshot})
	})
	if errors.Is(err, adminops.ErrNotStopped) {
		Error(w, http.StatusConflict, "not_stopped", "販売は停止していません")
		return
	}
	if errors.Is(err, adminops.ErrChecklist) {
		FieldError(w, map[string]string{"checklist": "再開チェックリストを全て確認してください"})
		return
	}
	if errors.Is(err, adminops.ErrForbidden) {
		Error(w, http.StatusForbidden, "forbidden", "権限がありません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"sales_gate": salesGateJSON(gate)})
}
