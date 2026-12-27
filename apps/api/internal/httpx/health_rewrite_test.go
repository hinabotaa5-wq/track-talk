package httpx_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// #1891: 事前チェックは欄と検知語句を返し、誤検知除外は通過する。
func TestHealthCheckReturnsFieldAndTerms(t *testing.T) {
	h := setup(t)
	uid := uuid.New()
	tok := token(t, uid)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tok, nil); rec.Code != http.StatusOK {
		t.Fatalf("me %d", rec.Code)
	}
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/health-check", tok, map[string]any{
		"fields": []map[string]any{
			{"field": "question", "text": "膝の痛みがあります。痛みがあります"},
			{"field": "focus_note", "text": "怪我はしていません。私だけが映っています"},
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("health-check %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Detections []struct {
			Field string   `json:"field"`
			Terms []string `json:"terms"`
		} `json:"detections"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Detections) != 1 || out.Detections[0].Field != "question" ||
		len(out.Detections[0].Terms) != 1 || out.Detections[0].Terms[0] != "痛み" {
		t.Fatalf("detections = %+v", out.Detections)
	}
	check := doJSON(t, h, http.MethodPost, "/v1/coaching/health-check", tok, map[string]any{"fields": []map[string]any{{"field": "question", "text": "もっと速く走っていたいです"}, {"field": "focus_note", "text": "膝がいたいです"}}})
	if check.Code != 200 || json.Unmarshal(check.Body.Bytes(), &out) != nil || len(out.Detections) != 1 || out.Detections[0].Field != "focus_note" || strings.Join(out.Detections[0].Terms, ",") != "いたい" {
		t.Fatal(check.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/health-check", "", map[string]any{
		"fields": []map[string]any{{"field": "question", "text": "痛み"}},
	}); rec.Code == http.StatusOK {
		t.Fatalf("unauthenticated health-check succeeded")
	}
	if !strings.Contains(rec.Body.String(), "question") {
		t.Fatalf("body = %s", rec.Body.String())
	}
}
