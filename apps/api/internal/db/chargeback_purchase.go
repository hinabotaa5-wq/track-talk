package db

// #2186 引戻し確定後の再購入の歯止めの手書きクエリ（sqlc 生成物の外に置く）。

import (
	"context"

	"github.com/google/uuid"
)

// HasLostChargeback は、利用者の支払いに引戻しが確定（Stripe の dispute status=lost）した異議があるかを返す。
// 支払いと利用者は、添削の支払い（払った人・依頼者）、追加相談、サポート契約の支払い、取引記録（USD 注文を含む）で結ぶ。
// won・warning_closed などの確定していない／代金が戻った異議は数えない（後から won になれば自動で外れる）。
func (q *Queries) HasLostChargeback(ctx context.Context, userID uuid.UUID) (bool, error) {
	var lost bool
	err := q.db.QueryRow(ctx, `SELECT EXISTS (
 SELECT 1 FROM fraud_disputes d WHERE d.status = 'lost' AND (
  EXISTS (SELECT 1 FROM review_payments p LEFT JOIN review_requests r ON r.id = p.request_id
   WHERE p.payment_intent_id = d.payment_intent_id AND (p.payer_id = $1 OR r.requester_id = $1))
  OR EXISTS (SELECT 1 FROM coaching_consultations c WHERE c.payment_intent_id = d.payment_intent_id AND c.requester_id = $1)
  OR EXISTS (SELECT 1 FROM coaching_payments p JOIN coaching_contracts ct ON ct.id = p.contract_id
   WHERE p.payment_intent_id = d.payment_intent_id AND ct.requester_id = $1)
  OR EXISTS (SELECT 1 FROM order_records o WHERE o.user_id = $1 AND (o.payment_id = d.payment_intent_id OR o.order_id = d.order_id))
 ))`, userID).Scan(&lost)
	return lost, err
}
