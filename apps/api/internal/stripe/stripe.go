// Package stripe は、パーソナル指導の支払いに使う Stripe の API のうち、必要なものだけを呼ぶ。
// Checkout（支払い画面）を作る、返金する、Webhook の署名を確かめる、の3つ。
package stripe

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const defaultAPIBase = "https://api.stripe.com"

// Webhook の署名の時刻がこれより古いものは受け付けない（Stripe の既定と同じ5分）。
const webhookTolerance = 5 * time.Minute

var (
	ErrNotConfigured = errors.New("stripe not configured")
	ErrBadSignature  = errors.New("stripe webhook signature invalid")
)

// CheckoutFallbackAPIVersion は、版が未設定のときに支払い方法を絞った支払い画面の作成だけに付ける版。
// payment_method_types を受け付ける Dahlia 世代で、本番の STRIPE_API_VERSION と同じ値。
const CheckoutFallbackAPIVersion = "2026-08-26.dahlia"

type Client struct {
	Secret  string
	APIBase string
	// APIVersion を入れると Stripe-Version ヘッダーで API のバージョンを固定する。空ならアカウントの既定。
	APIVersion string
	HTTP       *http.Client
	// RetryDelay は、一時的な失敗のあとの最初の待ち時間(2回目はその2倍)。空なら400ms。
	RetryDelay time.Duration
}

// 同じ Idempotency-Key で送る POST は、一時的な失敗(通信エラー・429・5xx)をこの回数まで試す。
const maxAttempts = 3

// Configured は、秘密鍵が設定されているか。設定されていなければ支払いなしのデモ版として動く。
func (c Client) Configured() bool { return c.Secret != "" }

func (c Client) base() string {
	if c.APIBase != "" {
		return strings.TrimRight(c.APIBase, "/")
	}
	return defaultAPIBase
}

func (c Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 20 * time.Second}
}

// APIError は、Stripe が 2xx 以外を返したとき。
type APIError struct {
	Status  int
	Type    string
	Code    string
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("stripe: %d %s %s: %s", e.Status, e.Type, e.Code, e.Message)
}

// post は、フォーム形式で POST する。同じ idempotencyKey で送り直すと、Stripe は前と同じ結果を返す。
// idempotencyKey がある POST は、一時的な失敗(通信エラー・429・5xx)なら間を置いて送り直す(重複して課金されない)。
func (c Client) post(ctx context.Context, path string, form url.Values, idempotencyKey string, out any) error {
	if !c.Configured() {
		return ErrNotConfigured
	}
	attempts := 1
	if idempotencyKey != "" {
		attempts = maxAttempts
	}
	delay := c.RetryDelay
	if delay <= 0 {
		delay = 400 * time.Millisecond
	}
	var err error
	for i := 0; i < attempts; i++ {
		if i > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay << (i - 1)):
			}
		}
		err = c.postOnce(ctx, path, form, idempotencyKey, out)
		if err == nil || !retryable(ctx, err) {
			return err
		}
	}
	return err
}

// get は、読み取り専用の GET を送る。一時的な失敗(通信エラー・429・5xx)は
// POST と同じく間を置いて送り直す。読み取りなので重複の心配はない。
// webhook 処理中の読み直しが一過性エラーで即500にならないようにする。
func (c Client) get(ctx context.Context, path string, out any) error {
	if !c.Configured() {
		return ErrNotConfigured
	}
	delay := c.RetryDelay
	if delay <= 0 {
		delay = 400 * time.Millisecond
	}
	var err error
	for i := 0; i < maxAttempts; i++ {
		if i > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay << (i - 1)):
			}
		}
		var req *http.Request
		req, err = http.NewRequestWithContext(ctx, http.MethodGet, c.base()+path, nil)
		if err != nil {
			return err
		}
		req.SetBasicAuth(c.Secret, "")
		err = c.do(req, out)
		if err == nil || !retryable(ctx, err) {
			return err
		}
	}
	return err
}

func (c Client) postOnce(ctx context.Context, path string, form url.Values, idempotencyKey string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base()+path, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.SetBasicAuth(c.Secret, "")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", idempotencyKey)
	}
	return c.do(req, out)
}

// retryable は、送り直して良い失敗か。呼んだ側が止めた(ctx)ときと、Stripe が断った 4xx は送り直さない。
func retryable(ctx context.Context, err error) bool {
	if ctx.Err() != nil {
		return false
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.Status == http.StatusTooManyRequests || apiErr.Status >= 500
	}
	return true
}

// do は、リクエストを送って JSON を out に読む。2xx 以外は APIError。
func (c Client) do(req *http.Request, out any) error {
	if c.APIVersion != "" {
		req.Header.Set("Stripe-Version", c.APIVersion)
	}
	res, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return err
	}
	if res.StatusCode/100 != 2 {
		var e struct {
			Error struct {
				Type    string `json:"type"`
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(body, &e)
		return &APIError{Status: res.StatusCode, Type: e.Error.Type, Code: e.Error.Code, Message: e.Error.Message}
	}
	return json.Unmarshal(body, out)
}

type CheckoutParams struct {
	// 商品名として支払い画面に出る。
	Name       string
	AmountYen  int
	SuccessURL string
	CancelURL  string
	// 支払いの行の ID。Webhook で支払いを探すのに使う。
	Reference string
	Metadata  map[string]string
	ExpiresAt time.Time
	// 同じ値で送り直しても、支払い画面は1つしか作られない。
	IdempotencyKey string
	// 空なら、ダッシュボードで有効にした支払い方法が出る。
	PaymentMethodTypes []string
	// true なら仮押さえだけして、あとで CapturePaymentIntent で確定する（カードだけ）。
	CaptureManual bool
	// Locale は支払い画面の言語（"ja" / "en"。英語化 R-22）。空なら ja。
	Locale string
	// CustomerEmail は連絡先メールの事前入力（本体 #2283）。空なら付けない。
	// USD で Customer を付けるときはそちらが連絡先を持つので、併用しない。
	CustomerEmail string
	// USD is set only on the USD Checkout path. Amount is in USD cents.
	USD *USDCheckoutParams
}

type USDCheckoutParams struct {
	AmountCents         int64
	Locale              string
	RequestThreeDSecure string
	// Customer は確認画面の請求先住所を配送先として持たせた Customer（本体 #2248）。
	// ホスト型 Checkout には請求先住所を直接渡すパラメータが無いため、配送先欄を事前入力させ、
	// 請求先は「配送先と同じ」で通るようにする。空なら付けない。
	// 公式: https://docs.stripe.com/payments/existing-customers
	Customer string
}

// USCustomerAddress は、米国購入の確認画面で入力された請求先住所（本体 #2248）。
// Stripe の Customer にだけ渡し、自前の DB・ログ・通知には出さない。
type USCustomerAddress struct {
	// Email は連絡先メールの事前入力（本体 #2283）。空なら付けない。
	Email      string
	Name       string
	Line1      string
	City       string
	State      string
	PostalCode string
}

type Customer struct {
	ID string `json:"id"`
}

// CreateUSCheckoutCustomer は、米国購入の Checkout 用に、請求先住所を住所・配送先として持つ Customer を作る（本体 #2248）。
// 同じ注文の再送では同じ Idempotency-Key で送り、Customer を増やさない。
// 公式: https://docs.stripe.com/api/customers/create
func (c Client) CreateUSCheckoutCustomer(ctx context.Context, addr USCustomerAddress, metadata map[string]string, idempotencyKey string) (Customer, error) {
	form := url.Values{}
	form.Set("name", addr.Name)
	if addr.Email != "" {
		form.Set("email", addr.Email)
	}
	for _, prefix := range []string{"address", "shipping[address]"} {
		form.Set(prefix+"[line1]", addr.Line1)
		form.Set(prefix+"[city]", addr.City)
		form.Set(prefix+"[state]", addr.State)
		form.Set(prefix+"[postal_code]", addr.PostalCode)
		form.Set(prefix+"[country]", "US")
	}
	form.Set("shipping[name]", addr.Name)
	for k, v := range metadata {
		form.Set("metadata["+k+"]", v)
	}
	var cu Customer
	err := c.post(ctx, "/v1/customers", form, idempotencyKey, &cu)
	return cu, err
}

// KeyMode returns the Stripe environment encoded in a supported API key prefix.
func (c Client) KeyMode() (test, known bool) {
	switch {
	case strings.HasPrefix(c.Secret, "sk_test_"), strings.HasPrefix(c.Secret, "rk_test_"):
		return true, true
	case strings.HasPrefix(c.Secret, "sk_live_"), strings.HasPrefix(c.Secret, "rk_live_"):
		return false, true
	default:
		return false, false
	}
}

type CheckoutSession struct {
	ID string `json:"id"`
	// Status は open（支払い中）・complete（完了）・expired（期限切れ）。
	Status            string            `json:"status"`
	URL               string            `json:"url"`
	ExpiresAt         int64             `json:"expires_at"`
	PaymentStatus     string            `json:"payment_status"`
	Livemode          bool              `json:"livemode"`
	PaymentIntent     string            `json:"payment_intent"`
	ClientReferenceID string            `json:"client_reference_id"`
	AmountTotal       int               `json:"amount_total"`
	Currency          string            `json:"currency"`
	Metadata          map[string]string `json:"metadata"`
	// CustomerDetails は支払い者の連絡先（US配線 A11 の受付メール宛先）。
	CustomerDetails struct {
		Email string `json:"email"`
		// Address は Checkout が集めた請求先住所のうち、国と州だけ（本体 #1988）。
		// 米国の州ゲートの照合にだけ使い、保存・ログ・通知には出さない。
		// 公式: https://docs.stripe.com/api/checkout/sessions/object#checkout_session_object-customer_details-address
		Address *struct {
			Country string `json:"country"`
			State   string `json:"state"`
		} `json:"address"`
	} `json:"customer_details"`
}

// CreateCheckoutSession は、1回払いの支払い画面を作る。PaymentMethodTypes を指定すればその方法だけ、空なら
// Stripe のダッシュボードで有効にしたもの（カード・Apple Pay・Google Pay・PayPay など）が出る。
// Managed Payments は Connect と併用できないため、セッションごとに明示的に無効化する
// （managed_payments[enabled]=false は旧版でも受付可のため、ピン留めの有無にかかわらず送る）。
// payment_method_types は API 版 2026-09-30.endive で削除されたため、
// STRIPE_API_VERSION に Dahlia 世代（例：2026-08-26.dahlia）を設定する運用が前提。
// 版が未設定（アカウントの既定に任せる状態）のまま支払い方法を絞るときは、この呼び出しだけ
// CheckoutFallbackAPIVersion を付ける。アカウントの既定が endive 以降になっていても、
// payment_method_types が原因で支払い画面の作成が 400 にならないようにするため。
func (c Client) CreateCheckoutSession(ctx context.Context, p CheckoutParams) (CheckoutSession, error) {
	if c.APIVersion == "" && len(p.PaymentMethodTypes) > 0 {
		c.APIVersion = CheckoutFallbackAPIVersion
	}
	form := url.Values{}
	form.Set("mode", "payment")
	// Managed Payments が既定で有効なアカウントでも Connect の代行処理にならないように外す。
	form.Set("managed_payments[enabled]", "false")
	locale := p.Locale
	if locale != "en" {
		locale = "ja"
	}
	form.Set("locale", locale)
	form.Set("line_items[0][quantity]", "1")
	form.Set("line_items[0][price_data][currency]", "jpy")
	form.Set("line_items[0][price_data][unit_amount]", strconv.Itoa(p.AmountYen))
	if usd := p.USD; usd != nil {
		form.Set("locale", usd.Locale)
		form.Set("line_items[0][price_data][currency]", "usd")
		form.Set("line_items[0][price_data][unit_amount]", strconv.FormatInt(usd.AmountCents, 10))
		form.Set("automatic_tax[enabled]", "false")
		form.Set("adaptive_pricing[enabled]", "false")
		form.Set("billing_address_collection", "required")
		form.Set("payment_method_options[card][request_three_d_secure]", usd.RequestThreeDSecure)
		if usd.Customer != "" {
			// 配送先欄を Customer の shipping で事前入力させ、請求先は「配送先と同じ」で通す（本体 #2248）。
			// Checkout 上で直された住所は Customer にも戻す（税・州の照合の前提とずれないように）。
			form.Set("customer", usd.Customer)
			form.Set("shipping_address_collection[allowed_countries][0]", "US")
			form.Set("customer_update[shipping]", "auto")
			form.Set("customer_update[address]", "auto")
		}
	}
	if p.CustomerEmail != "" && (p.USD == nil || p.USD.Customer == "") {
		form.Set("customer_email", p.CustomerEmail)
	}
	form.Set("line_items[0][price_data][product_data][name]", p.Name)
	form.Set("success_url", p.SuccessURL)
	form.Set("cancel_url", p.CancelURL)
	form.Set("client_reference_id", p.Reference)
	form.Set("expires_at", strconv.FormatInt(p.ExpiresAt.Unix(), 10))
	for k, v := range p.Metadata {
		form.Set("metadata["+k+"]", v)
		form.Set("payment_intent_data[metadata]["+k+"]", v)
	}
	for i, t := range p.PaymentMethodTypes {
		form.Set("payment_method_types["+strconv.Itoa(i)+"]", t)
	}
	if p.CaptureManual {
		form.Set("payment_intent_data[capture_method]", "manual")
	}
	var s CheckoutSession
	err := c.post(ctx, "/v1/checkout/sessions", form, p.IdempotencyKey, &s)
	return s, err
}

// ExpireCheckoutSession closes an unpaid hosted Checkout before its coupon hold is released.
func (c Client) ExpireCheckoutSession(ctx context.Context, id string) (CheckoutSession, error) {
	var s CheckoutSession
	err := c.post(ctx, "/v1/checkout/sessions/"+url.PathEscape(id)+"/expire", url.Values{}, "", &s)
	return s, err
}

type Refund struct {
	FailureReason string            `json:"failure_reason"`
	Metadata      map[string]string `json:"metadata"`
	ID            string            `json:"id"`
	Amount        int               `json:"amount"`
	Status        string            `json:"status"`
	PaymentIntent string            `json:"payment_intent"`
	// Currency は返金の通貨（jpy など）。一覧・Webhook の返金オブジェクトにある。
	Currency string `json:"currency"`
	// Created は返金の作成時刻（Unix 秒）。同じ支払いの返金を作られた順に並べるのに使う（本体 #2346）。
	Created int64 `json:"created"`
}

// CreateRefund は、支払いの一部か全部を返金する。
func (c Client) CreateRefund(ctx context.Context, paymentIntent string, amountYen int, idempotencyKey string) (Refund, error) {
	form := url.Values{}
	form.Set("payment_intent", paymentIntent)
	form.Set("amount", strconv.Itoa(amountYen))
	var r Refund
	err := c.post(ctx, "/v1/refunds", form, idempotencyKey, &r)
	return r, err
}

// CreateReviewRefund は、添削の支払いの全額返金を作る。metadata に支払いの ID（review_payment_id）を付け、
// 返金が失敗したときに「アプリが作った返金」だと見覚えのない返金の検知が見分けられるようにする（再監査 M2-B）。
func (c Client) CreateReviewRefund(ctx context.Context, paymentIntent string, amountYen int, idempotencyKey, reviewPaymentID string) (Refund, error) {
	form := url.Values{}
	form.Set("payment_intent", paymentIntent)
	form.Set("amount", strconv.Itoa(amountYen))
	form.Set("metadata[review_payment_id]", reviewPaymentID)
	var r Refund
	err := c.post(ctx, "/v1/refunds", form, idempotencyKey, &r)
	return r, err
}

type PaymentIntent struct {
	ID string `json:"id"`
	// requires_capture: 仮押さえ済み。succeeded: 確定済み。canceled: 取り消し済み。
	Status string `json:"status"`
	Amount int    `json:"amount"`
	// CardCountry は、カードの発行国（ISO 3166-1 alpha-2 を大文字化。例 JP）。
	// 取れなければ空。空のときは発行国不明として扱い、ブロックしない。
	CardCountry string `json:"-"`
}

// UnmarshalJSON は、PaymentIntent を読む。カード発行国は payment_method の
// 展開（card.country）を先に見て、なければ charges の
// payment_method_details.card.country を使う。payment_method が文字列 ID
// （未展開）のときは発行国なし（空）として扱う。
func (p *PaymentIntent) UnmarshalJSON(data []byte) error {
	var raw struct {
		ID            string          `json:"id"`
		Status        string          `json:"status"`
		Amount        int             `json:"amount"`
		PaymentMethod json.RawMessage `json:"payment_method"`
		Charges       struct {
			Data []struct {
				PaymentMethodDetails struct {
					Card struct {
						Country string `json:"country"`
					} `json:"card"`
				} `json:"payment_method_details"`
			} `json:"data"`
		} `json:"charges"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	p.ID = raw.ID
	p.Status = raw.Status
	p.Amount = raw.Amount
	p.CardCountry = ""
	if len(raw.PaymentMethod) > 0 && raw.PaymentMethod[0] == '{' {
		var pm struct {
			Card struct {
				Country string `json:"country"`
			} `json:"card"`
		}
		if err := json.Unmarshal(raw.PaymentMethod, &pm); err == nil {
			p.CardCountry = strings.ToUpper(pm.Card.Country)
		}
	}
	if p.CardCountry == "" && len(raw.Charges.Data) > 0 {
		p.CardCountry = strings.ToUpper(raw.Charges.Data[0].PaymentMethodDetails.Card.Country)
	}
	return nil
}

// IsNonJPCard は、カード発行国が分かっていて JP でないか。発行国が取れない
// ときは false（ブロックしない）を返す。
func (p PaymentIntent) IsNonJPCard() bool {
	return p.CardCountry != "" && !strings.EqualFold(p.CardCountry, "JP")
}

// GetCheckoutSession は、支払い画面（Checkout Session）の今の状態を Stripe から読む。
// 戻り画面で、画面の遷移（success_url）だけで支払いの成否を決めないために使う（本体 #569）。
func (c Client) GetCheckoutSession(ctx context.Context, id string) (CheckoutSession, error) {
	var sess CheckoutSession
	err := c.get(ctx, "/v1/checkout/sessions/"+url.PathEscape(id), &sess)
	return sess, err
}

// GetPaymentIntent は、支払いの今の状態を読む。カード発行国の判定に使うため
// payment_method を展開して読む（非JPカードの仮押さえ取消し、本体 #796）。
func (c Client) GetPaymentIntent(ctx context.Context, id string) (PaymentIntent, error) {
	var pi PaymentIntent
	err := c.get(ctx, "/v1/payment_intents/"+url.PathEscape(id)+"?expand[]=payment_method", &pi)
	return pi, err
}

// PaymentIntentAuthorization は、仮押さえ（manual capture）の今の状態と期限（本体 B-1）。
type PaymentIntentAuthorization struct {
	ID string
	// requires_capture: 仮押さえ中。canceled: 取り消し・失効済み。succeeded: 確定済み。
	Status string
	// CaptureBefore は、仮押さえの期限（Unix 秒）。Stripe が返さなければ 0。
	// 日本のアカウントの円はブランドにより30日、American Express などは7日と、カードで違う。
	CaptureBefore int64
}

// GetPaymentIntentAuthorization は、仮押さえの状態と期限（latest_charge の
// payment_method_details.card.capture_before）を読む。古い API 版の charges.data にも対応する。
func (c Client) GetPaymentIntentAuthorization(ctx context.Context, id string) (PaymentIntentAuthorization, error) {
	type card struct {
		PaymentMethodDetails struct {
			Card struct {
				CaptureBefore int64 `json:"capture_before"`
			} `json:"card"`
		} `json:"payment_method_details"`
	}
	var raw struct {
		ID           string          `json:"id"`
		Status       string          `json:"status"`
		LatestCharge json.RawMessage `json:"latest_charge"`
		Charges      struct {
			Data []card `json:"data"`
		} `json:"charges"`
	}
	if err := c.get(ctx, "/v1/payment_intents/"+url.PathEscape(id)+"?expand[]=latest_charge", &raw); err != nil {
		return PaymentIntentAuthorization{}, err
	}
	out := PaymentIntentAuthorization{ID: raw.ID, Status: raw.Status}
	if len(raw.LatestCharge) > 0 && raw.LatestCharge[0] == '{' {
		var ch card
		if err := json.Unmarshal(raw.LatestCharge, &ch); err == nil {
			out.CaptureBefore = ch.PaymentMethodDetails.Card.CaptureBefore
		}
	}
	if out.CaptureBefore == 0 && len(raw.Charges.Data) > 0 {
		out.CaptureBefore = raw.Charges.Data[0].PaymentMethodDetails.Card.CaptureBefore
	}
	return out, nil
}

// CapturePaymentIntent は、仮押さえした支払いを確定する。
func (c Client) CapturePaymentIntent(ctx context.Context, id, idempotencyKey string) (PaymentIntent, error) {
	var pi PaymentIntent
	err := c.post(ctx, "/v1/payment_intents/"+url.PathEscape(id)+"/capture", url.Values{}, idempotencyKey, &pi)
	return pi, err
}

// CancelPaymentIntent は、仮押さえを取り消す。確定前なので手数料はかからない。
func (c Client) CancelPaymentIntent(ctx context.Context, id, idempotencyKey string) (PaymentIntent, error) {
	var pi PaymentIntent
	err := c.post(ctx, "/v1/payment_intents/"+url.PathEscape(id)+"/cancel", url.Values{}, idempotencyKey, &pi)
	return pi, err
}

type Event struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	Data struct {
		Object json.RawMessage `json:"object"`
	} `json:"data"`
}

// VerifyWebhook は、Stripe-Signature ヘッダーを確かめて、イベントを読む。
// ヘッダーは "t=時刻,v1=署名,..."。署名は "時刻.本文" の HMAC-SHA256。
func VerifyWebhook(payload []byte, header, secret string, now time.Time) (Event, error) {
	if secret == "" {
		return Event{}, ErrNotConfigured
	}
	var ts int64
	var sigs [][]byte
	for _, part := range strings.Split(header, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		switch k {
		case "t":
			ts, _ = strconv.ParseInt(v, 10, 64)
		case "v1":
			if b, err := hex.DecodeString(v); err == nil {
				sigs = append(sigs, b)
			}
		}
	}
	if ts == 0 || len(sigs) == 0 {
		return Event{}, ErrBadSignature
	}
	if d := now.Sub(time.Unix(ts, 0)); d > webhookTolerance || d < -webhookTolerance {
		return Event{}, ErrBadSignature
	}
	want := Sign(payload, secret, ts)
	ok := false
	for _, s := range sigs {
		if hmac.Equal(s, want) {
			ok = true
		}
	}
	if !ok {
		return Event{}, ErrBadSignature
	}
	var ev Event
	if err := json.Unmarshal(payload, &ev); err != nil {
		return Event{}, err
	}
	return ev, nil
}

// Sign は、Webhook の署名を作る。テストで Stripe の代わりに署名するのにも使う。
func Sign(payload []byte, secret string, ts int64) []byte {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strconv.FormatInt(ts, 10)))
	mac.Write([]byte("."))
	mac.Write(payload)
	return mac.Sum(nil)
}

// Account は、コーチの Stripe Connect のアカウント（Express）。
type Account struct {
	ID               string `json:"id"`
	PayoutsEnabled   bool   `json:"payouts_enabled"`
	DetailsSubmitted bool   `json:"details_submitted"`
}

// PayoutMonthlyAnchor は、コーチのアカウントから銀行口座へ入金する日。運営は毎月この日より前に送金する。
const PayoutMonthlyAnchor = 15

// CreateAccount は、コーチの受け取り用のアカウントを作る。本人確認と口座の登録は Stripe の画面で行う。
// 入金ごとに Stripe の費用がかかるので、銀行口座への入金は月1回にする。
func (c Client) CreateAccount(ctx context.Context, metadata map[string]string, idempotencyKey string) (Account, error) {
	form := url.Values{}
	form.Set("type", "express")
	form.Set("country", "JP")
	form.Set("capabilities[transfers][requested]", "true")
	form.Set("settings[payouts][schedule][interval]", "monthly")
	form.Set("settings[payouts][schedule][monthly_anchor]", strconv.Itoa(PayoutMonthlyAnchor))
	for k, v := range metadata {
		form.Set("metadata["+k+"]", v)
	}
	var a Account
	err := c.post(ctx, "/v1/accounts", form, idempotencyKey, &a)
	return a, err
}

// GetAccount は、アカウントの今の状態（送金を受け取れるか）を読む。
func (c Client) GetAccount(ctx context.Context, id string) (Account, error) {
	var a Account
	err := c.get(ctx, "/v1/accounts/"+url.PathEscape(id), &a)
	return a, err
}

// CreateAccountLink は、口座登録の画面の URL を作る。URL は数分で切れるので、開くたびに作る。
func (c Client) CreateAccountLink(ctx context.Context, account, refreshURL, returnURL string) (string, error) {
	form := url.Values{}
	form.Set("account", account)
	form.Set("refresh_url", refreshURL)
	form.Set("return_url", returnURL)
	form.Set("type", "account_onboarding")
	var out struct {
		URL string `json:"url"`
	}
	err := c.post(ctx, "/v1/account_links", form, "", &out)
	return out.URL, err
}

type Transfer struct {
	ID          string            `json:"id"`
	Amount      int               `json:"amount"`
	Destination string            `json:"destination"`
	Metadata    map[string]string `json:"metadata"`
}

// CreateTransfer は、TrackTalk の残高からコーチのアカウントへ送金する。
// group は transfer_group として付け、送り直す前に FindTransfer で探せるようにする。
func (c Client) CreateTransfer(ctx context.Context, account string, amountYen int, group string, metadata map[string]string, idempotencyKey string) (Transfer, error) {
	form := url.Values{}
	form.Set("amount", strconv.Itoa(amountYen))
	form.Set("currency", "jpy")
	form.Set("destination", account)
	if group != "" {
		form.Set("transfer_group", group)
	}
	for k, v := range metadata {
		form.Set("metadata["+k+"]", v)
	}
	var t Transfer
	err := c.post(ctx, "/v1/transfers", form, idempotencyKey, &t)
	return t, err
}

// GetPayoutDestinationLast4 は、入金（payout）の宛先口座の末尾4桁だけを返す。
// 宛先を展開して読み、口座番号そのものは扱わない。宛先が読めなければ空を返す。
func (c Client) GetPayoutDestinationLast4(ctx context.Context, payoutID string) (string, error) {
	q := url.Values{}
	q.Set("expand[]", "destination")
	var out struct {
		Destination json.RawMessage `json:"destination"`
	}
	if err := c.get(ctx, "/v1/payouts/"+url.PathEscape(payoutID)+"?"+q.Encode(), &out); err != nil {
		return "", err
	}
	// 展開できていないときは ID の文字列が返る。その場合は末尾4桁は分からない。
	var dest struct {
		Last4 string `json:"last4"`
	}
	if err := json.Unmarshal(out.Destination, &dest); err != nil {
		return "", nil
	}
	return dest.Last4, nil
}

// ListRefunds は、since 以後に作られた返金を返す（見覚えのない返金の日次照合用）。
func (c Client) ListRefunds(ctx context.Context, since time.Time) ([]Refund, error) {
	q := url.Values{}
	q.Set("created[gte]", strconv.FormatInt(since.Unix(), 10))
	q.Set("limit", "100")
	var out struct {
		Data []Refund `json:"data"`
	}
	err := c.get(ctx, "/v1/refunds?"+q.Encode(), &out)
	return out.Data, err
}

// ListTransfers は、since 以後に作られた送金を返す（見覚えのない送金の日次照合用）。
func (c Client) ListTransfers(ctx context.Context, since time.Time) ([]Transfer, error) {
	q := url.Values{}
	q.Set("created[gte]", strconv.FormatInt(since.Unix(), 10))
	q.Set("limit", "100")
	var out struct {
		Data []Transfer `json:"data"`
	}
	err := c.get(ctx, "/v1/transfers?"+q.Encode(), &out)
	return out.Data, err
}

// FindTransfers は、transfer_group が group の送金を返す。Idempotency-Key は約24時間で切れるので、
// 送り直す前にこれで「Stripe 側では送れていた」送金を探す。
func (c Client) FindTransfers(ctx context.Context, group string) ([]Transfer, error) {
	q := url.Values{}
	q.Set("transfer_group", group)
	q.Set("limit", "10")
	var out struct {
		Data []Transfer `json:"data"`
	}
	err := c.get(ctx, "/v1/transfers?"+q.Encode(), &out)
	return out.Data, err
}
