package httpx

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/commerce"
	"github.com/hinata/track-talk/apps/api/internal/salestax"
	"github.com/hinata/track-talk/apps/api/internal/usdcheckout"
)

// sales tax 計算の購入経路接続（US配線 A07、US-02/US-06）。
//
// 確認画面で請求先住所（州を含む）を確定してから、サーバ側で
// P（USD価格）・C（USDクーポン）・T（sales tax）・A（A=P-C+T）を計算する。
// 価格はコーチの有効価格クォート（US）、クーポンは本人の USD クーポン残高
// からサーバが決め、クライアント申告の金額は使わない。分類判定は
// salestax の判定表が正本で、判定表は差し替え可能な形を維持する。
//
// 申告州・請求先州の両方で州別停止・閾値・登録を確認する。
// ここは見積・確定計算までで、Checkout Session 作成は A08、返金実行は
// A12 の範囲。住所はこの見積りでは保存しない（注文への保持は A08/A10）。

type usTaxQuoteRequest struct {
	Plan             string `json:"plan"` // standard / premium
	RequestedCoachID string `json:"requested_coach_id"`
	UseCoupon        bool   `json:"use_coupon"`
	ReferralCode     string `json:"referral_code"`
	ReferralDiscount bool   `json:"referral_discount"`
	BillingAddress   struct {
		Name    string `json:"name"`
		Line1   string `json:"line1"`
		City    string `json:"city"`
		State   string `json:"state"`
		ZIP     string `json:"zip"`
		Country string `json:"country"`
	} `json:"billing_address"`
}

// usTaxQuote は米国居住者向けの確認画面用 P/C/T/A 見積りを返す。
// 購入スイッチの状態によらず見積り自体は返す（確認画面で州による
// 購入可否が分かるようにする）。新規購入そのものの可否は購入入口の
// requirePurchaseEligible がサーバ側で担保する。
func (s *Server) usTaxQuote(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	var in usTaxQuoteRequest
	if DecodeJSON(r, &in) != nil {
		Error(w, http.StatusBadRequest, "validation_error", "入力内容を確認してください")
		return
	}
	plan := strings.TrimSpace(in.Plan)
	if plan == "" {
		plan = coachPlanStandard
	}
	if !validCoachPlan(plan) {
		FieldError(w, map[string]string{"plan": "プランを選び直してください"})
		return
	}
	coachID, err := uuid.Parse(strings.TrimSpace(in.RequestedCoachID))
	if err != nil || coachID == uuid.Nil {
		FieldError(w, map[string]string{"requested_coach_id": "コーチを選んでください"})
		return
	}
	// 公開していないコーチの価格・税額を出さない（穴調査 1-3、本体 #2060）。
	if public, err := s.coachIsPublic(r.Context(), coachID); err != nil {
		MapDBError(w, err)
		return
	} else if !public {
		publicCoachNotFound(w)
		return
	}
	country, declaredState, err := residenceCountryState(r.Context(), s.q, p.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if country != "US" {
		Error(w, http.StatusUnprocessableEntity, "residence_not_us", "米国居住の方のみご利用いただけます")
		return
	}
	addr := salestax.Address{
		Name:    in.BillingAddress.Name,
		Line1:   in.BillingAddress.Line1,
		City:    in.BillingAddress.City,
		State:   strings.ToUpper(strings.TrimSpace(in.BillingAddress.State)),
		ZIP:     strings.TrimSpace(in.BillingAddress.ZIP),
		Country: strings.ToUpper(strings.TrimSpace(in.BillingAddress.Country)),
	}
	if addr.Country == "" {
		addr.Country = "US"
	}
	if err := addr.Validate(); err != nil {
		Error(w, http.StatusUnprocessableEntity, "billing_address_invalid", "請求先住所を確認してください")
		return
	}
	if declaredState != addr.State {
		if _, err := purchaseState(r.Context(), s.q, declaredState); err != nil {
			writeSalesTaxQuoteError(w, err)
			return
		}
	}
	collect, err := purchaseState(r.Context(), s.q, addr.State)
	if err != nil {
		writeSalesTaxQuoteError(w, err)
		return
	}
	prices, err := s.effectiveCoachPrices(r.Context(), s.q, []uuid.UUID{coachID})
	if err != nil {
		MapDBError(w, err)
		return
	}
	quote := prices[coachID].Quotes[plan]["US"]
	if !quote.Available || quote.Currency != "USD" || quote.Amount <= 0 {
		Error(w, http.StatusUnprocessableEntity, "price_unconfirmed", "価格未確定のため、このコーチには申し込めません")
		return
	}
	couponCents := int64(0)
	couponID := ""
	if in.UseCoupon && in.ReferralDiscount {
		writeCheckoutError(w, stackingError())
		return
	}
	if in.ReferralDiscount {
		if _, _, err := resolveReferralDiscount(r.Context(), s.q, p.ID, in.ReferralCode); err != nil {
			writeCheckoutError(w, err)
			return
		}
		couponCents = quote.Amount * int64(referralDiscountPercent) / 100
	}
	if in.UseCoupon {
		est, found, err := s.estimateUSCoupon(r, p.ID, quote.Amount)
		if err != nil {
			MapDBError(w, err)
			return
		}
		if !found {
			Error(w, http.StatusUnprocessableEntity, "coupon_unavailable", "使えるクーポンがありません。別のお支払い方法を選んでください。")
			return
		}
		couponCents = est.DiscountMinor
		couponID = est.CouponID
	}
	taxQuote, err := salestax.Calculate(quote.Amount, couponCents, addr, collect, s.salesTaxRateProvider)
	if err != nil {
		writeSalesTaxQuoteError(w, err)
		return
	}
	out := map[string]any{
		"currency":       "USD",
		"state":          taxQuote.State,
		"classification": string(taxQuote.Classification),
		"price_cents":    taxQuote.PriceCents,
		"coupon_cents":   taxQuote.CouponCents,
		"tax_cents":      taxQuote.TaxCents,
		"total_cents":    taxQuote.TotalCents,
		"rate_bps":       taxQuote.RateBps,
		"purchasable":    true,
	}
	if couponID != "" {
		out["coupon_id"] = couponID
	}
	JSON(w, http.StatusOK, out)
}

// estimateUSCoupon は本人の USD クーポンから、割引額が最大の1枚（同額なら期限が早いもの）の
// 割引 C を見積もる。確保（30分仮確保）は Checkout 作成時（A08）に行い、
// ここでは残高を動かさない。JPY クーポンは USD 注文に使えない。
func (s *Server) estimateUSCoupon(r *http.Request, ownerID uuid.UUID, priceCents int64) (commerce.Estimate, bool, error) {
	_ = s.activateReferralGrants(r.Context(), ownerID)
	coupons, err := s.listCommerceCoupons(r.Context(), ownerID, commerce.CurrencyUSD)
	if err != nil {
		return commerce.Estimate{}, false, err
	}
	offset, err := s.q.ReferralOffsetBalance(r.Context(), ownerID, "USD")
	if err != nil {
		return commerce.Estimate{}, false, err
	}
	now := time.Now()
	var best commerce.Estimate
	var expiry time.Time
	for _, coupon := range coupons {
		est, err := coupon.EstimateUse(ownerID.String(), commerce.CurrencyUSD, priceCents, false, now)
		if err == nil {
			// 相殺残高を差し引いた実割引額で見積もる（#2088）。
			est.DiscountMinor -= min(offset, est.DiscountMinor)
		}
		effective := coupon.EffectiveExpiry(now)
		if err == nil && (best.CouponID == "" || est.DiscountMinor > best.DiscountMinor ||
			(est.DiscountMinor == best.DiscountMinor && !effective.IsZero() && (expiry.IsZero() || effective.Before(expiry)))) {
			best, expiry = est, effective
		}
	}
	return best, best.CouponID != "", nil
}

func writeSalesTaxQuoteError(w http.ResponseWriter, err error) {
	var block *stateSaleBlock
	switch {
	case errors.As(err, &block):
		block.write(w)
	case errors.Is(err, salestax.ErrStateSuspended):
		Error(w, http.StatusUnprocessableEntity, "sales_tax_state_suspended", purchaseEligibilityMessages["sales_tax_state_suspended"])
	case errors.Is(err, salestax.ErrUndeterminedState):
		Error(w, http.StatusUnprocessableEntity, "sales_tax_state_undetermined", purchaseEligibilityMessages["sales_tax_state_undetermined"])
	case errors.Is(err, salestax.ErrInvalidAddress):
		Error(w, http.StatusUnprocessableEntity, "billing_address_invalid", "請求先住所を確認してください")
	case errors.Is(err, salestax.ErrRateRequired):
		// 買主課税州で税率取得口が未接続の間は、税額0で通さず明示する。
		Error(w, http.StatusServiceUnavailable, "sales_tax_rate_unavailable", "税額を計算できないため、現在お申し込みいただけません")
	default:
		Error(w, http.StatusServiceUnavailable, "sales_tax_unavailable", "税額を計算できないため、現在お申し込みいただけません")
	}
}

// usdQuoteFromSalesTax は確認画面で確定した P/C/T/A を、USD Checkout
// （A08）がそのまま請求する内訳へ変換する。表示額＝請求額とし、
// Checkout 側で再計算しない（usdcheckout の前提）。
func usdQuoteFromSalesTax(q salestax.Quote) (usdcheckout.Quote, error) {
	out := usdcheckout.Quote{
		PriceCents:  q.PriceCents,
		CouponCents: q.CouponCents,
		TaxCents:    q.TaxCents,
		TotalCents:  q.TotalCents,
	}
	if err := out.Validate(); err != nil {
		return usdcheckout.Quote{}, err
	}
	if err := q.EnsureChargeMatches(out.TotalCents); err != nil {
		return usdcheckout.Quote{}, err
	}
	return out, nil
}

// salesTaxRefundLedger は確定した P/C/T/A から、返金時の税比例調整
// （Tk_prop = min(T, round-half-up(T*Gcum/P))）を含む返金台帳を作る。
// 返金実行アダプタ（A12）はこの台帳へ差分を適用し、現金返金・クーポン
// 復元・税調整の内訳を受け取る。
func salesTaxRefundLedger(q salestax.Quote) (commerce.RefundLedger, error) {
	return commerce.NewRefundLedger(commerce.OrderAmounts{
		Currency: "USD",
		Price:    q.PriceCents,
		Coupon:   q.CouponCents,
		Tax:      q.TaxCents,
	}, commerce.USTaxAdjuster{})
}
