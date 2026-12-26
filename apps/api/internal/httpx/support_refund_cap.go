package httpx

import (
	"context"
	"fmt"

	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/stripe"
)

// 継続プラン（大会サポート・対面指導）の返金額を、Stripe 上でまだ返金できる額に収める。
// coaching_payments はアプリ自身の返金（RecordCoachingRefund）しか記録しないので、
// Dashboard などで先に一部返金されていても DB の refunded_yen は 0 のまま。
// そのまま支払額の全額を返金しようとすると Stripe が金額超過で断り、tick ごとにやり直し続ける。

// stripeRefundedTotal は、失敗・取り消しを除いた返金の合計（成功・処理中・要対応を含む）。
// 返金の準備は refund_pending の前に行うので、ここに数える返金はこの精算のものではない
// （前回失敗した精算の返金は failed として除かれる）。
func stripeRefundedTotal(refunds []stripe.Refund) int32 {
	var total int32
	for _, r := range refunds {
		if r.Status == "failed" || r.Status == "canceled" {
			continue
		}
		total += int32(r.Amount)
	}
	return total
}

// capSupportRefund は、返金しようとする額を「支払額 − ほかの返金」までに抑えた額を返す。
// Stripe が未設定（開発・テスト）のときは確かめずにそのまま返す。
func (s *Server) capSupportRefund(ctx context.Context, pay db.CoachingPayment, amount int32) (int32, error) {
	if !s.stripe.Configured() || pay.PaymentIntentID == nil {
		return amount, nil
	}
	refunds, err := s.stripe.ListPaymentIntentRefunds(ctx, *pay.PaymentIntentID)
	if err != nil {
		return 0, fmt.Errorf("%w: %w", errStripe, err)
	}
	return min(amount, max(pay.AmountYen-stripeRefundedTotal(refunds), 0)), nil
}

// errSupportAlreadyRefunded は、Stripe 上で支払いがすでに全額返金されていて、返す額が残っていないこと。
var errSupportAlreadyRefunded = &ticketRuleError{"already_refunded", "Stripe ですでに全額返金されています。運営で個別に確認してください"}

// alertSupportAlreadyRefunded は、自動精算で返す額が残っていなかったことを運営へ1回だけ知らせる。
func (s *Server) alertSupportAlreadyRefunded(ctx context.Context, ct db.CoachingContract) {
	s.alertOps(ctx, "継続プランの精算で返金できる額が残っていません",
		"自動精算しようとした継続プランの支払いが、Stripe 上ですでに全額返金されていました。"+
			"アプリの記録は返金前のままです。Stripe の返金と契約の状態を確認してください。\n\ncontract: "+ct.ID.String(),
		"support-already-refunded-"+ct.ID.String())
}
