package httpx

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/commerce"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/orderrecord"
	"github.com/hinata/track-talk/apps/api/internal/stripe"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// A10: 取引記録（CM-09）の捕捉配線。USD 注文の支払い成立時に order_records
// と単位配分を確定し、決済・提供・失効などのイベントを追記台帳へ記録する。
// 円換算は認識日の TTM のみを使い、月次価格レートは会計に使わない
// （orderrecord が強制する）。TTM は運営者が手動取込した三菱UFJ公表の
// 仲値（internal/ttm、Issue #1754）から供給し、適用公表日も記録する。
// 適用できる TTM が無い間は捕捉と単位配分は行い、円換算を要する
// イベントは記録せず、payment-counts の孤児検出と管理画面の
// missing_events で漏れとして可視化する。推測レートで埋めることはしない。

// TTMRateProvider は認識日の TTM（1通貨単位あたりマイクロ円）と
// 適用した公表日を返す口。既定は保存済み TTM の DB 供給（ttm_admin.go）。
type TTMRateProvider interface {
	RateMicros(ctx context.Context, currency string, at time.Time) (rateMicros int64, publishedOn time.Time, err error)
}

// captureUSDOrderRecord は支払い成立した USD 注文の取引記録を作る。
// テスト注文も記録し、A5 の集計除外は集計側で is_test を除いて行う
// （記録の有無自体は集計ではないため、漏れ検出の対象に含める）。
func (s *Server) captureUSDOrderRecord(ctx context.Context, q *db.Queries, order db.CommerceOrder, row db.CommerceUsCheckout, app usdReviewApplication, sess stripe.CheckoutSession, now time.Time) error {
	weights := []int64{1}
	if order.Product == planPremium {
		weights = weights[:0]
		for _, group := range app.Groups {
			weights = append(weights, int64(len(group.Videos)))
		}
		if app.PremiumFormat != "video" {
			weights = append(weights, 1) // 旧形式のまとめ（動画単位にまとめは無い、本体 #2285）
		}
	}
	capture := orderrecord.Capture{
		OrderID: order.OrderID, UserID: order.UserID.String(), CoachID: order.CoachID.String(),
		Product: order.Product, ContractedAt: now,
		DeclaredCountry: "US", DeclaredState: row.DeclaredState, Currency: "USD",
		PriceMinor: row.PriceCents, CouponMinor: row.CouponCents,
		TaxRateBps: row.RateBps, TaxMinor: row.TaxCents, ChargedMinor: row.TotalCents,
		PaymentID: sess.PaymentIntent, CheckoutID: sess.ID,
	}
	if row.CouponID != nil {
		capture.CouponID = *row.CouponID
	}
	// 割引の種類（紹介コード割引はクーポンなしで割引額がある。#2160）。
	var discountKind *string
	if kind, _, _, _, _, err := q.USDCheckoutDiscountSnapshot(ctx, order.OrderID); err != nil {
		return err
	} else if kind != nil {
		discountKind = kind
	} else if row.CouponID != nil {
		k := "coupon"
		discountKind = &k
	}
	capture.ReferralDiscount = discountKind != nil && *discountKind == "referral_code"
	if err := capture.Validate(); err != nil {
		return err
	}
	declaredState := row.DeclaredState
	billingState := row.BillingState
	var couponFaceCurrency *string
	if row.CouponID != nil {
		face := "USD"
		couponFaceCurrency = &face
	}
	if _, err := q.CreateOrderRecord(ctx, db.CreateOrderRecordParams{
		OrderID: capture.OrderID, UserID: order.UserID, CoachID: order.CoachID,
		Product: capture.Product, ContractedAt: capture.ContractedAt,
		DeclaredCountry: capture.DeclaredCountry, DeclaredState: &declaredState,
		Currency: capture.Currency, PriceMinor: capture.PriceMinor,
		CouponMinor: capture.CouponMinor, TaxRateBps: capture.TaxRateBps,
		TaxMinor: capture.TaxMinor, ChargedMinor: capture.ChargedMinor,
		CouponID: row.CouponID, PaymentID: &sess.PaymentIntent, CheckoutID: &sess.ID,
		Status: "paid", RetainUntil: orderrecord.RetentionUntil("US", now),
		IsTest: order.IsTest, BillingState: &billingState,
		CouponFaceCurrency: couponFaceCurrency, DiscountKind: discountKind,
	}); err != nil {
		return err
	}
	if err := q.RecordUSDOrderSource(ctx, capture.OrderID); err != nil {
		return err
	}
	units, err := orderrecord.AllocateUnits(capture.PriceMinor-capture.CouponMinor, weights)
	if err != nil {
		return err
	}
	for _, unit := range units {
		if err := q.CreateOrderRecordUnit(ctx, db.CreateOrderRecordUnitParams{
			OrderID: capture.OrderID, UnitIndex: int32(unit.Index),
			Weight: unit.Weight, AllocationMinor: unit.AllocationMinor,
		}); err != nil {
			return err
		}
	}
	_, err = s.recordOrderRecordEventQ(ctx, q, capture.OrderID, orderrecord.EventPayment,
		-1, now, "USD", capture.ChargedMinor, sess.PaymentIntent)
	return err
}

// recordOrderRecordEventQ は台帳へ1行追記する。同じ Stripe オブジェクトの
// 同種イベントは一意制約で二重記録にならない。TTM が取れない場合は記録
// せず false を返し、漏れは照合（counts）で検出する。
func (s *Server) recordOrderRecordEventQ(ctx context.Context, q *db.Queries, orderID, kind string, unitIndex int, at time.Time, currency string, amountMinor int64, stripeObjectID string) (bool, error) {
	rate := orderrecord.RateScale
	var publishedOn *time.Time
	if currency != "JPY" {
		if s.ttmRateProvider == nil {
			slog.Warn("order record event skipped: ttm provider not connected", "order", orderID, "kind", kind)
			return false, nil
		}
		var err error
		var published time.Time
		rate, published, err = s.ttmRateProvider.RateMicros(ctx, currency, at)
		if err != nil {
			slog.Warn("order record event skipped: ttm unavailable", "order", orderID, "kind", kind, "err", err)
			return false, nil
		}
		publishedOn = &published
	}
	event, err := orderrecord.NewEvent(orderID, kind, unitIndex, at, currency, amountMinor, rate, stripeObjectID)
	if err != nil {
		return false, err
	}
	params := db.RecordOrderRecordEventParams{
		OrderID: event.OrderID, Kind: event.Kind, OccurredAt: event.OccurredAt,
		Currency: event.Currency, AmountMinor: event.AmountMinor,
		TtmRateMicros: event.TTMRateMicros, RateSource: event.RateSource,
		JpyAmount: event.JPYAmount, TtmPublishedOn: publishedOn,
	}
	if unitIndex >= 0 {
		idx := int32(unitIndex)
		params.UnitIndex = &idx
	}
	if stripeObjectID != "" {
		params.StripeObjectID = &stripeObjectID
	}
	if _, err := q.RecordOrderRecordEvent(ctx, params); err != nil {
		// ON CONFLICT DO NOTHING で競合時は行が返らない。再送・二重記録は
		// 無変化で、トランザクションも壊さない（照合再実行の冪等性）。
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// recognizeOrderRecordUnitQ は単位の提供・失効を収益認識として記録する。
// 取引記録が無い注文（テスト注文・JP 注文）では何もしない。
func (s *Server) recognizeOrderRecordUnitQ(ctx context.Context, q *db.Queries, orderID, commerceUnitID string, to commerce.UnitState, at time.Time) error {
	var status, kind string
	switch to {
	case commerce.Provided:
		status, kind = "delivered", orderrecord.EventDelivery
	case commerce.Expired:
		status, kind = "expired", orderrecord.EventExpiry
	default:
		return nil
	}
	record, err := q.GetOrderRecord(ctx, orderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	units, err := q.ListOrderRecordUnits(ctx, orderID)
	if err != nil {
		return err
	}
	index, ok := orderRecordUnitIndex(commerceUnitID, orderID, len(units))
	if !ok || index >= len(units) {
		return nil
	}
	unit, err := q.RecognizeOrderRecordUnit(ctx, db.RecognizeOrderRecordUnitParams{
		OrderID: orderID, UnitIndex: int32(index), Status: status, RecognizedAt: at,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // 認識済み。再送で二重計上しない
	}
	if err != nil {
		return err
	}
	_, err = s.recordOrderRecordEventQ(ctx, q, orderID, kind, index, at, record.Currency, unit.AllocationMinor, "")
	return err
}

// orderRecordUnitIndex は commerce 単位 ID（:single / :group:N / :summary）
// を取引記録の単位番号へ写す。
func orderRecordUnitIndex(unitID, orderID string, unitCount int) (int, bool) {
	suffix := strings.TrimPrefix(unitID, orderID)
	switch {
	case suffix == ":single":
		return 0, true
	case suffix == ":summary":
		return unitCount - 1, unitCount > 0
	case strings.HasPrefix(suffix, ":group:"):
		n, err := strconv.Atoi(strings.TrimPrefix(suffix, ":group:"))
		if err != nil || n < 1 {
			return 0, false
		}
		return n - 1, true
	}
	return 0, false
}

// reconcileOrderRecord は台帳の決済・返金イベントと Stripe 明細を突き合わせ、
// 合わないオブジェクト ID を返す（記録漏れ・金額不一致の検出）。
func (s *Server) reconcileOrderRecord(ctx context.Context, orderID string, lines []orderrecord.StripeLine) ([]string, error) {
	rows, err := s.q.ListOrderRecordEvents(ctx, orderID)
	if err != nil {
		return nil, err
	}
	events := make([]orderrecord.Event, 0, len(rows))
	for _, row := range rows {
		event := orderrecord.Event{
			OrderID: row.OrderID, Kind: row.Kind, UnitIndex: -1,
			OccurredAt: row.OccurredAt, Currency: row.Currency,
			AmountMinor: row.AmountMinor, TTMRateMicros: row.TtmRateMicros,
			RateSource: row.RateSource, JPYAmount: row.JpyAmount,
		}
		if row.UnitIndex != nil {
			event.UnitIndex = int(*row.UnitIndex)
		}
		if row.StripeObjectID != nil {
			event.StripeObjectID = *row.StripeObjectID
		}
		events = append(events, event)
	}
	return orderrecord.Reconcile(events, lines), nil
}
