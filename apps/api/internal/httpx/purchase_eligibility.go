package httpx

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/stripe"
	"github.com/jackc/pgx/v5"
)

// 購入資格判定の全購入入口への配線（US配線 A02）。
// 判定そのものは consentlog.DecidePurchase（居住国・州・成年判定・
// 米国購入スイッチ・再判定待ち）が正本で、ここは入口共通の拒否形式と
// カード発行国条件の居住国切替だけを持つ。
// 進行中注文の履行（回答返却・返金・決済完了の確定）はここを通さない。

// purchaseEligibilityMessages は理由コードごとの利用者向け文言。
// 理由コードは GET /v1/me/residence の purchase_reason と同じ機械可読値。
var purchaseEligibilityMessages = map[string]string{
	"us_purchase_disabled":           "米国居住の方は、現在まだお申し込みいただけません",
	"residence_not_declared":         "お申し込みの前に、居住国を申告してください",
	"residence_not_supported":        "申告された居住地からはお申し込みいただけません",
	"us_territory_not_supported":     "申告された居住地からはお申し込みいただけません",
	"age_assessment_required":        "お申し込みの前に、年齢確認を完了してください",
	"residence_reassessment_pending": "居住地の変更手続きが完了するまで、お申し込みいただけません",
}

// requirePurchaseEligible は新規購入の資格を共通判定で確かめる。
// 資格不足は理由コード付きの ticketRuleError（422）で返し、入口ごとに
// writeCheckoutError でそのまま応答できる。
func (s *Server) requirePurchaseEligible(ctx context.Context, userID uuid.UUID) error {
	return s.requirePurchaseEligibleQ(ctx, s.q, userID)
}

// requirePurchaseEligibleQ は、入口が既にトランザクションとロックを持つ場合に
// その接続で判定するための形。接続プールの枯渇を避ける。
func (s *Server) requirePurchaseEligibleQ(ctx context.Context, q *db.Queries, userID uuid.UUID) error {
	decision, err := s.purchaseDecisionQ(ctx, q, userID, false)
	if err != nil {
		return err
	}
	if decision.Allowed {
		return nil
	}
	message, ok := purchaseEligibilityMessages[decision.Reason]
	if !ok {
		message = "現在お申し込みいただけません"
	}
	return &ticketRuleError{code: decision.Reason, message: message}
}

// cardCountryBlocked は、カード発行国が申告居住国の条件に合わないかを返す。
// JP申告（と、移行前からある未申告）は日本発行のみ、US申告は米国発行のみ。
// 発行国が取れないときは従来どおりブロックしない。
// 決済完了（進行中注文の履行）でだけ使い、購入資格そのものは再判定しない
// （スイッチを切っても、成立済みの決済は止めない）。
func (s *Server) cardCountryBlocked(ctx context.Context, q *db.Queries, userID *uuid.UUID, pi stripe.PaymentIntent) (bool, error) {
	if pi.CardCountry == "" {
		return false, nil
	}
	allowed := "JP"
	if userID != nil && *userID != uuid.Nil {
		row, err := q.GetProfileResidence(ctx, *userID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return false, err
		}
		if err == nil && row.Country == "US" {
			allowed = "US"
		}
	}
	return !strings.EqualFold(pi.CardCountry, allowed), nil
}

// cardCountryMessage は、居住国条件に合わないカードを断ったときの文言。
func cardCountryMessage(userCountry string) string {
	if userCountry == "US" {
		return "米国で発行されたカードでお申し込みください。"
	}
	return nonJPCardMessage
}

// residenceCountryOf は申告居住国を返す。未申告・取得失敗時は空。
// 文言の出し分け専用で、判定には使わない。
func (s *Server) residenceCountryOf(ctx context.Context, q *db.Queries, userID *uuid.UUID) string {
	if userID == nil || *userID == uuid.Nil {
		return ""
	}
	row, err := q.GetProfileResidence(ctx, *userID)
	if err != nil {
		return ""
	}
	return row.Country
}
