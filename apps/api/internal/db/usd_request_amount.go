package db

// 本体 #2487 米国（ドル払い）の依頼の金額を、依頼者とコーチの画面に出すための手書きクエリ（sqlc 生成物の外に置く）。
// ドルの依頼は review_requests.id と commerce_orders.order_id が同じ値で、支払いは review_payments ではなく
// commerce_orders／commerce_us_checkouts に、報酬はドル建ての coach_reward_records にある。

import (
	"context"

	"github.com/google/uuid"
)

// USDRequestAmount は、支払い済みのドルの依頼1件の請求額・返金状態・報酬記録。
type USDRequestAmount struct {
	RequestID          uuid.UUID
	PriceCents         int64
	CouponCents        int64
	TaxCents           int64
	TotalCents         int64
	DiscountKind       *string // referral_code／coupon（割引なしは nil）
	OrderState         string
	Units              int64   // 注文の単位の数
	RefundedUnits      int64   // 返金済みの単位
	RefundPendingUnits int64   // 返金待ち（承認済み・未履行）の単位
	RewardCurrency     *string // 報酬記録の通貨（記録なしは nil）
	RewardNetMinor     int64   // 報酬記録の合計（取消し分を引いた額）
	RewardRecords      int64   // 報酬記録の件数
}

// USDRequestAmounts は、渡した依頼のうち支払い済みのドルの注文があるものだけを返す（円の依頼は入らない）。
func (q *Queries) USDRequestAmounts(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]USDRequestAmount, error) {
	out := map[uuid.UUID]USDRequestAmount{}
	if len(ids) == 0 {
		return out, nil
	}
	keys := make([]string, len(ids))
	for i, id := range ids {
		keys[i] = id.String()
	}
	rows, err := q.db.Query(ctx, `SELECT o.order_id, c.price_cents, c.coupon_cents, c.tax_cents, c.total_cents, c.discount_kind, o.state,
			(SELECT count(*) FROM commerce_units u WHERE u.order_id=o.order_id),
			(SELECT count(*) FROM commerce_units u WHERE u.order_id=o.order_id AND u.state='refunded'),
			(SELECT count(*) FROM commerce_units u WHERE u.order_id=o.order_id
				AND u.state IN ('refund_approved_awaiting_execution','unfulfilled_awaiting_refund')),
			(SELECT min(r.base_currency) FROM coach_reward_records r WHERE r.order_id=o.order_id),
			COALESCE((SELECT sum(r.reward_amount_minor - r.cancellation_minor) FROM coach_reward_records r WHERE r.order_id=o.order_id), 0)::bigint,
			(SELECT count(*) FROM coach_reward_records r WHERE r.order_id=o.order_id)
		FROM commerce_orders o JOIN commerce_us_checkouts c ON c.order_id=o.order_id
		WHERE o.order_id = ANY($1::text[]) AND o.paid_at IS NOT NULL`, keys)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a USDRequestAmount
		var orderID string
		if err := rows.Scan(&orderID, &a.PriceCents, &a.CouponCents, &a.TaxCents, &a.TotalCents, &a.DiscountKind, &a.OrderState,
			&a.Units, &a.RefundedUnits, &a.RefundPendingUnits, &a.RewardCurrency, &a.RewardNetMinor, &a.RewardRecords); err != nil {
			return nil, err
		}
		id, err := uuid.Parse(orderID)
		if err != nil {
			continue
		}
		a.RequestID = id
		out[id] = a
	}
	return out, rows.Err()
}
