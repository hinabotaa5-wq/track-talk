package httpx

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/coachreward"
	"github.com/jackc/pgx/v5"
)

// 返却を止めずに手動計上で回収できるよう、報酬だけセーブポイントで隔離する。
func (s *Server) standardRewardAutoAccrueTx(ctx context.Context, tx pgx.Tx, request, coach uuid.UUID, at time.Time) {
	order := request.String()
	unit := ""
	skip := func(reason string) {
		slog.Warn("standard reward auto-accrue skipped", "event", "standard_reward_auto_accrue_skipped", "order", order, "unit", unit, "reason", reason)
	}
	sp, err := tx.Begin(ctx)
	if err != nil {
		skip("error")
		return
	}
	defer sp.Rollback(ctx)
	q := s.q.WithTx(sp)
	o, err := q.GetCommerceOrder(ctx, order)
	if errors.Is(err, pgx.ErrNoRows) {
		return
	}
	if err != nil {
		skip("error")
		return
	}
	if o.Product != "standard" {
		return
	}
	units, err := q.ListCommerceUnits(ctx, order)
	if err != nil || len(units) != 1 || units[0].Kind != "single" {
		skip("unit_unavailable")
		return
	}
	unit = units[0].UnitID
	record, err := q.GetOrderRecord(ctx, order)
	if err != nil || record.Currency != "USD" {
		skip("allocation_unavailable")
		return
	}
	if record.CoachID != coach || record.Product != o.Product {
		skip("ineligible")
		return
	}
	_, err = accrueCoachRewardQ(ctx, sp, coachRewardAccrualInput{
		CoachID: coach, OrderID: order, UnitID: unit, UnitKind: "single", Product: "standard",
		BaseCurrency: record.Currency, BaseAmountMinor: record.PriceMinor, Outcome: coachreward.OutcomeCompleted, CompletedAt: at})
	switch {
	case errors.Is(err, errRewardIneligible):
		skip("ineligible")
	case errors.Is(err, errRewardConflict):
		skip("conflict")
	case err != nil || sp.Commit(ctx) != nil:
		skip("error")
	}
}
