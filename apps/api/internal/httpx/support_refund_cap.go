package httpx

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/stripe"
)

// 継続プラン（大会サポート・対面指導）の返金額を、Stripe 上でまだ返金できる額に収める。
// 外部の返金も合算し、精算済み支払額とコーチ報酬の計算を一致させる。

var errRefundListPending = errors.New("support refund not yet confirmed in list")
var errExternalRefundPending = &ticketRuleError{"refund_in_progress", "Stripe の返金処理が完了してから再度お試しください"}

// 未確定額を成功額に含めず、失敗後に返金不足が生じないよう追加返金の準備も待つ。
func stripeRefundedTotal(refunds []stripe.Refund, paid int32) (int32, error) {
	var total int32
	for _, r := range refunds {
		switch r.Status {
		case "failed", "canceled":
			continue
		case "succeeded":
			if r.Amount <= 0 || r.Amount > int(paid-total) {
				return 0, errors.New("invalid support refund amount")
			}
			total += int32(r.Amount)
		default:
			return 0, errExternalRefundPending
		}
	}
	return total, nil
}

// capSupportRefund は、返金しようとする額を「支払額 − ほかの返金」までに抑えた額を返す。
// Stripe が未設定（開発・テスト）のときは確かめずにそのまま返す。
func (s *Server) capSupportRefund(ctx context.Context, pay db.CoachingPayment, amount int32) (int32, error) {
	if !s.stripe.Configured() || pay.PaymentIntentID == nil {
		return amount, nil
	}
	refunds, err := s.stripe.ListPaymentIntentRefunds(ctx, *pay.PaymentIntentID)
	s.alertPendingRefunds(ctx, pay, refunds)
	if err != nil {
		return 0, fmt.Errorf("%w: %w", errStripe, err)
	}
	total, err := stripeRefundedTotal(refunds, pay.AmountYen)
	if err != nil {
		return 0, err
	}
	return min(amount, pay.AmountYen-total), nil
}

// 精算だけを確定すると paid のままの支払いに報酬が付く。支払記録も同じ取引で合わせる。
func settleAlreadyRefunded(ctx context.Context, q *db.Queries, ct db.CoachingContract, pay db.CoachingPayment, reason string) error {
	if _, err := q.RecordCoachingRefund(ctx, db.RecordCoachingRefundParams{ID: pay.ID, RefundedYen: pay.AmountYen, RefundReason: reason}); err != nil {
		return err
	}
	if ct.Status == "active" || ct.Status == "suspended" {
		if _, err := q.RefundCoachingContract(ctx, ct.ID); err != nil {
			return err
		}
	}
	if err := q.DeleteUnpaidContractEarning(ctx, &ct.ID); err != nil {
		return err
	}
	if ct.FulfillmentVersion == 2 {
		if err := q.CancelInPersonSessions(ctx, ct.ID); err != nil {
			return err
		}
		return q.MarkInPersonSettled(ctx, ct.ID)
	}
	if err := q.CancelSupportCalls(ctx, ct.ID); err != nil {
		return err
	}
	return q.MarkSupportSettled(ctx, ct.ID)
}

func (s *Server) alertSupportAlreadyRefunded(ctx context.Context, ct db.CoachingContract) {
	s.alertOps(ctx, "継続プランの全額返金を確認し精算済みにしました",
		"Stripe 上の返金可能額が0円のため、追加の返金をせず精算済みにしました。返金と契約の状態を確認してください。\n\ncontract: "+ct.ID.String(),
		"support-already-refunded-"+ct.ID.String())
}

// 成功した返金が一覧に反映されるまで確定を待つ。再試行は同じ操作IDを検索する。
func (s *Server) confirmedSupportTotal(ctx context.Context, pay db.CoachingPayment, created stripe.Refund) (int32, error) {
	refunds, err := s.stripe.ListPaymentIntentRefunds(ctx, *pay.PaymentIntentID)
	s.alertPendingRefunds(ctx, pay, refunds)
	if err != nil {
		return 0, fmt.Errorf("%w: %w", errStripe, err)
	}
	for _, refund := range refunds {
		if refund.ID == created.ID && refund.Amount == created.Amount && refund.Status == "succeeded" {
			total, err := stripeRefundedTotal(refunds, pay.AmountYen)
			if err != nil {
				return 0, err
			}
			if total < int32(created.Amount) || total > pay.AmountYen {
				return 0, errors.New("invalid support refund total")
			}
			return total, nil
		}
	}
	return 0, errRefundListPending
}

func (s *Server) alertPendingRefunds(ctx context.Context, pay db.CoachingPayment, refunds []stripe.Refund) {
	if pay.ContractID == nil {
		return
	}
	contract := pay.ContractID.String()
	for _, r := range refunds {
		if (r.Status == "pending" || r.Status == "requires_action") && r.ID != "" && r.Created > 0 && s.now().Sub(time.Unix(r.Created, 0)) >= 24*time.Hour {
			s.alertOps(ctx, "返金が24時間以上未確定です", "契約: "+contract+"\n返金: "+r.ID, "support-pending-"+contract+"-"+r.ID)
		}
	}
}
