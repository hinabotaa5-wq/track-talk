package httpx

// 本体 #1988：米国の州ゲートの裏付け（Stripe 収集住所との照合・決済時の資格再判定）。
// 支払いが成立しても履行してはいけない注文は、依頼を作らず、支払い済みとして記録したうえで
// 単位を既存の USD 返金経路（unconfirmed → canceled_before_start → refund_approved）へ回す。
// 全額の返金とクーポンの戻しは runUSDRefundTick が行う。住所の値は保存・ログ・通知に出さない。

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/hinata/track-talk/apps/api/internal/commerce"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/push"
	"github.com/hinata/track-talk/apps/api/internal/stripe"
)

const (
	usdBlockBillingMismatch     = "billing_address_mismatch"
	usdBlockBillingMissing      = "billing_address_missing"
	usdBlockEligibilityChanged  = "eligibility_changed"
	usdBlockRequesterWithdrawn  = "requester_withdrawn"
	usdBlockCoachWithdrawn      = "coach_withdrawn"
	usdBlockedNoticeTitle       = "お申し込みを受け付けられませんでした"
	usdBlockedBillingNoticeBody = "お支払い情報の住所がお申し込み時の州と一致しなかったため、全額を返金します"
	usdBlockedEligibilityBody   = "お申し込みの条件が変わったため、全額を返金します"
	usdBlockedCoachGoneBody     = "選んだコーチが受付を終了したため、全額を返金します"
)

type usdBlockedFulfillment struct {
	orderID string
	userID  uuid.UUID
	reason  string
}

// usdFulfillmentBlock は、履行してはいけない理由記号（無ければ空）を返す。
// 停止・遮断の州は固定の一覧（stateSaleBlockFor：健康データ州法・税の遮断）で見る。チェックアウト後の
// 税の登録・閾値の変化（運用上の停止）では、成立した支払いの履行を止めない（既存の決まり）。
func (s *Server) usdFulfillmentBlock(ctx context.Context, q *db.Queries, order db.CommerceOrder, row db.CommerceUsCheckout, sess stripe.CheckoutSession) (string, error) {
	// 0. 本体 #1989：チェックアウト中に依頼者が退会した・コーチが退会／登録終了した場合は履行しない。
	if _, err := q.GetProfileByID(ctx, order.UserID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			slog.Warn("usd order refunded after withdrawal", "order", order.OrderID, "reason", usdBlockRequesterWithdrawn)
			return usdBlockRequesterWithdrawn, nil
		}
		return "", err
	}
	coach, err := q.GetCoachProfile(ctx, order.CoachID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	if errors.Is(err, pgx.ErrNoRows) || coach.Status == "withdrawn" || coach.Status == "ended" {
		slog.Warn("usd order refunded after withdrawal", "order", order.OrderID, "reason", usdBlockCoachWithdrawn)
		return usdBlockCoachWithdrawn, nil
	}
	// 1. Stripe 収集住所との照合（取れなければ fail-closed）。
	addr := sess.CustomerDetails.Address
	if addr == nil || strings.TrimSpace(addr.Country) == "" || strings.TrimSpace(addr.State) == "" {
		return usdBlockBillingMissing, nil
	}
	state := strings.ToUpper(strings.TrimSpace(addr.State))
	if !strings.EqualFold(strings.TrimSpace(addr.Country), "US") || state != strings.ToUpper(row.DeclaredState) ||
		stateSaleBlockFor(state) != nil {
		return usdBlockBillingMismatch, nil
	}
	// 2. 決済完了時の資格再判定（申告の変更・再判定待ち・成年判定・初回同意）。
	decision, err := s.purchaseDecisionQ(ctx, q, order.UserID, true)
	if err != nil {
		return "", err
	}
	if !decision.Allowed {
		return usdBlockEligibilityChanged, nil
	}
	country, declared, err := residenceCountryState(ctx, q, order.UserID)
	if err != nil {
		return "", err
	}
	if country != "US" || !strings.EqualFold(declared, row.DeclaredState) || stateSaleBlockFor(declared) != nil {
		return usdBlockEligibilityChanged, nil
	}
	// 進行中注文の再判定は成年判定の記録を見ないため、保存済みの生年が未成年を示す場合はここで止める（#2149）。
	if under, err := usBirthDataUnderage(ctx, q, order.UserID, declared, time.Now()); err != nil {
		return "", err
	} else if under {
		return usdBlockEligibilityChanged, nil
	}
	consented, err := hasInitialUSConsents(ctx, q, order.UserID)
	if err != nil {
		return "", err
	}
	if !consented {
		return usdBlockEligibilityChanged, nil
	}
	return "", nil
}

func usdBlockRecord(orderID, key, reason string, now time.Time) commerce.Record {
	id := "fulfillment_blocked:" + key
	return commerce.Record{
		ID: id, IdempotencyKey: id, ReasonCode: reason,
		ActorKind: commerce.ActorSystem, ActorID: "stripe-webhook", At: now,
	}
}

// blockUSDFulfillment は、支払い済みとして記録し、依頼を作らずに全額返金の経路へ回す。
// 再送は completeUSDCheckout の paid_at 判定で無変化になる。
func (s *Server) blockUSDFulfillment(ctx context.Context, q *db.Queries, order db.CommerceOrder, row db.CommerceUsCheckout, app usdReviewApplication, sess stripe.CheckoutSession, reason string, now time.Time) error {
	orderID := order.OrderID
	if err := q.ClearUSCheckoutApplication(ctx, orderID); err != nil {
		return err
	}
	if _, err := q.MarkCommerceOrderPaid(ctx, db.MarkCommerceOrderPaidParams{OrderID: orderID, PaidAt: now}); err != nil {
		return err
	}
	if err := s.captureUSDOrderRecord(ctx, q, order, row, app, sess, now); err != nil {
		return err
	}
	if _, err := transitionCommerceOrderQ(ctx, q, orderID, commerce.OrderCancelPending,
		usdBlockRecord(orderID, orderID, reason, now)); err != nil {
		return err
	}
	units, err := q.ListCommerceUnits(ctx, orderID)
	if err != nil {
		return err
	}
	for _, unit := range units {
		if unit.State != string(commerce.Unconfirmed) {
			continue
		}
		if _, err := s.transitionCommerceUnitQ(ctx, q, unit.UnitID, commerce.CanceledBeforeStart,
			usdBlockRecord(orderID, unit.UnitID, reason, now)); err != nil {
			return err
		}
		if _, err := s.transitionCommerceUnitQ(ctx, q, unit.UnitID, commerce.RefundApproved,
			usdRefundRecord(orderID, unit.UnitID, "refund_approved", now)); err != nil {
			return err
		}
	}
	// クーポンは一度確定させ、返金の確定（finalizeUSDUnitRefund）で戻す（通常の返金と同じ経路）。
	if row.CouponID != nil {
		if _, err := mutateCommerceCouponQ(ctx, q, *row.CouponID, "commit:"+orderID, "committed", 0, orderID, now,
			func(c *commerce.Coupon) error { return c.Commit(orderID, now) }); err != nil {
			return err
		}
	}
	if _, err := q.SetCommerceReservationStatus(ctx, db.SetCommerceReservationStatusParams{
		ReservationID: orderID, Status: "released",
	}); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	slog.Warn("usd fulfillment blocked", "order", orderID, "reason", reason)
	return nil
}

// notifyUSDFulfillmentBlocked は依頼者へ返金の知らせを1回送る（再送では blocked が立たない）。
// 依頼者が退会済み（requester_withdrawn を含む）なら送らない。
func (s *Server) notifyUSDFulfillmentBlocked(ctx context.Context, b usdBlockedFulfillment) {
	body := usdBlockedEligibilityBody
	switch b.reason {
	case usdBlockBillingMismatch, usdBlockBillingMissing:
		body = usdBlockedBillingNoticeBody
	case usdBlockEligibilityChanged:
	case usdBlockCoachWithdrawn:
		body = usdBlockedCoachGoneBody
	default:
		return
	}
	if _, err := s.q.GetProfileByID(ctx, b.userID); err != nil {
		return
	}
	s.notify(ctx, b.userID, notifyImportant, push.Message{
		Title: usdBlockedNoticeTitle, Body: body, URL: "/me/coaching", Tag: "usd-blocked-" + b.orderID,
	}, 24*time.Hour)
}
