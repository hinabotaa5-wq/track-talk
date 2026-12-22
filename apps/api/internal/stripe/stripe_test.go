package stripe

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestVerifyWebhook(t *testing.T) {
	payload := []byte(`{"id":"evt_1","type":"checkout.session.completed","data":{"object":{"id":"cs_1"}}}`)
	now := time.Unix(1_800_000_000, 0)
	sig := hex.EncodeToString(Sign(payload, "whsec_x", now.Unix()))
	header := fmt.Sprintf("t=%d,v1=deadbeef,v1=%s", now.Unix(), sig)

	ev, err := VerifyWebhook(payload, header, "whsec_x", now.Add(time.Minute))
	if err != nil || ev.Type != "checkout.session.completed" || ev.ID != "evt_1" {
		t.Fatalf("valid: %+v %v", ev, err)
	}
	if _, err := VerifyWebhook(payload, header, "whsec_other", now); err != ErrBadSignature {
		t.Fatalf("wrong secret: %v", err)
	}
	if _, err := VerifyWebhook(append(payload, ' '), header, "whsec_x", now); err != ErrBadSignature {
		t.Fatalf("tampered: %v", err)
	}
	if _, err := VerifyWebhook(payload, header, "whsec_x", now.Add(10*time.Minute)); err != ErrBadSignature {
		t.Fatalf("too old: %v", err)
	}
	if _, err := VerifyWebhook(payload, "", "whsec_x", now); err != ErrBadSignature {
		t.Fatalf("no header: %v", err)
	}
}

func TestPostRetriesTransientFailuresOnlyWithIdempotencyKey(t *testing.T) {
	var calls int
	var versions, keys []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		versions = append(versions, r.Header.Get("Stripe-Version"))
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		if calls < 3 {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"error":{"type":"api_error","message":"boom"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"re_1","amount":500,"status":"succeeded"}`))
	}))
	defer srv.Close()
	c := Client{Secret: "sk_test_x", APIBase: srv.URL, APIVersion: "2099-01-01", RetryDelay: time.Millisecond}

	r, err := c.CreateRefund(context.Background(), "pi_1", 500, "key-1")
	if err != nil || r.ID != "re_1" || calls != 3 {
		t.Fatalf("retry: %+v %v calls=%d", r, err, calls)
	}
	for i := range keys {
		if keys[i] != "key-1" || versions[i] != "2099-01-01" {
			t.Fatalf("headers %v %v", keys, versions)
		}
	}

	// キーが無い POST は、二重に実行されるおそれがあるので送り直さない。
	calls = 0
	if _, err := c.CreateRefund(context.Background(), "pi_1", 500, ""); err == nil || calls != 1 {
		t.Fatalf("no key: %v calls=%d", err, calls)
	}
}

func TestCreateCheckoutSessionDisablesManagedPayments(t *testing.T) {
	var form string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		form = string(body)
		_, _ = w.Write([]byte(`{"id":"cs_1","url":"https://checkout.stripe.com/pay/cs_1","expires_at":1700000000,"payment_status":"unpaid","payment_intent":"pi_1"}`))
	}))
	defer srv.Close()
	c := Client{Secret: "sk_test_x", APIBase: srv.URL, APIVersion: "2026-08-26.dahlia", RetryDelay: time.Millisecond}

	s, err := c.CreateCheckoutSession(context.Background(), CheckoutParams{
		Name: "動画添削", AmountYen: 1500, SuccessURL: "https://web.test/ok", CancelURL: "https://web.test/cancel",
		Reference: "ref-1", Metadata: map[string]string{"kind": "review"},
		ExpiresAt: time.Unix(1700000000, 0), IdempotencyKey: "key-1",
		PaymentMethodTypes: []string{"card"}, CaptureManual: true,
	})
	if err != nil || s.ID != "cs_1" {
		t.Fatalf("session: %+v %v", s, err)
	}
	for _, want := range []string{
		"managed_payments%5Benabled%5D=false",
		"payment_method_types%5B0%5D=card",
		"payment_intent_data%5Bcapture_method%5D=manual",
	} {
		if !strings.Contains(form, want) {
			t.Fatalf("missing %s in %s", want, form)
		}
	}
}

func TestPostDoesNotRetryClientErrors(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"type":"invalid_request_error","code":"amount_too_small","message":"x"}}`))
	}))
	defer srv.Close()
	c := Client{Secret: "sk_test_x", APIBase: srv.URL, RetryDelay: time.Millisecond}
	_, err := c.CreateRefund(context.Background(), "pi_1", 1, "key-2")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != "amount_too_small" || calls != 1 {
		t.Fatalf("4xx: %v calls=%d", err, calls)
	}
}

func TestListRefundsAndTransfers(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path+"?"+r.URL.RawQuery)
		if r.URL.Path == "/v1/refunds" {
			_, _ = w.Write([]byte(`{"data":[{"id":"re_1","amount":500,"payment_intent":"pi_1"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"tr_1","amount":3000,"destination":"acct_1","metadata":{"payout_id":"p1"}}]}`))
	}))
	defer srv.Close()
	c := Client{Secret: "sk_test_x", APIBase: srv.URL, RetryDelay: time.Millisecond}
	since := time.Unix(1700000000, 0)
	refunds, err := c.ListRefunds(context.Background(), since)
	if err != nil || len(refunds) != 1 || refunds[0].PaymentIntent != "pi_1" {
		t.Fatalf("refunds: %+v %v", refunds, err)
	}
	transfers, err := c.ListTransfers(context.Background(), since)
	if err != nil || len(transfers) != 1 || transfers[0].Destination != "acct_1" || transfers[0].Metadata["payout_id"] != "p1" {
		t.Fatalf("transfers: %+v %v", transfers, err)
	}
	for _, p := range paths {
		if !strings.Contains(p, "created%5Bgte%5D=1700000000") {
			t.Fatalf("missing created filter: %s", p)
		}
	}
}

func TestGetPayoutDestinationLast4(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.RawQuery, "expand") {
			t.Errorf("query = %s", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(`{"id":"po_1","destination":{"object":"bank_account","last4":"4242"}}`))
	}))
	defer srv.Close()
	c := Client{Secret: "sk_test_x", APIBase: srv.URL, RetryDelay: time.Millisecond}
	last4, err := c.GetPayoutDestinationLast4(context.Background(), "po_1")
	if err != nil || last4 != "4242" {
		t.Fatalf("last4=%q err=%v", last4, err)
	}
	// 展開されず ID の文字列だけのときは、末尾4桁は不明として空を返す。
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":"po_1","destination":"ba_1"}`))
	}))
	defer srv2.Close()
	c2 := Client{Secret: "sk_test_x", APIBase: srv2.URL, RetryDelay: time.Millisecond}
	if last4, err := c2.GetPayoutDestinationLast4(context.Background(), "po_1"); err != nil || last4 != "" {
		t.Fatalf("unexpanded: last4=%q err=%v", last4, err)
	}
}

// endiveLikeStripe は、アカウントの既定版が 2026-09-30.endive 以降の Stripe を真似る。
// Stripe-Version が無いか Dahlia 世代でないときに payment_method_types を送ると、本物と同じく 400 で断る。
func endiveLikeStripe(t *testing.T, versions *[]string, forms *[]string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		v := r.Header.Get("Stripe-Version")
		*versions = append(*versions, v)
		*forms = append(*forms, string(body))
		if strings.Contains(string(body), "payment_method_types") && !strings.HasSuffix(v, ".dahlia") {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"type":"invalid_request_error","code":"parameter_unknown","message":"Received unknown parameter: payment_method_types"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"cs_1","url":"https://checkout.stripe.com/pay/cs_1","expires_at":1700000000,"payment_status":"unpaid"}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// 版を Dahlia にピン留めしていても、版を未設定（アカウントの既定に任せる）にしていても、
// 支払い方法を絞った支払い画面の作成は payment_method_types が原因で 400 にならない。
// どちらの場合も managed_payments[enabled]=false は毎回送る。
func TestCreateCheckoutSessionNeverFailsOnPaymentMethodTypes(t *testing.T) {
	params := CheckoutParams{
		Name: "動画添削", AmountYen: 1500, SuccessURL: "https://web.test/ok", CancelURL: "https://web.test/cancel",
		Reference: "ref-1", ExpiresAt: time.Unix(1700000000, 0), IdempotencyKey: "key-1",
		PaymentMethodTypes: []string{"card"}, CaptureManual: true,
	}
	for _, tc := range []struct {
		name, configured, wantHeader string
	}{
		{"pinned to dahlia", "2026-08-26.dahlia", "2026-08-26.dahlia"},
		{"unset (account default)", "", CheckoutFallbackAPIVersion},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var versions, forms []string
			srv := endiveLikeStripe(t, &versions, &forms)
			c := Client{Secret: "sk_test_x", APIBase: srv.URL, APIVersion: tc.configured, RetryDelay: time.Millisecond}
			s, err := c.CreateCheckoutSession(context.Background(), params)
			if err != nil || s.ID != "cs_1" {
				t.Fatalf("session: %+v %v", s, err)
			}
			if len(versions) != 1 || versions[0] != tc.wantHeader {
				t.Fatalf("Stripe-Version %v, want %s", versions, tc.wantHeader)
			}
			for _, want := range []string{"managed_payments%5Benabled%5D=false", "payment_method_types%5B0%5D=card"} {
				if !strings.Contains(forms[0], want) {
					t.Fatalf("missing %s in %s", want, forms[0])
				}
			}
			// 支払い画面の作成のための版は、ほかの呼び出し（返金など）には持ち越さない。
			if tc.configured == "" {
				if _, err := c.CreateRefund(context.Background(), "pi_1", 500, "key-r"); err != nil {
					t.Fatal(err)
				}
				if len(versions) != 2 || versions[1] != "" {
					t.Fatalf("refund carried Stripe-Version %v", versions)
				}
			}
		})
	}
}

// 支払い方法を絞らないときは、版が未設定ならヘッダーを付けない（アカウントの既定に任せる）。
func TestCreateCheckoutSessionWithoutMethodsKeepsAccountDefault(t *testing.T) {
	var versions, forms []string
	srv := endiveLikeStripe(t, &versions, &forms)
	c := Client{Secret: "sk_test_x", APIBase: srv.URL, RetryDelay: time.Millisecond}
	if _, err := c.CreateCheckoutSession(context.Background(), CheckoutParams{
		Name: "x", AmountYen: 600, Reference: "r", ExpiresAt: time.Unix(1700000000, 0), IdempotencyKey: "k",
	}); err != nil {
		t.Fatal(err)
	}
	if versions[0] != "" || !strings.Contains(forms[0], "managed_payments%5Benabled%5D=false") || strings.Contains(forms[0], "payment_method_types") {
		t.Fatalf("version %q form %s", versions[0], forms[0])
	}
}

func TestGetRetriesTransientFailures(t *testing.T) {
	for _, status := range []int{http.StatusBadGateway, http.StatusTooManyRequests} {
		var calls int
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			if calls < 3 {
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{"error":{"type":"api_error","message":"boom"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"id":"pi_1","status":"requires_capture"}`))
		}))
		c := Client{Secret: "sk_test_x", APIBase: srv.URL, RetryDelay: time.Millisecond}
		pi, err := c.GetPaymentIntent(context.Background(), "pi_1")
		srv.Close()
		if err != nil || pi.ID != "pi_1" || calls != 3 {
			t.Fatalf("status %d: %+v %v calls=%d", status, pi, err, calls)
		}
	}

	// 4xx は送り直さない。
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"type":"invalid_request_error","message":"nope"}}`))
	}))
	defer srv.Close()
	c := Client{Secret: "sk_test_x", APIBase: srv.URL, RetryDelay: time.Millisecond}
	if _, err := c.GetPaymentIntent(context.Background(), "pi_missing"); err == nil || calls != 1 {
		t.Fatalf("4xx: %v calls=%d", err, calls)
	}

	// 上限まで失敗したらエラーを返す。
	calls = 0
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":{"type":"api_error","message":"down"}}`))
	}))
	defer srv2.Close()
	c2 := Client{Secret: "sk_test_x", APIBase: srv2.URL, RetryDelay: time.Millisecond}
	if _, err := c2.GetCheckoutSession(context.Background(), "cs_1"); err == nil || calls != maxAttempts {
		t.Fatalf("exhausted: %v calls=%d", err, calls)
	}
}

// 本体 #2248：USD 経路だけ、Customer と配送先の収集を付けて請求先の入れ直しを無くす。JPY 経路には付けない。
func TestCreateCheckoutSessionUSDPrefillsThroughCustomer(t *testing.T) {
	var forms []url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		forms = append(forms, r.PostForm)
		_, _ = w.Write([]byte(`{"id":"cs_1","url":"https://checkout.stripe.com/pay/cs_1"}`))
	}))
	defer srv.Close()
	c := Client{Secret: "sk_test_x", APIBase: srv.URL, APIVersion: "2026-08-26.dahlia", RetryDelay: time.Millisecond}
	base := CheckoutParams{Name: "Standard", AmountYen: 0, SuccessURL: "https://web.test/ok", CancelURL: "https://web.test/ok",
		Reference: "ref-1", ExpiresAt: time.Unix(1700000000, 0), IdempotencyKey: "us-checkout-ref-1", PaymentMethodTypes: []string{"card"}}
	usd := base
	usd.USD = &USDCheckoutParams{AmountCents: 5000, Locale: "en", RequestThreeDSecure: "any", Customer: "cus_1"}
	jpy := base
	jpy.AmountYen = 1500
	for _, p := range []CheckoutParams{usd, jpy} {
		if _, err := c.CreateCheckoutSession(context.Background(), p); err != nil {
			t.Fatal(err)
		}
	}
	prefill := map[string]string{
		"customer": "cus_1", "shipping_address_collection[allowed_countries][0]": "US",
		"customer_update[shipping]": "auto", "customer_update[address]": "auto",
	}
	for k, want := range prefill {
		if got := forms[0].Get(k); got != want {
			t.Errorf("USD %s = %q, want %q", k, got, want)
		}
		if forms[1].Has(k) {
			t.Errorf("JPY form has %s", k)
		}
	}
	for k, want := range map[string]string{"billing_address_collection": "required", "automatic_tax[enabled]": "false", "line_items[0][price_data][unit_amount]": "5000"} {
		if got := forms[0].Get(k); got != want {
			t.Errorf("USD %s = %q, want %q", k, got, want)
		}
	}
	if forms[0].Has("shipping_address_collection[allowed_countries][1]") || forms[1].Has("billing_address_collection") {
		t.Fatalf("unexpected fields: %v / %v", forms[0], forms[1])
	}
	// Customer の無い USD 経路（従来どおり）には付けない。
	usd.USD.Customer = ""
	if _, err := c.CreateCheckoutSession(context.Background(), usd); err != nil {
		t.Fatal(err)
	}
	if forms[2].Has("customer") || forms[2].Has("shipping_address_collection[allowed_countries][0]") {
		t.Fatalf("USD without customer: %v", forms[2])
	}
}

func TestCreateUSCheckoutCustomer(t *testing.T) {
	var form url.Values
	var key, path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		form, key, path = r.PostForm, r.Header.Get("Idempotency-Key"), r.URL.Path
		_, _ = w.Write([]byte(`{"id":"cus_1"}`))
	}))
	defer srv.Close()
	c := Client{Secret: "sk_test_x", APIBase: srv.URL, RetryDelay: time.Millisecond}
	cu, err := c.CreateUSCheckoutCustomer(context.Background(),
		USCustomerAddress{Name: "Test Buyer", Line1: "1 SW Main St", City: "Portland", State: "OR", PostalCode: "97204"},
		map[string]string{"order_id": "o-1", "kind": "commerce_us"}, "us-checkout-customer-o-1")
	if err != nil || cu.ID != "cus_1" || path != "/v1/customers" || key != "us-checkout-customer-o-1" {
		t.Fatalf("customer %+v %v path=%s key=%s", cu, err, path, key)
	}
	want := map[string]string{"name": "Test Buyer", "shipping[name]": "Test Buyer", "metadata[order_id]": "o-1", "metadata[kind]": "commerce_us"}
	for _, prefix := range []string{"address", "shipping[address]"} {
		want[prefix+"[line1]"] = "1 SW Main St"
		want[prefix+"[city]"] = "Portland"
		want[prefix+"[state]"] = "OR"
		want[prefix+"[postal_code]"] = "97204"
		want[prefix+"[country]"] = "US"
	}
	for k, v := range want {
		if got := form.Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if len(form) != len(want) {
		t.Fatalf("unexpected fields: %v", form)
	}
}

// 本体 #2283：連絡先メールは JPY 経路では customer_email、USD 経路では Customer の email で事前入力する。
func TestCheckoutContactEmailPrefill(t *testing.T) {
	var forms []url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		forms = append(forms, r.PostForm)
		if r.URL.Path == "/v1/customers" {
			_, _ = w.Write([]byte(`{"id":"cus_1"}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"cs_1","url":"https://checkout.stripe.com/pay/cs_1"}`))
	}))
	defer srv.Close()
	c := Client{Secret: "sk_test_x", APIBase: srv.URL, APIVersion: "2026-08-26.dahlia", RetryDelay: time.Millisecond}
	base := CheckoutParams{Name: "Standard", AmountYen: 1500, SuccessURL: "https://web.test/ok", CancelURL: "https://web.test/ok",
		Reference: "ref-1", ExpiresAt: time.Unix(1700000000, 0), IdempotencyKey: "k1", CustomerEmail: "athlete@example.com"}
	if _, err := c.CreateCheckoutSession(context.Background(), base); err != nil {
		t.Fatal(err)
	}
	if got := forms[0].Get("customer_email"); got != "athlete@example.com" {
		t.Errorf("customer_email = %q", got)
	}
	// メール無しでは付けない。
	base.CustomerEmail = ""
	if _, err := c.CreateCheckoutSession(context.Background(), base); err != nil {
		t.Fatal(err)
	}
	if forms[1].Has("customer_email") {
		t.Errorf("empty email form has customer_email: %v", forms[1])
	}
	// Customer 付き USD では customer_email を併用しない。
	usd := base
	usd.CustomerEmail = "athlete@example.com"
	usd.USD = &USDCheckoutParams{AmountCents: 5000, Locale: "en", RequestThreeDSecure: "any", Customer: "cus_1"}
	if _, err := c.CreateCheckoutSession(context.Background(), usd); err != nil {
		t.Fatal(err)
	}
	if forms[2].Has("customer_email") || forms[2].Get("customer") != "cus_1" {
		t.Errorf("USD form: %v", forms[2])
	}
	// Customer 作成では email を付ける。無ければ付けない。
	if _, err := c.CreateUSCheckoutCustomer(context.Background(),
		USCustomerAddress{Email: "athlete@example.com", Name: "Test Buyer", Line1: "1 SW Main St", City: "Portland", State: "OR", PostalCode: "97204"},
		map[string]string{"order_id": "o-1"}, "k2"); err != nil {
		t.Fatal(err)
	}
	if got := forms[3].Get("email"); got != "athlete@example.com" {
		t.Errorf("customer email = %q", got)
	}
	if _, err := c.CreateUSCheckoutCustomer(context.Background(),
		USCustomerAddress{Name: "Test Buyer", Line1: "1 SW Main St", City: "Portland", State: "OR", PostalCode: "97204"},
		map[string]string{"order_id": "o-1"}, "k3"); err != nil {
		t.Fatal(err)
	}
	if forms[4].Has("email") {
		t.Errorf("empty customer email form: %v", forms[4])
	}
}
