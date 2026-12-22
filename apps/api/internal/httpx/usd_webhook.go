package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/commerce"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/mail"
	"github.com/hinata/track-talk/apps/api/internal/stripe"
	"github.com/jackc/pgx/v5"
)

// A09: USD Checkout の Webhook 受信・永続化。署名検証は既存 stripeWebhook が
// 行い、ここは kind=commerce_us の完了・期限切れ・失敗だけを反映する。
// 完了は1トランザクションで「注文確定（paid_at・in_progress）・単位遷移・
// 依頼作成と割当・クーポン消費・容量消費」をまとめて行い、再送・順序逆転
// では二重確定しない。金額・通貨・Session が注文と合わない通知は確定せず
// エラーで返し、Stripe の再送と運営確認に委ねる（自動返金は A12）。

var errUSDWebhookMismatch = fmt.Errorf("%w: usd webhook does not match order", errWebhookPermanent)

func usdWebhookRecord(orderID, reason string, now time.Time) commerce.Record {
	key := "us-webhook:" + orderID + ":" + reason
	return commerce.Record{
		ID: key, IdempotencyKey: key, ReasonCode: reason,
		ActorKind: commerce.ActorSystem, ActorID: "stripe-webhook", At: now,
	}
}

// completeUSDCheckout は支払い成立した USD 注文を確定し、依頼を作って割り当てる。
func (s *Server) completeUSDCheckout(ctx context.Context, sess stripe.CheckoutSession) error {
	orderID := sess.Metadata["order_id"]
	if orderID == "" || sess.ClientReferenceID != orderID {
		return errUSDWebhookMismatch
	}
	if sess.PaymentStatus != "paid" || sess.PaymentIntent == "" {
		// 非同期決済の未成立。async_payment_succeeded で改めて届く。
		return nil
	}
	now := time.Now().UTC()
	var started *db.ReviewRequest
	var blocked *usdBlockedFulfillment
	language := "ja" // A11: 受付メールの言語（注文時の表示言語）
	err := s.tx(ctx, func(q *db.Queries) error {
		if err := q.LockReviewAssignment(ctx); err != nil {
			return err
		}
		row, err := q.GetUSDCheckoutForUpdate(ctx, orderID)
		if errors.Is(err, pgx.ErrNoRows) {
			return errUSDWebhookMismatch
		}
		if err != nil {
			return err
		}
		order, err := q.GetCommerceOrderForUpdate(ctx, orderID)
		if err != nil {
			return err
		}
		if row.CheckoutID == nil || *row.CheckoutID != sess.ID ||
			sess.Currency != "usd" || int64(sess.AmountTotal) != row.TotalCents ||
			sess.Livemode == order.IsTest {
			return errUSDWebhookMismatch
		}
		if order.PaidAt != nil {
			return nil // 再送・二重通知は無変化
		}
		if order.State != string(commerce.OrderUndeclared) {
			return errUSDWebhookMismatch
		}
		var app usdReviewApplication
		if err := json.Unmarshal(row.Application, &app); err != nil {
			return err
		}
		// 本体 #1988：Stripe が集めた請求先住所と、決済時点の購入資格で裏付ける。
		// 当たれば依頼を作らず、支払い済みとして記録して全額返金の経路へ回す（再送ループにしない）。
		reason, err := s.usdFulfillmentBlock(ctx, q, order, row, sess)
		if err != nil {
			return err
		}
		if reason != "" {
			blocked = &usdBlockedFulfillment{orderID: orderID, userID: order.UserID, reason: reason}
			return s.blockUSDFulfillment(ctx, q, order, row, app, sess, reason, now)
		}
		rr, err := s.createUSDReviewRequest(ctx, q, order, row, app, now)
		if err != nil {
			return err
		}
		if err := q.ClearUSCheckoutApplication(ctx, orderID); err != nil {
			return err
		}
		if _, err := q.MarkCommerceOrderPaid(ctx, db.MarkCommerceOrderPaidParams{
			OrderID: orderID, PaidAt: now,
		}); err != nil {
			return err
		}
		if err := s.captureUSDOrderRecord(ctx, q, order, row, app, sess, now); err != nil {
			return err
		}
		if _, err := transitionCommerceOrderQ(ctx, q, orderID, commerce.OrderInProgress,
			usdWebhookRecord(orderID, "payment_completed", now)); err != nil {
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
			rec := usdWebhookRecord(orderID, "unit_submitted:"+unit.UnitID, now)
			if _, err := s.transitionCommerceUnitQ(ctx, q, unit.UnitID, commerce.AwaitingAnswer, rec); err != nil {
				return err
			}
		}
		if row.CouponID != nil {
			if _, err := mutateCommerceCouponQ(ctx, q, *row.CouponID, "commit:"+orderID, "committed", 0, orderID, now,
				func(c *commerce.Coupon) error { return c.Commit(orderID, now) }); err != nil {
				return err
			}
		}
		if err := recordUSDReferral(ctx, q, order, row, now); err != nil {
			return err
		}
		if _, err := q.SetCommerceReservationStatus(ctx, db.SetCommerceReservationStatusParams{
			ReservationID: orderID, Status: "consumed",
		}); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		// 予約が期限切れでも支払い成立を優先して履行する（枠は容量集計側で
		// awaiting_answer として数えられる）。容量超過の自動返金は行わない。
		assigned, err := s.assignReview(ctx, q, rr)
		if err != nil {
			return err
		}
		started = &assigned
		language = row.Language
		return nil
	})
	if err != nil {
		return err
	}
	if blocked != nil {
		s.notifyUSDFulfillmentBlocked(ctx, *blocked)
	}
	if started != nil {
		// A11: 受付メール（orderConfirmed）。宛先は Stripe の支払い者メール、
		// 言語は注文時の表示言語。重複通知では started が nil なので送らない。
		s.sendUSEmail(ctx, sess.CustomerDetails.Email, mail.USEmailOrderConfirmed, language, "us-order-confirmed-"+orderID)
		s.sendPendingOutbox(ctx, pushOutboxBatch)
		if started.CoachID != nil {
			id := started.ID
			go s.translateReviewByID(context.WithoutCancel(ctx), id)
		}
	}
	return nil
}

// createUSDReviewRequest は保存済み申込み内容から依頼を作る。依頼 ID は注文 ID
// と同じにし、A08 で記録した特定同意・US 同意（注文 ID 付き）と突き合わせる。
// 円建て金額欄は既存の取引条件通知の土台としてコーチの円換算価格を入れ、
// 金額の正は commerce_us_checkouts のセント建て内訳とする。
func (s *Server) createUSDReviewRequest(ctx context.Context, q *db.Queries, order db.CommerceOrder, row db.CommerceUsCheckout, app usdReviewApplication, now time.Time) (db.ReviewRequest, error) {
	requestID, err := uuid.Parse(order.OrderID)
	if err != nil {
		return db.ReviewRequest{}, errUSDWebhookMismatch
	}
	coachName := ""
	if coach, err := q.GetCoachProfile(ctx, order.CoachID); err == nil {
		coachName = coach.Name
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return db.ReviewRequest{}, err
	}
	basePriceYen := int32(reviewPriceYen)
	if prices, err := s.effectiveCoachPrices(ctx, q, []uuid.UUID{order.CoachID}); err == nil {
		if quote := prices[order.CoachID].Quotes[order.Product]["JP"]; quote.Available && quote.Amount > 0 {
			basePriceYen = int32(quote.Amount)
		}
	} else {
		return db.ReviewRequest{}, err
	}
	events := app.Events
	if len(events) == 0 {
		events = []string{app.Event}
	}
	params := db.CreateReviewRequestParams{
		ID: requestID, RequesterID: order.UserID, Tier: app.Tier, Event: app.Event, Events: events,
		Focus: []string{}, DueAt: reviewDueAt(now), Status: "queued",
		RequestedCoachID: &order.CoachID, RequestedCoachName: coachName,
		BasePriceYen: basePriceYen, Plan: order.Product,
		// 動画単位（本体 #2285）のスナップショットは版2。旧形式スナップショットとスタンダードは版1。
		AnswerMinLengthVersion: 1,
	}
	if order.Product == planPremium && app.PremiumFormat == "video" {
		params.AnswerMinLengthVersion = premiumVideoFormatVersion
	}
	if order.Product == planPremium {
		params.Pb, params.GoalTime = app.PB, app.GoalTime
	} else {
		if app.Standard == nil || len(row.VideoPublicIds) != 1 {
			return db.ReviewRequest{}, errUSDWebhookMismatch
		}
		params.Focus = app.Standard.Focus
		params.Question = app.Standard.Question
		params.Pb, params.GoalTime = app.Standard.PB, app.Standard.GoalTime
		params.WindSpeed, params.BodyCondition = app.Standard.WindSpeed, app.Standard.BodyCondition
		params.FocusNote, params.SubjectDescription = app.Standard.FocusNote, app.Standard.SubjectDescription
		params.VideoPublicID = &row.VideoPublicIds[0]
	}
	rr, err := q.CreateReviewRequest(ctx, params)
	if err != nil {
		return db.ReviewRequest{}, err
	}
	if order.Product == planPremium {
		position := int16(0)
		for gi, group := range app.Groups {
			groupPosition := int16(gi + 1)
			title := ""
			if group.Title != nil {
				title = *group.Title
			}
			if err := q.CreateReviewRequestVideoGroup(ctx, db.CreateReviewRequestVideoGroupParams{
				RequestID: rr.ID, Position: groupPosition, Kind: group.Kind,
				Title: title, FocusNote: group.FocusNote,
			}); err != nil {
				return db.ReviewRequest{}, err
			}
			for _, video := range group.Videos {
				position++
				if _, err := q.CreateReviewRequestVideo(ctx, db.CreateReviewRequestVideoParams{
					RequestID: rr.ID, Position: position, GroupPosition: groupPosition,
					VideoPublicID: video.VideoPublicID, RaceTime: video.RaceTime,
					WindSpeed: video.WindSpeed, BodyCondition: video.BodyCondition,
					SubjectDescription: video.SubjectDescription,
				}); err != nil {
					return db.ReviewRequest{}, err
				}
			}
		}
	}
	return rr, nil
}

// failUSDCheckout は期限切れ・非同期失敗を反映する。成立済み注文には触らない
// （順序逆転で完了後に期限切れが届いても巻き戻さない）。クーポン・容量の
// 解放は既存 tick の失効処理と二重にならないよう tick に委ねるが、露出意図は
// ここで解放する（本体 #2179）。既にクローズ済みでも未払いの意図が残っていれば
// 解放し、再送では二重に減らない。
func (s *Server) failUSDCheckout(ctx context.Context, sess stripe.CheckoutSession) error {
	orderID := sess.Metadata["order_id"]
	if orderID == "" || sess.ClientReferenceID != orderID {
		return errUSDWebhookMismatch
	}
	return s.tx(ctx, func(q *db.Queries) error {
		row, err := q.GetUSDCheckoutForUpdate(ctx, orderID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if row.CheckoutID == nil || *row.CheckoutID != sess.ID {
			return errUSDWebhookMismatch
		}
		order, err := q.GetCommerceOrderForUpdate(ctx, orderID)
		if err != nil {
			return err
		}
		if order.PaidAt != nil {
			return nil
		}
		if err := releaseUSExposureIntent(ctx, q, orderID); err != nil {
			return err
		}
		if row.ClosedAt != nil {
			return nil
		}
		slog.Info("usd checkout closed by webhook", "order", orderID)
		return q.CloseUSDCheckout(ctx, orderID)
	})
}
