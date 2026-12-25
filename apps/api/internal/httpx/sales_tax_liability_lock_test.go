package httpx_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// 本体 #2498: 残高ちょうどの納付を同時に2つ記録しても、成功は1つだけで
// 超過分は従来のエラーで弾かれる。通常の徴収・調整・納付も従来どおり。
func TestAdminSalesTaxLiabilityConcurrentRemittance(t *testing.T) {
	h := setup(t)
	_, tadmin := auditAdmin(t, h)

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	const state = "PA"
	clean := func() {
		if _, err := pool.Exec(ctx,
			`DELETE FROM sales_tax_liability_entries WHERE state = $1`, state); err != nil {
			t.Fatal(err)
		}
	}
	clean()
	t.Cleanup(func() {
		clean()
		pool.Close()
	})

	post := func(kind string, amount int64, reference string) (int, string) {
		body, _ := json.Marshal(map[string]any{
			"state": state, "kind": kind, "amount_cents": amount,
			"reference": reference, "idempotency_key": uuid.NewString(),
		})
		req := httptest.NewRequest(http.MethodPost, "/v1/admin/sales-tax/liability",
			bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tadmin)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	balance := func() int64 {
		t.Helper()
		var n int64
		if err := pool.QueryRow(ctx, `
			SELECT COALESCE(SUM(CASE kind WHEN 'collected' THEN amount_cents
			    WHEN 'remitted' THEN -amount_cents ELSE amount_cents END), 0)
			FROM sales_tax_liability_entries WHERE state = $1`, state).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// 通常の徴収と調整で残高を 9,000 セントにする。
	if code, body := post("collected", 10_000, ""); code != http.StatusOK {
		t.Fatalf("collected %d %s", code, body)
	}
	if code, body := post("adjustment", -1_000, ""); code != http.StatusOK {
		t.Fatalf("adjustment %d %s", code, body)
	}
	if got := balance(); got != 9_000 {
		t.Fatalf("balance before %d want 9000", got)
	}

	// 残高ちょうどの納付を同時に2つ。成功1件・超過エラー1件になる。
	start := make(chan struct{})
	codes := make([]int, 2)
	bodies := make([]string, 2)
	var wg sync.WaitGroup
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			codes[i], bodies[i] = post("remitted", 9_000, "concurrent-test")
		}()
	}
	close(start)
	wg.Wait()

	ok, underflow := 0, 0
	for i, code := range codes {
		switch code {
		case http.StatusOK:
			ok++
		case http.StatusUnprocessableEntity:
			underflow++
			if !strings.Contains(bodies[i], "liability_underflow") ||
				!strings.Contains(bodies[i], "徴収済み残高を超える納付は記録できません") {
				t.Fatalf("underflow body %s", bodies[i])
			}
		default:
			t.Fatalf("remitted[%d] %d %s", i, code, bodies[i])
		}
	}
	if ok != 1 || underflow != 1 {
		t.Fatalf("ok=%d underflow=%d codes=%v bodies=%v", ok, underflow, codes, bodies)
	}
	var remitted int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM sales_tax_liability_entries
		WHERE state = $1 AND kind = 'remitted'`, state).Scan(&remitted); err != nil {
		t.Fatal(err)
	}
	if remitted != 1 {
		t.Fatalf("remitted rows %d want 1", remitted)
	}
	if got := balance(); got != 0 {
		t.Fatalf("balance after %d want 0", got)
	}

	// 通常の納付も従来どおり記録できる。
	if code, body := post("collected", 500, ""); code != http.StatusOK {
		t.Fatalf("collected again %d %s", code, body)
	}
	if code, body := post("remitted", 500, "normal-test"); code != http.StatusOK {
		t.Fatalf("remitted normal %d %s", code, body)
	}
	if got := balance(); got != 0 {
		t.Fatalf("balance final %d want 0", got)
	}
}
