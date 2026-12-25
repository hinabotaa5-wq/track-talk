package httpx

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/hinata/track-talk/apps/api/internal/jst"
)

// overduePayoutSummary は、支払期日を過ぎた未送金の報酬の集計（見回りの応答に載せる）。
type overduePayoutSummary struct {
	Domestic bool `json:"domestic"`
	// Withdrawn はアカウント退会で送金先情報が消えた分。通常の期限超過と区別する。
	Withdrawn bool  `json:"withdrawn"`
	Coaches   int64 `json:"coaches"`
	Earnings  int64 `json:"earnings"`
	AmountYen int64 `json:"amount_yen"`
	// UnattributedEarnings は退会済みのうち元のコーチが分からない報酬の件数（Coaches には入らない、本体 #2406）。
	UnattributedEarnings int64 `json:"unattributed_earnings"`
}

// checkOverduePayouts は、支払期日（国内は確定月の翌々月15日、海外は確定月の翌月15日と確定から30日の早い方）を過ぎた未送金の報酬を
// 数え、あれば運営へ1日1回だけ知らせる（穴調査 4-6）。送金は運営の操作のまま（自動送金はしない）。
func (s *Server) checkOverduePayouts(ctx context.Context) ([]overduePayoutSummary, bool) {
	now := s.now()
	rows, err := s.q.OverdueCoachEarnings(ctx, now)
	if err != nil {
		slog.Warn("overdue payout check failed", "err", err)
		return nil, false
	}
	out := make([]overduePayoutSummary, 0, len(rows))
	lines := []string{}
	for _, r := range rows {
		out = append(out, overduePayoutSummary{Domestic: r.Domestic, Withdrawn: r.Withdrawn, Coaches: r.Coaches, Earnings: r.Earnings, AmountYen: r.AmountYen,
			UnattributedEarnings: r.UnattributedEarnings})
		kind := "海外（Wise、翌月15日と確定から30日の早い方）"
		if r.Withdrawn {
			kind = "退会済み（送金先情報なし・要対応、翌月15日と確定から30日の早い方）"
		} else if r.Domestic {
			kind = "国内（確定月の翌々月15日）"
		}
		line := fmt.Sprintf("%s: コーチ %d人・報酬 %d件・合計 %d円（最も古い確定 %s）",
			kind, r.Coaches, r.Earnings, r.AmountYen, r.Oldest.In(jst.Zone).Format("2006-01-02"))
		if r.UnattributedEarnings > 0 {
			// 人数に入らない帰属未特定分を、特定済みと混ぜて読まないよう別に書く（本体 #2406）。
			line += fmt.Sprintf("。うち元のコーチが分からない報酬 %d件（人数に含まない）", r.UnattributedEarnings)
		}
		lines = append(lines, line)
	}
	if len(out) == 0 {
		return out, false
	}
	day := now.In(jst.Zone).Format("2006-01-02")
	if !s.importWarnings.mark("payout-overdue", day) {
		return out, false
	}
	slog.Warn("overdue coach payouts", "groups", len(out))
	alerted := s.alertOps(ctx, "支払期日を過ぎた未送金の報酬があります",
		"次の報酬が支払期日を過ぎても送金されていません。管理画面で確認してください。\n\n"+
			strings.Join(lines, "\n")+"\n\n管理画面: /admin（コーチへの送金）",
		"payout-overdue-"+day)
	return out, alerted
}
