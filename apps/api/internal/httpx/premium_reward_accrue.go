package httpx

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/coachreward"
	"github.com/hinata/track-talk/apps/api/internal/commerce"
	"github.com/jackc/pgx/v5"
)

// 本体 #2320: プレミアム返却時の報酬記録の自動計上。
//   - 対象は USD 注文のプレミアムだけ（12/23 運営者決定）。円の注文は既存の国内報酬経路
//     （tick の InsertReviewEarnings → coach_earnings）が返却後に記録するため、ここでは計上しない。
//   - 単位は注文の commerce_units（動画単位は1動画＝1単位、旧形式はグループ＋まとめ）。
//     基準額は注文のドル定価（クーポン前）を取引記録の重みで配分したもの（返金と同じ
//     commerce.GrossAllocations）。クーポン・税・為替・手数料は差し引かない。
//   - 計上は accrueCoachRewardQ（(order, unit) で冪等）。返却と同じトランザクションの
//     セーブポイントで行い、計上できないとき（確定条件未登録・内容違い・予期しないエラー）は
//     返却を止めず、注文・単位の識別子と理由区分だけをログに残す。運営は手動 accrue で回収する。

// premiumRewardAutoAccrueEvent は計上できなかったときのログの event 値（ログ検索用）。
const premiumRewardAutoAccrueEvent = "premium_reward_auto_accrue_skipped"

// premiumRewardAutoAccrueTx は返却トランザクション tx の中で、USD プレミアム注文の各単位の報酬を計上する。
// エラーは返さない（返却をブロックしない）。失敗はセーブポイントごと巻き戻し、ログに残す。
func (s *Server) premiumRewardAutoAccrueTx(ctx context.Context, tx pgx.Tx, requestID, coachID uuid.UUID, completedAt time.Time) {
	orderID := requestID.String()
	sp, err := tx.Begin(ctx)
	if err != nil {
		logPremiumRewardSkip(orderID, "", "error", err)
		return
	}
	defer func() { _ = sp.Rollback(ctx) }()
	q := s.q.WithTx(sp)
	order, err := q.GetCommerceOrder(ctx, orderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return // 円の注文：既存の国内報酬経路が記録する
	}
	if err != nil {
		logPremiumRewardSkip(orderID, "", "error", err)
		return
	}
	if order.Product != planPremium {
		return
	}
	record, err := q.GetOrderRecord(ctx, orderID)
	if err != nil {
		logPremiumRewardSkip(orderID, "", "allocation_unavailable", err)
		return
	}
	units, err := q.ListCommerceUnits(ctx, orderID)
	if err != nil {
		logPremiumRewardSkip(orderID, "", "error", err)
		return
	}
	recordUnits, err := q.ListOrderRecordUnits(ctx, orderID)
	if err != nil {
		logPremiumRewardSkip(orderID, "", "error", err)
		return
	}
	if record.Currency != "USD" || len(units) == 0 || len(units) != len(recordUnits) {
		logPremiumRewardSkip(orderID, "", "allocation_unavailable", nil)
		return
	}
	weights := make([]int64, len(recordUnits))
	for i, ru := range recordUnits {
		weights[i] = ru.Weight
	}
	gross, err := commerce.GrossAllocations(record.PriceMinor, weights)
	if err != nil {
		logPremiumRewardSkip(orderID, "", "allocation_unavailable", err)
		return
	}
	for i, u := range units {
		// 単位ごとのセーブポイント：1単位の失敗で他の単位の計上を巻き戻さない。
		usp, err := sp.Begin(ctx)
		if err != nil {
			logPremiumRewardSkip(orderID, u.UnitID, "error", err)
			continue
		}
		_, err = accrueCoachRewardQ(ctx, s.q.WithTx(usp), coachRewardAccrualInput{
			CoachID: coachID, OrderID: orderID, UnitID: u.UnitID, UnitKind: u.Kind,
			Product: planPremium, BaseCurrency: "USD", BaseAmountMinor: gross[i],
			Outcome: coachreward.OutcomeCompleted, CompletedAt: completedAt,
		})
		if err == nil {
			err = usp.Commit(ctx)
		}
		if err != nil {
			_ = usp.Rollback(ctx)
			reason := "error"
			switch {
			case errors.Is(err, errRewardIneligible):
				reason = "ineligible"
			case errors.Is(err, errRewardConflict):
				reason = "conflict"
			}
			logPremiumRewardSkip(orderID, u.UnitID, reason, err)
		}
	}
	if err := sp.Commit(ctx); err != nil {
		logPremiumRewardSkip(orderID, "", "error", err)
	}
}

// logPremiumRewardSkip は計上できなかった注文・単位を残す。個人情報（利用者ID・メール等）は含めない。
func logPremiumRewardSkip(orderID, unitID, reason string, err error) {
	attrs := []any{"event", premiumRewardAutoAccrueEvent, "order", orderID, "reason", reason}
	if unitID != "" {
		attrs = append(attrs, "unit", unitID)
	}
	if err != nil && reason != "ineligible" && reason != "conflict" {
		attrs = append(attrs, "err", err)
	}
	slog.Warn("premium reward auto-accrue skipped", attrs...)
}
