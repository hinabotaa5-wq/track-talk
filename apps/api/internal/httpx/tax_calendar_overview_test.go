package httpx_test

import (
	"encoding/json"
	"net/http"
	"testing"
)

// 本番点検 12/22：義務が0件でも管理画面が配列として読めるよう、null ではなく [] を返す。
func TestAdminTaxCalendarOverviewReturnsEmptyArrays(t *testing.T) {
	h := setup(t)
	admin := adminToken(t, h)
	rec := doJSON(t, h, "GET", "/v1/admin/tax-calendar", admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("tax calendar %d %s", rec.Code, rec.Body.String())
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"obligations", "basis_records", "deposit_records"} {
		if string(body[key]) != "[]" {
			t.Fatalf("%s = %s, want []", key, body[key])
		}
	}
}
