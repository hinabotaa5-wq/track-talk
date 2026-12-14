package stripe

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestSubmitDisputeEvidenceForm(t *testing.T) {
	var gotPath, gotKey string
	var gotForm url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotKey = r.Header.Get("Idempotency-Key")
		body, _ := io.ReadAll(r.Body)
		gotForm, _ = url.ParseQuery(string(body))
		_, _ = w.Write([]byte(`{"id":"dp_1","status":"under_review","amount":5000}`))
	}))
	defer srv.Close()
	c := Client{Secret: "sk_test_x", APIBase: srv.URL}
	d, err := c.SubmitDisputeEvidence(context.Background(), "dp_1",
		map[string]string{"uncategorized_text": "evidence bundle refs"}, "dispute-evidence-dp_1")
	if err != nil {
		t.Fatal(err)
	}
	if d.ID != "dp_1" || d.Status != "under_review" {
		t.Fatalf("dispute = %+v", d)
	}
	if gotPath != "/v1/disputes/dp_1" || gotKey != "dispute-evidence-dp_1" {
		t.Fatalf("path=%s key=%s", gotPath, gotKey)
	}
	if gotForm.Get("evidence[uncategorized_text]") != "evidence bundle refs" ||
		gotForm.Get("submit") != "true" {
		t.Fatalf("form = %v", gotForm)
	}
	if strings.Contains(gotForm.Encode(), "sk_test") {
		t.Fatal("secret leaked into form")
	}
}
