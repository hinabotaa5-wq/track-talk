package httpx

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/salestax"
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
	"us_consent_required":            "お申し込みの前に、米国向けの利用規約・プライバシーポリシーと消費者健康データプライバシーポリシーへの同意が必要です",
	"sales_tax_state_suspended":      "申告された州では、現在お申し込みを受け付けていません",
	"sales_tax_state_undetermined":   "申告された州では、現在お申し込みを受け付けていません",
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
		// 米国居住者は現行版の US 規約・プライバシー・CHDPP への同意が
		// 記録済みでなければ新規購入できない（US配線 A03。サーバ側担保）。
		// 日本居住・未申告の既存フローは変えない。
		country, state, err := residenceCountryState(ctx, q, userID)
		if err != nil {
			return err
		}
		if country == "US" {
			// sales tax 判定が済んだ州だけ販売計算を通す（US配線 A07）。
			// 未確定6州（WA・WV・CT・PA・AK・CO）は販売停止、二次情報で
			// 非課税見込みの未確定州も fail-closed で新規購入を止める。
			if code := salesTaxBlockReason(state); code != "" {
				return &ticketRuleError{code: code, message: purchaseEligibilityMessages[code]}
			}
			consented, err := hasCurrentUSConsents(ctx, q, userID)
			if err != nil {
				return err
			}
			if !consented {
				return &ticketRuleError{code: "us_consent_required", message: purchaseEligibilityMessages["us_consent_required"]}
			}
		}
		return nil
	}
	message, ok := purchaseEligibilityMessages[decision.Reason]
	if !ok {
		message = "現在お申し込みいただけません"
	}
	return &ticketRuleError{code: decision.Reason, message: message}
}

// Standard and Premium need current consent to make a new purchase, including when
// reopening checkout for an unpaid request. Fulfillment uses the terms at purchase.
func (s *Server) requireReviewPurchaseEligible(ctx context.Context, userID uuid.UUID) error {
	if err := s.requirePurchaseEligible(ctx, userID); err != nil {
		return err
	}
	q := s.q
	overseas, err := hasOverseasConsent(ctx, q, userID)
	if err != nil {
		return err
	}
	if overseas {
		documents, err := hasDocumentConsents(ctx, q, userID)
		if err != nil {
			return err
		}
		if documents {
			return nil
		}
	}
	return &ticketRuleError{code: "policy_consent_required", message: "お申し込みの前に、最新のプライバシーポリシーと国外への個人情報の提供についての説明をご確認のうえ、同意してください"}
}

// cardCountryBlocked は、日本申告と既存の未申告の支払いに従来の日本発行条件を適用する。
// 米国申告には発行国条件を適用しない。発行国が取れない場合は従来どおり通す。
// 決済完了時の確認なので、購入スイッチや新規購入資格は再判定しない。
func (s *Server) cardCountryBlocked(ctx context.Context, q *db.Queries, userID *uuid.UUID, pi stripe.PaymentIntent) (bool, error) {
	if pi.CardCountry == "" || strings.EqualFold(pi.CardCountry, "JP") {
		return false, nil
	}
	if userID == nil || *userID == uuid.Nil {
		return true, nil
	}
	row, err := q.GetProfileResidence(ctx, *userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return row.Country != "US", nil
}

// residenceCountry は申告居住国を返す。未申告は空、取得失敗はエラー
// （同意ゲートなど、素通りさせてはいけない判定で使う）。
func residenceCountry(ctx context.Context, q *db.Queries, userID uuid.UUID) (string, error) {
	country, _, err := residenceCountryState(ctx, q, userID)
	return country, err
}

// residenceCountryState は申告居住国と州を返す。未申告はどちらも空。
func residenceCountryState(ctx context.Context, q *db.Queries, userID uuid.UUID) (string, string, error) {
	row, err := q.GetProfileResidence(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	state := ""
	if row.State != nil {
		state = *row.State
	}
	return row.Country, state, nil
}

// salesTaxBlockReason は州の sales tax 判定による購入停止の理由コードを返す。
// 判定済み州は空文字。販売停止6州と未確定州を区別する（US配線 A07）。
func salesTaxBlockReason(state string) string {
	err := salestax.CheckSaleAllowed(state)
	switch {
	case err == nil:
		return ""
	case errors.Is(err, salestax.ErrStateSuspended):
		return "sales_tax_state_suspended"
	default:
		return "sales_tax_state_undetermined"
	}
}
