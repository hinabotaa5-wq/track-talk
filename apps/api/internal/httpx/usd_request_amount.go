package httpx

// 本体 #2487 米国（ドル払い）の依頼で、依頼者の「お支払い額」とコーチの「この依頼の報酬」が
// 円で出ていた。ドルの依頼の base_price_yen はコーチの日本向けの円価格（usd_webhook.go）で、
// 実際の請求（ドル・税込みの総額）とも、ドル建ての報酬記録とも一致しない。
// ドルの依頼だけ、円の金額を外してドルの値を足す。円の依頼の応答は変えない。

import (
	"context"
	"log/slog"

	"github.com/google/uuid"

	"github.com/hinata/track-talk/apps/api/internal/db"
)

// usdPaymentStatus は、ドルの注文の支払い状態を依頼者向けの1語にする。
// paid（支払い済み）／refund_pending（返金手続き中）／partially_refunded（一部返金済み）／refunded（返金済み）。
func usdPaymentStatus(a db.USDRequestAmount) string {
	switch {
	case a.OrderState == "canceled_refunded" || (a.Units > 0 && a.RefundedUnits == a.Units):
		return "refunded"
	case a.OrderState == "canceled_awaiting_refund" || a.RefundPendingUnits > 0:
		return "refund_pending"
	case a.RefundedUnits > 0:
		return "partially_refunded"
	}
	return "paid"
}

// usdDiscountKind は割引の種類。割引なしは nil。種類の列が無い古い行の割引はクーポン（紹介コード割引は 000295 から）。
func usdDiscountKind(a db.USDRequestAmount) any {
	if a.CouponCents <= 0 {
		return nil
	}
	if a.DiscountKind != nil {
		return *a.DiscountKind
	}
	return "coupon"
}

// requestIDs は応答の id を集める（健康情報の表示停止で中身を伏せた応答も id は持つ）。
func requestIDs(outs []map[string]any) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(outs))
	for _, out := range outs {
		if id, ok := out["id"].(uuid.UUID); ok {
			ids = append(ids, id)
		}
	}
	return ids
}

// attachRequesterUSDAmount は、ドルの依頼の依頼者向け応答から円の金額を外し、usd_payment を足す。
// 円の依頼は usd_payment を null にするだけ。
func (s *Server) attachRequesterUSDAmount(ctx context.Context, q *db.Queries, out map[string]any) error {
	out["usd_payment"] = nil
	amounts, err := q.USDRequestAmounts(ctx, requestIDs([]map[string]any{out}))
	if err != nil {
		return err
	}
	id, _ := out["id"].(uuid.UUID)
	a, ok := amounts[id]
	if !ok {
		return nil
	}
	for _, k := range []string{"base_price_yen", "total_price_yen", "cash_price_yen", "coupon_discount_yen"} {
		if _, has := out[k]; has {
			out[k] = nil
		}
	}
	// ドルの支払いは review_payments に行が無い。円の支払いの欄は空のままにし、usd_payment で状態を出す。
	out["payment"] = nil
	out["usd_payment"] = map[string]any{
		"currency":       "USD",
		"price_cents":    a.PriceCents,
		"discount_cents": a.CouponCents,
		"discount_kind":  usdDiscountKind(a),
		"tax_cents":      a.TaxCents,
		"total_cents":    a.TotalCents,
		"status":         usdPaymentStatus(a),
	}
	return nil
}

// attachCoachUSDReward は、ドルの依頼のコーチ向け応答から円の報酬（coach_reward_yen）を外し、
// ドル建ての報酬記録の額を coach_reward に入れる。記録がまだ無ければ coach_reward は null で、
// 円換算の見込み額は出さない。円の依頼は coach_reward を足さず、従来どおり coach_reward_yen を出す。
func (s *Server) attachCoachUSDReward(ctx context.Context, q *db.Queries, outs ...map[string]any) error {
	amounts, err := q.USDRequestAmounts(ctx, requestIDs(outs))
	if err != nil {
		return err
	}
	for _, out := range outs {
		id, _ := out["id"].(uuid.UUID)
		a, ok := amounts[id]
		if !ok || out["health_hold"] == true {
			continue
		}
		out["coach_reward_yen"] = nil
		out["usd_order"] = true
		out["coach_reward"] = nil
		if a.RewardRecords > 0 && a.RewardCurrency != nil {
			out["coach_reward"] = map[string]any{"currency": *a.RewardCurrency, "amount_minor": a.RewardNetMinor}
		}
	}
	return nil
}

// attachCoachUSDRewardAfterWrite は、操作が成功したあとの応答に attachCoachUSDReward をかける。
// 読み取りに失敗しても操作は成功のまま返し、円の報酬は出さない（ドルの依頼で違う額を見せないため）。
func (s *Server) attachCoachUSDRewardAfterWrite(ctx context.Context, out map[string]any) {
	if err := s.attachCoachUSDReward(ctx, s.q, out); err != nil {
		slog.Warn("usd coach reward", "err", err)
		out["coach_reward_yen"] = nil
	}
}
