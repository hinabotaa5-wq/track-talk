package httpx_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/hinata/track-talk/apps/api/internal/config"
)

// 本体 #1991：未ログインでも米国の受付状態だけを読める。スイッチに追随し、他の項目は返さない。
func TestPublicUSStatusFollowsSwitch(t *testing.T) {
	for _, open := range []bool{false, true} {
		h := setupConfig(t, func(cfg *config.Config) { cfg.USPurchaseEnabled = open })
		rec := doJSON(t, h, http.MethodGet, "/v1/public/us-status", "", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("open=%v: %d %s", open, rec.Code, rec.Body)
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if len(body) != 1 || body["us_purchase_open"] != open {
			t.Fatalf("open=%v body=%v", open, body)
		}
		if cc := rec.Header().Get("Cache-Control"); cc == "" || cc == "no-store" {
			t.Fatalf("cache-control %q", cc)
		}
	}
}
