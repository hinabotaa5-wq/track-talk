package httpx

import (
	"context"
	"errors"
	"math"
	"sort"

	"github.com/hinata/track-talk/apps/api/internal/commerce"
	"github.com/hinata/track-talk/apps/api/internal/orderrecord"
	"github.com/hinata/track-talk/apps/api/internal/stripe"
	"github.com/jackc/pgx/v5"
)

// USD 返金の「見覚え」の照合（本体 #2346）。アプリの USD 返金（usd_refund.go の executeUSDUnitRefund。
// 48時間期限切れ・辞退・開始前キャンセル・返金承認など、返金待ちの単位はすべてここを通る）は、
// JPY の返金の記録先（coaching_* / review_payments / captured_payment_refunds）には書かれず、
// 次の2か所に書かれる。
//
//   - fraud_refund_executions: Stripe へ送る前に記録する実行台帳（refund_event_id = "usd-refund:"+単位ID、cash_minor = 返金額）。
//   - order_record_events（kind=refund）: Stripe の返金が成立した後の確定で、返金 ID（stripe_object_id）付きで記録する。
//     ただし認識日 TTM が引けないときは記録されない（order_record.go の A10 方針）。
//
// 照合は返金単位で行う。
//  1. 返金 ID が order_record_events の refund に記録されていれば見覚えあり。
//  2. 返金 ID の記録が無いときは、同じ支払い（PaymentIntent）・同じ額（セント）・USD の実行台帳のうち、
//     単位が返金済み（refunded＝Stripe 返金が成立し確定した）で、まだ返金 ID で他の返金に対応づいていないものを
//     「空き枠」とし、Stripe 上の同じ支払い・同じ額の返金（返金 ID が記録済みのものを除く）を作られた順に
//     空き枠の数まで見覚えありとする。1件の記録で2件の返金を相殺しない。
//
// 返金待ちのまま（Stripe 返金が失敗・未確定）の単位の実行台帳は数えない。失敗した記録でダッシュボードの返金を相殺しないため。
// 額だけ・通貨だけでは照合しない。

const usdRefundEventPrefix = "usd-refund:"

// knownUSDRefund は、USD の返金1件がアプリ自身の返金の記録と合うか。
func (s *Server) knownUSDRefund(ctx context.Context, n refundNotice) (bool, error) {
	if n.RefundID != "" {
		var byID bool
		if err := s.pool.QueryRow(ctx, `
			SELECT EXISTS(SELECT 1 FROM order_record_events
			  WHERE kind = $2 AND currency = 'USD' AND stripe_object_id = $1)`,
			n.RefundID, orderrecord.EventRefund).Scan(&byID); err != nil {
			return false, err
		}
		if byID {
			return true, nil
		}
	}
	if n.RefundID == "" || n.PaymentIntent == "" || n.Amount <= 0 {
		return false, nil
	}
	var orderID string
	var slots int
	err := s.pool.QueryRow(ctx, `
		SELECT r.order_id,
		  (SELECT count(*) FROM fraud_refund_executions e
		     JOIN commerce_units u ON u.order_id = e.order_id AND e.refund_event_id = $3::text || u.unit_id
		    WHERE e.order_id = r.order_id AND e.currency = 'USD' AND e.cash_minor = $2::bigint AND u.state = $4::text)
		  - (SELECT count(*) FROM order_record_events ev
		      WHERE ev.order_id = r.order_id AND ev.kind = $5::text AND ev.currency = 'USD'
		        AND ev.stripe_object_id IS NOT NULL AND ev.amount_minor = $2::bigint)
		FROM order_records r WHERE r.payment_id = $1::text`,
		n.PaymentIntent, int64(n.Amount), usdRefundEventPrefix, string(commerce.Refunded), orderrecord.EventRefund).Scan(&orderID, &slots)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if slots <= 0 {
		return false, nil
	}
	claimed := map[string]bool{}
	rows, err := s.pool.Query(ctx, `
		SELECT stripe_object_id FROM order_record_events
		WHERE order_id = $1 AND kind = $2 AND stripe_object_id IS NOT NULL`, orderID, orderrecord.EventRefund)
	if err != nil {
		return false, err
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return false, err
		}
		claimed[id] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return false, err
	}
	remote, err := s.stripe.ListPaymentIntentRefunds(ctx, n.PaymentIntent)
	if err != nil {
		return false, err
	}
	return usdRefundWithinSlots(remote, claimed, n, slots), nil
}

// usdRefundWithinSlots は、返金 ID の記録が無い返金を空き枠に割り当てる判定そのもの。
// remote は Stripe 上のその支払いの返金すべて、claimed は返金 ID が記録済みの返金、slots は空き枠の数。
// 同じ額で、記録済みでも失敗・取り消しでもない返金を作られた順（同時刻は ID 順）に並べ、
// 対象が先頭から slots 件の中にあれば見覚えありとする。
func usdRefundWithinSlots(remote []stripe.Refund, claimed map[string]bool, target refundNotice, slots int) bool {
	if slots <= 0 || target.RefundID == "" || claimed[target.RefundID] {
		return false
	}
	candidates := make([]stripe.Refund, 0, len(remote)+1)
	found := false
	for _, r := range remote {
		if r.ID == "" || claimed[r.ID] || r.Amount != target.Amount {
			continue
		}
		if r.Currency != "" && r.Currency != "usd" {
			continue
		}
		if r.ID == target.RefundID {
			found = true
			candidates = append(candidates, r)
			continue
		}
		if r.Status == "failed" || r.Status == "canceled" {
			continue
		}
		candidates = append(candidates, r)
	}
	if !found {
		// 一覧にまだ出ていない返金は、いちばん後に作られたものとして扱う。
		candidates = append(candidates, stripe.Refund{ID: target.RefundID, Amount: target.Amount, Created: math.MaxInt64})
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].Created != candidates[j].Created {
			return candidates[i].Created < candidates[j].Created
		}
		return candidates[i].ID < candidates[j].ID
	})
	for i, r := range candidates {
		if r.ID == target.RefundID {
			return i < slots
		}
	}
	return false
}
