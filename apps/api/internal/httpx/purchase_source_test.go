package httpx_test

import (
	"net/http"
	"os"
	"strings"
	"testing"
)

func withSource(h http.Handler, source string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && r.URL.Path == "/v1/coaching/requests" && source != "" {
			r.Header.Set("X-TrackTalk-Source", source)
		}
		h.ServeHTTP(w, r)
	})
}

func assertPurchaseSource(t *testing.T, query, key, want string) {
	t.Helper()
	var got string
	queryRowArgs(t, query, []any{key}, &got)
	if got != want {
		t.Fatalf("source=%q want %q", got, want)
	}
}

func purchaseTotals(t *testing.T, currency, source string) (int64, int64) {
	t.Helper()
	sql, err := os.ReadFile("../../../../scripts/attribution.sql")
	if err != nil {
		t.Fatal(err)
	}
	var n, amount int64
	queryRowArgs(t, `SELECT coalesce(sum(purchases),0),coalesce(sum(gross_minor),0) FROM (`+strings.TrimSuffix(strings.TrimSpace(string(sql)), ";")+`) a WHERE currency=$2 AND source=$1`, []any{source, currency}, &n, &amount)
	return n, amount
}

func TestPurchaseSourceAggregate(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	for i, source := range []string{"ad", "", "bad!", strings.Repeat("x", 500)} {
		want := "unknown"
		if i == 0 {
			want = "ad"
		}
		n, total := purchaseTotals(t, "JPY", want)
		_, tok := demoRequester(t, h, admin)
		intent := "pi_source_" + string(rune('a'+i))
		paidReview(t, withSource(h, source), tok, "paypay", intent)
		execSQLArgs(t, "UPDATE review_payments SET status='refunded', refunded_at=now() WHERE payment_intent_id=$1", intent)
		if count, amount := purchaseTotals(t, "JPY", want); count != n+1 || amount != total+1000 {
			t.Fatalf("case %d: delta %d/%d", i, count-n, amount-total)
		}
	}
}
