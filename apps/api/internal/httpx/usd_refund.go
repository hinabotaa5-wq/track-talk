package httpx

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/commerce"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/mail"
	"github.com/hinata/track-talk/apps/api/internal/orderrecord"
	"github.com/hinata/track-talk/apps/api/internal/stripe"
	"github.com/jackc/pgx/v5"
)

// A12: USD 返金の実行アダプタ。判定は commerce.RefundLedger（CM-06）に委ね、
// ここは「単位ごとの返金確定を Stripe 返金・クーポン戻し・税預り金取崩し・
// 取引記録イベント・単位遷移へ原子的に反映する」配線だけを担う。
// 金額はセント建て整数のまま扱い、返金時レートで再換算しない。
// JPY 返金（captured_refund.go）の経路は変更しない。
//
// 冪等性: 返金イベント ID は単位 ID から決定的に作り、A17 の実行台帳
// （admitFraudRefund）が同一イベントの二重実行と累計上限（請求額 A）を
// 保証する。Stripe へは同じ冪等キーで送るため、失敗後の再試行（tick）でも
// 二重返金にならない。異議申し立て中は admit が止める（凍結）。

func usdRefundEventID(unitID string) string { return "usd-refund:" + unitID }

func usdRefundRecord(orderID, unitID, reason string, now time.Time) commerce.Record {
	key := "us-refund:" + unitID + ":" + reason
	return commerce.Record{
		ID: key, IdempotencyKey: key, ReasonCode: reason,
		ActorKind: commerce.ActorSystem, ActorID: "usd-refund", At: now,
	}
}

type usdRefundPlan struct {
	orderID   string
	unitID    string
	unitIndex int
	paymentID string
	couponID  string
	// checkoutID は返金完了メールの宛先（支払い者メール）を引くための Checkout Session。
	checkoutID string
	language   string
	inc        commerce.RefundIncrement
	fully      bool
}

// planUSDUnitRefund は返金差分を計算する。既に返金済みの単位の粗配分合計を
// 累積 Gcum として台帳を復元し、対象単位の粗配分を差分として適用する。
// 対象が返金済みなら done=true。
func (s *Server) planUSDUnitRefund(ctx context.Context, q *db.Queries, orderID, unitID string) (plan usdRefundPlan, done bool, err error) {
	row, err := q.GetUSDCheckoutForUpdate(ctx, orderID)
	if err != nil {
		return plan, false, err
	}
	order, err := q.GetCommerceOrderForUpdate(ctx, orderID)
	if err != nil {
		return plan, false, err
	}
	if order.PaidAt == nil {
		return plan, false, commerce.ErrConflict
	}
	record, err := q.GetOrderRecord(ctx, orderID)
	if err != nil {
		return plan, false, err
	}
	if record.PaymentID == nil || *record.PaymentID == "" {
		return plan, false, commerce.ErrConflict
	}
	units, err := q.ListCommerceUnits(ctx, orderID)
	if err != nil {
		return plan, false, err
	}
	recordUnits, err := q.ListOrderRecordUnits(ctx, orderID)
	if err != nil {
		return plan, false, err
	}
	if len(units) == 0 || len(units) != len(recordUnits) {
		return plan, false, commerce.ErrConflict
	}
	weights := make([]int64, len(recordUnits))
	for i, ru := range recordUnits {
		weights[i] = ru.Weight
	}
	gross, err := commerce.GrossAllocations(row.PriceCents, weights)
	if err != nil {
		return plan, false, err
	}
	ledger, err := commerce.NewRefundLedger(commerce.OrderAmounts{
		Currency: "USD", Price: row.PriceCents, Coupon: row.CouponCents, Tax: row.TaxCents,
	}, commerce.USTaxAdjuster{})
	if err != nil {
		return plan, false, err
	}
	var priorGross int64
	target := -1
	for i, u := range units {
		if u.UnitID == unitID {
			target = i
			continue
		}
		if u.State == string(commerce.Refunded) {
			priorGross += gross[i]
		}
	}
	if target < 0 {
		return plan, false, commerce.ErrConflict
	}
	switch commerce.UnitState(units[target].State) {
	case commerce.Refunded:
		return plan, true, nil
	case commerce.CanceledBeforeStart, commerce.Unfulfilled, commerce.RefundApproved:
	default:
		return plan, false, commerce.ErrConflict
	}
	if priorGross > 0 {
		ledger, _, err = ledger.Apply("prior-refunded-units", priorGross)
		if err != nil {
			return plan, false, err
		}
	}
	ledger, inc, err := ledger.Apply(usdRefundEventID(unitID), gross[target])
	if err != nil {
		return plan, false, err
	}
	plan = usdRefundPlan{
		orderID: orderID, unitID: unitID, unitIndex: target,
		paymentID: *record.PaymentID, language: row.Language,
		inc: inc, fully: ledger.FullyRefunded(),
	}
	if row.CheckoutID != nil {
		plan.checkoutID = *row.CheckoutID
	}
	if row.CouponID != nil {
		plan.couponID = *row.CouponID
	}
	return plan, false, nil
}

// executeUSDUnitRefund は返金待ち単位1件の返金を実行する。
// 順序: 承認遷移と実行台帳への記録（tx）→ Stripe 返金（冪等キー）→
// 確定（tx: 単位 refunded・クーポン戻し・取引記録イベント・注文状態）。
// Stripe 失敗時は承認済みのまま残り、tick の再試行で同じ冪等キーで再送する。
func (s *Server) executeUSDUnitRefund(ctx context.Context, orderID, unitID string) error {
	now := time.Now().UTC()
	var plan usdRefundPlan
	done := false
	err := s.tx(ctx, func(q *db.Queries) error {
		var err error
		plan, done, err = s.planUSDUnitRefund(ctx, q, orderID, unitID)
		if err != nil || done {
			return err
		}
		unit, err := q.GetCommerceUnitForUpdate(ctx, unitID)
		if err != nil {
			return err
		}
		if commerce.UnitState(unit.State) != commerce.RefundApproved {
			if _, err := s.transitionCommerceUnitQ(ctx, q, unitID, commerce.RefundApproved,
				usdRefundRecord(orderID, unitID, "refund_approved", now)); err != nil {
				return err
			}
		}
		// A17 実行台帳: 異議中は凍結、累計現金は請求額 A を超えない。
		// 同一イベントの再送は admitted=false（既に記録済み）で、Stripe 側の
		// 冪等キーと合わせて二重返金にならない。
		_, err = admitFraudRefund(ctx, q, orderID, usdRefundEventID(unitID), plan.inc.Cash)
		return err
	})
	if err != nil || done {
		return err
	}
	refundID := ""
	if plan.inc.Cash > 0 {
		if !s.stripe.Configured() {
			return errors.New("usd refund: stripe not configured")
		}
		remote, err := s.stripe.CreateRefund(ctx, plan.paymentID, int(plan.inc.Cash), usdRefundEventID(unitID))
		if err != nil {
			return err
		}
		if remote.Status == "failed" || remote.Status == "canceled" {
			return errors.New("usd refund: stripe refund " + remote.Status)
		}
		refundID = remote.ID
	}
	transitioned, err := s.finalizeUSDUnitRefund(ctx, plan, refundID, now)
	if err != nil {
		return err
	}
	if transitioned {
		// A11: 返金完了メール（refundIssued）。宛先と言語は注文受付メールと同じ
		// （Stripe の支払い者メール・注文時の表示言語）。送信失敗で返金を巻き戻さない。
		s.notifyUSDRefundIssuedForPlan(ctx, plan)
	}
	return nil
}

// finalizeUSDUnitRefund は Stripe 返金成立後の確定を1トランザクションで行う。
// 再送では単位が refunded 済みのため無変化で、transitioned=false を返す
// （返金完了メールを二重に送らないため）。
func (s *Server) finalizeUSDUnitRefund(ctx context.Context, plan usdRefundPlan, refundID string, now time.Time) (bool, error) {
	transitioned := false
	err := s.txRaw(ctx, func(q *db.Queries, tx pgx.Tx) error {
		unit, err := q.GetCommerceUnitForUpdate(ctx, plan.unitID)
		if err != nil {
			return err
		}
		if commerce.UnitState(unit.State) == commerce.Refunded {
			return nil
		}
		transitioned = true
		if _, err := s.transitionCommerceUnitQ(ctx, q, plan.unitID, commerce.Refunded,
			usdRefundRecord(plan.orderID, plan.unitID, "refund_executed", now)); err != nil {
			return err
		}
		// 実際にクーポン残高（率クーポンは使用1回）を戻した額。coupon_return はこの額だけ記録する（#2152）。
		var couponReturned int64
		if plan.inc.CouponRestore > 0 && plan.couponID != "" {
			// 起点返金で解消済みのペアのクーポンは、戻る場面でも復活させず取り消す（#1961）。
			dissolved, err := commerceCouponPairDissolved(ctx, q, plan.couponID)
			if err != nil {
				return err
			}
			if dissolved {
				if _, err := mutateCommerceCouponQ(ctx, q, plan.couponID,
					"origin-void-restore:"+usdRefundEventID(plan.unitID), "canceled", 0, "", now,
					func(c *commerce.Coupon) error {
						if c.Status == commerce.CouponExpired || c.Status == commerce.CouponCanceled {
							return nil
						}
						c.Status = commerce.CouponCanceled
						c.BalanceMinor = 0
						c.ReservedMinor = 0
						c.ReservationID, c.ReservedOrderID = "", ""
						c.ReservationEndsAt = time.Time{}
						return nil
					}); err != nil {
					return err
				}
			} else if _, err := mutateCommerceCouponQ(ctx, q, plan.couponID,
				"restore:"+usdRefundEventID(plan.unitID), "restored", plan.inc.CouponRestore, "", now,
				func(c *commerce.Coupon) error {
					// Percentage coupons have no divisible balance. Restore one use
					// only when the whole order is refunded and still owns that use.
					if c.Terms.DiscountPercent != nil && (!plan.fully || c.ReservedOrderID != plan.orderID) {
						return nil
					}
					before := c.BalanceMinor
					if err := c.RestoreOffset(plan.inc.CouponRestore, now); err != nil {
						return err
					}
					couponReturned = plan.inc.CouponRestore
					if c.Terms.DiscountPercent == nil {
						couponReturned = c.BalanceMinor - before
					}
					return nil
				}); err != nil {
				// 期限切れクーポンは復活させない（判定層が失効として確定する）。
				// それ以外は確定を止めて再試行に委ねる。
				if !errors.Is(err, commerce.ErrCouponExpired) {
					return err
				}
				slog.Warn("usd refund: coupon restore expired", "order", plan.orderID)
			}
		}
		// 取引記録（A10）: 現金返金・クーポン戻し・税預り金取崩しを追記する。
		// TTM 未接続時は記録されず counts 照合で漏れとして可視化される（A10 方針）。
		if plan.inc.Cash > 0 {
			if _, err := s.recordOrderRecordEventQ(ctx, q, plan.orderID, orderrecord.EventRefund,
				plan.unitIndex, now, "USD", plan.inc.Cash, refundID); err != nil {
				return err
			}
		}
		if couponReturned > 0 {
			if _, err := s.recordOrderRecordEventQ(ctx, q, plan.orderID, orderrecord.EventCouponReturn,
				plan.unitIndex, now, "USD", couponReturned, ""); err != nil {
				return err
			}
		}
		if plan.inc.Tax > 0 {
			if _, err := s.recordOrderRecordEventQ(ctx, q, plan.orderID, orderrecord.EventTaxAdjustment,
				plan.unitIndex, now, "USD", plan.inc.Tax, ""); err != nil {
				return err
			}
		}
		// 単位の返金状態・時刻を台帳へ反映する（#1754 前受残高導出）。
		// 取引記録が無い注文では ErrNoRows で無変化。
		if _, err := q.RefundOrderRecordUnit(ctx, db.RefundOrderRecordUnitParams{
			OrderID: plan.orderID, UnitIndex: int32(plan.unitIndex), RefundedAt: now,
		}); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		status := "partially_refunded"
		if plan.fully {
			status = "refunded"
		}
		if _, err := q.UpdateOrderRecordStatus(ctx, db.UpdateOrderRecordStatusParams{
			OrderID: plan.orderID, Status: status,
		}); err != nil {
			return err
		}
		key := "refund:" + refundID
		if refundID == "" {
			key = usdRefundEventID(plan.unitID)
		}
		recordUSDRewardEvent(ctx, tx, usdRewardEvent{key: key, order: plan.orderID, unit: plan.unitID, kind: "unit", cash: plan.inc.Cash})
		// 起点注文の全額返金が確定したら、紹介の周と未使用特典を取り消す（#1961）。
		// 部分返金（単位単位）では取り消さない。
		if plan.fully {
			// #2088: この注文で付与された grant を取り消し（使用済みは相殺記録）、
			// クーポン購入で差し引いた相殺残高を戻す。
			if err := q.CancelReferralGrantBySource(ctx, "order:"+plan.orderID, "refund"); err != nil {
				return err
			}
			if kind, _, _, off, _, err := q.USDCheckoutDiscountSnapshot(ctx, plan.orderID); err == nil &&
				kind != nil && *kind == "coupon" && off > 0 {
				if order, err := q.GetCommerceOrder(ctx, plan.orderID); err == nil {
					if _, err := q.ReferralOffsetApply(ctx, order.UserID, "USD", off, "offset_restore", "offset-restore:"+plan.orderID); err != nil {
						return err
					}
				}
			}
			return q.VoidReferralOriginOrder(ctx, plan.orderID)
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	slog.Info("usd refund executed", "order", plan.orderID, "unit", plan.unitID,
		"cash_cents", plan.inc.Cash, "coupon_cents", plan.inc.CouponRestore, "tax_cents", plan.inc.Tax)
	return transitioned, nil
}

// runUSDRefundTick は返金待ち単位を拾って実行する（commerce tick から呼ぶ）。
// 失敗は単位ごとにログへ残し、次回 tick で再試行する（未処理検知を兼ねる）。
func (s *Server) runUSDRefundTick(ctx context.Context) int {
	units, err := s.q.ListCommerceRefundAwaitingUnits(ctx)
	if err != nil {
		slog.Error("usd refund tick list", "err", err)
		return 0
	}
	executed := 0
	for _, unit := range units {
		if err := s.executeUSDUnitRefund(ctx, unit.OrderID, unit.UnitID); err != nil {
			slog.Warn("usd refund tick", "order", unit.OrderID, "unit", unit.UnitID, "err", err)
			continue
		}
		executed++
	}
	return executed
}

// syncUSDRefund は Stripe の USD 返金1件をアプリの USD 返金の記録と突き合わせる。
// アプリが実行した返金は finalize 済みのはずで、記録と合わない返金は
// 未処理として false を返し、日次照合の検知（alertUnknownRefund）に残す。
// 照合は見覚えのない返金の検知と同じ knownUSDRefund（返金単位、本体 #2346）。
func (s *Server) syncUSDRefund(ctx context.Context, remote stripe.Refund) (bool, error) {
	if remote.Currency != "usd" || remote.PaymentIntent == "" || remote.ID == "" {
		return false, nil
	}
	known, err := s.knownUSDRefund(ctx, refundNotice{
		RefundID: remote.ID, PaymentIntent: remote.PaymentIntent, Amount: remote.Amount, Currency: remote.Currency,
	})
	if remote.Status == "failed" || remote.Status == "canceled" {
		// #2446: pending の段階で確定して報酬を減らした返金（または成功後に失敗した
		// 外部返金）が失敗に終わったら、その減額を戻す。見覚えの判定とは独立に行う。
		if saveErr := s.txRaw(ctx, func(_ *db.Queries, tx pgx.Tx) error {
			revertFailedUSDRewardEvent(ctx, tx, remote.ID)
			return nil
		}); saveErr != nil {
			logRewardLoss("", "", "commit_error")
		}
	}
	if err == nil && !known && remote.Status == "succeeded" && remote.Amount > 0 {
		if saveErr := s.txRaw(ctx, func(_ *db.Queries, tx pgx.Tx) error {
			recordUSDRewardEvent(ctx, tx, usdRewardEvent{key: "refund:" + remote.ID, payment: remote.PaymentIntent, kind: "refund", cash: int64(remote.Amount)})
			return nil
		}); saveErr != nil {
			logRewardLoss("", "", "commit_error")
		}
	}
	return known, err
}

// notifyUSDRefundIssuedForPlan は返金完了メール（A11 refundIssued）を送る。
// 宛先は注文受付メール（usd_webhook.go）と同じ Stripe の支払い者メールで、
// Checkout Session から引く。引けない場合は送らず、ログに残す
// （返金そのものは確定済みで、巻き戻さない）。
func (s *Server) notifyUSDRefundIssuedForPlan(ctx context.Context, plan usdRefundPlan) {
	if plan.checkoutID == "" || !s.stripe.Configured() {
		slog.Warn("us refund email: no checkout session", "order", plan.orderID)
		return
	}
	sess, err := s.stripe.GetCheckoutSession(ctx, plan.checkoutID)
	if err != nil {
		slog.Warn("us refund email: checkout session lookup", "order", plan.orderID, "err", err)
		return
	}
	if sess.CustomerDetails.Email == "" {
		slog.Warn("us refund email: no customer email", "order", plan.orderID)
		return
	}
	// 冪等キーは単位ごと。プレミアム等で単位ごとに返金が分かれても、各返金の
	// 完了メールが前の単位のキーで抑止されないようにする。
	s.sendUSEmail(ctx, sess.CustomerDetails.Email, mail.USEmailRefundIssued, plan.language,
		"us-refund-issued-"+plan.orderID+"-"+plan.unitID)
}
