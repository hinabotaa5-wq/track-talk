package httpx

import (
	"context"
	"log/slog"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
)

func inPersonRemaining(ct db.CoachingContract, usage db.InPersonUsageRow) int32 {
	total := int64(ct.SessionCount)
	if total <= 0 {
		return 0
	}
	return int32(int64(ct.PriceYen) * max(total-int64(usage.Completed), 0) / total)
}

// 未実施分は実施確認済みの回数だけで計算し、期間終了48時間後に精算する。
func (s *Server) prepareInPersonSettlement(ctx context.Context, id uuid.UUID, kind string) error {
	return s.prepareContractSettlement(ctx, id, kind, 2)
}

func (s *Server) processInPersonRefund(ctx context.Context, id uuid.UUID) error {
	return s.processContractRefund(ctx, id, 2, "in-person-")
}

func (s *Server) settleInPersonContracts(ctx context.Context) (int, error) {
	ids, err := s.q.ListInPersonSettlements(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		if err := s.prepareInPersonSettlement(ctx, id, "auto"); err != nil {
			slog.Error("prepare in-person settlement", "contract", id, "err", err)
			continue
		}
		if err := s.processInPersonRefund(ctx, id); err != nil {
			slog.Error("process in-person refund", "contract", id, "err", err)
			continue
		}
		n++
	}
	return n, nil
}
