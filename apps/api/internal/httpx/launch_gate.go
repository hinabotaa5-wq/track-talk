package httpx

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/hinata/track-talk/apps/api/internal/commerce"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/launchgate"
	"github.com/jackc/pgx/v5"
)

// A23 launchgate 配線（US-11/CM-00）。販売式は
// スイッチ AND 必須準備チェック AND Tier1非停止 で、不足・未知値・
// 空一覧のいずれでも米国販売不可（fail-closed）。初期値・未入力を
// 充足扱いにせず、B項目の充足を捏造して記録しない。JP販売は
// ゲートの影響を受けない（米国Checkout入口だけに接続）。

var errLaunchGateClosed = errors.New("launch gate closed")

// loadLaunchChecklist は永続化されたゲート状態を読み込む。
// 未知のゲート・状態・根拠なしpassはエラー（fail-closed）。
func (s *Server) loadLaunchChecklist(ctx context.Context, q *db.Queries) (*launchgate.Checklist, commerce.Flag, error) {
	checklist := launchgate.NewChecklist()
	rows, err := q.ListLaunchGateChecks(ctx)
	if err != nil {
		return nil, commerce.Unknown, err
	}
	for _, row := range rows {
		// 外した項目の古い行は読み飛ばす（それ以外の未知の項目は従来どおりエラー）。
		if launchgate.IsRetired(launchgate.GateID(row.GateID)) {
			continue
		}
		if err := checklist.Record(launchgate.GateCheck{
			Gate: launchgate.GateID(row.GateID), Status: launchgate.GateStatus(row.Status),
			Evidence: row.Evidence, CheckedBy: row.CheckedBy, At: row.CheckedAt,
		}); err != nil {
			return nil, commerce.Unknown, err
		}
	}
	state, err := q.GetLaunchGateState(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		// 状態行なし＝未知値。販売不可。
		return checklist, commerce.Unknown, nil
	}
	if err != nil {
		return nil, commerce.Unknown, err
	}
	if state.Tier1Stopped {
		return checklist, commerce.Yes, nil
	}
	return checklist, commerce.No, nil
}

// usSaleInputs は販売式の入力を組み立てる。
func (s *Server) usSaleInputs(ctx context.Context, q *db.Queries) (commerce.SaleInputs, []launchgate.GateID, error) {
	checklist, tier1, err := s.loadLaunchChecklist(ctx, q)
	if err != nil {
		return commerce.SaleInputs{}, nil, err
	}
	inputs := commerce.SaleInputs{Tier1Stopped: tier1}
	if s.cfg.USPurchaseEnabled {
		inputs.PurchaseSwitch = commerce.Yes
	} else {
		inputs.PurchaseSwitch = commerce.No
	}
	required := make([]string, 0, len(launchgate.AllGates()))
	supplied := map[string]commerce.Flag{}
	for _, gate := range launchgate.AllGates() {
		required = append(required, string(gate))
		if checklist.Check(gate).Satisfied() {
			supplied[string(gate)] = commerce.Yes
		} else {
			supplied[string(gate)] = commerce.No
		}
	}
	inputs.ReleaseReady = commerce.RequiredFlagsReady(required, supplied)
	return inputs, checklist.Unsatisfied(), nil
}

// requireUSLaunchGate は米国販売入口のゲート。充足していない場合は
// errLaunchGateClosed を返し、Checkout Session を作らせない。
func (s *Server) requireUSLaunchGate(ctx context.Context, q *db.Queries) error {
	inputs, _, err := s.usSaleInputs(ctx, q)
	if err != nil {
		return err
	}
	if !inputs.CanSell() {
		return errLaunchGateClosed
	}
	// 自動遮断中は新規米国販売を止める（本体 #1903）。
	if err := s.requireUSAutoCutoffOpen(ctx, q); err != nil {
		if errors.Is(err, errUSAutoCutoff) {
			return errLaunchGateClosed
		}
		return err
	}
	return nil
}

func (s *Server) adminLaunchGates(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	checklist, tier1, err := s.loadLaunchChecklist(r.Context(), s.q)
	if err != nil {
		MapDBError(w, err)
		return
	}
	inputs, unsatisfied, err := s.usSaleInputs(r.Context(), s.q)
	if err != nil {
		MapDBError(w, err)
		return
	}
	gates := make([]map[string]any, 0, len(launchgate.AllGates()))
	for _, gate := range launchgate.AllGates() {
		check := checklist.Check(gate)
		gates = append(gates, map[string]any{
			"gate": string(gate), "status": string(check.Status),
			"satisfied": check.Satisfied(), "evidence": check.Evidence,
			"checked_by": check.CheckedBy, "checked_at": check.At,
		})
	}
	unsatisfiedIDs := make([]string, 0, len(unsatisfied))
	for _, gate := range unsatisfied {
		unsatisfiedIDs = append(unsatisfiedIDs, string(gate))
	}
	JSON(w, http.StatusOK, map[string]any{
		"gates": gates, "unsatisfied": unsatisfiedIDs,
		"us_purchase_enabled": s.cfg.USPurchaseEnabled,
		"tier1_stopped":       tier1 == commerce.Yes,
		"tier1_known":         tier1 != commerce.Unknown,
		"can_sell":            inputs.CanSell(),
	})
}

func (s *Server) adminRecordLaunchGate(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	gate := launchgate.GateID(chi.URLParam(r, "gate"))
	var req struct {
		Status   string `json:"status"`
		Evidence string `json:"evidence"`
	}
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	// 記録前に判定側で検証する（受容不可項目のaccepted・根拠なし
	// pass・未知ゲート/状態は拒否し、充足を捏造できない）。
	probe := launchgate.NewChecklist()
	if err := probe.Record(launchgate.GateCheck{
		Gate: gate, Status: launchgate.GateStatus(req.Status),
		Evidence:  strings.TrimSpace(req.Evidence),
		CheckedBy: admin.ID.String(), At: s.now(),
	}); err != nil {
		Error(w, http.StatusUnprocessableEntity, "validation_error", "入力内容を確認してください")
		return
	}
	row, err := s.q.UpsertLaunchGateCheck(r.Context(), db.UpsertLaunchGateCheckParams{
		GateID: string(gate), Status: req.Status,
		Evidence: strings.TrimSpace(req.Evidence), CheckedBy: admin.ID.String(),
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, row)
}

func (s *Server) adminLaunchGateTier1(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	var req struct {
		Stopped bool   `json:"stopped"`
		Reason  string `json:"reason"`
	}
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	row, err := s.q.UpsertLaunchGateState(r.Context(), db.UpsertLaunchGateStateParams{
		Tier1Stopped: req.Stopped, Reason: strings.TrimSpace(req.Reason),
		UpdatedBy: admin.ID.String(),
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, row)
}
