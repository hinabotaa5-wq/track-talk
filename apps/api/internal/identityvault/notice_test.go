package identityvault

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

type noticeTransport struct {
	calls int
	body  map[string]any
	auth  string
}

func (tr *noticeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	tr.calls++
	tr.auth = req.Header.Get("Authorization")
	raw, _ := io.ReadAll(req.Body)
	_ = json.Unmarshal(raw, &tr.body)
	return &http.Response{StatusCode: http.StatusNoContent, Body: io.NopCloser(strings.NewReader("")), Header: make(http.Header)}, nil
}

func TestNotifyPendingMarksAccessLog(t *testing.T) {
	_, vault := testDatabases(t)
	coach := uuid.New()
	var id int64
	if err := vault.QueryRow(context.Background(), `INSERT INTO identity_vault.access_log(coach_id,viewer,purpose)
VALUES ($1,$2,'test') RETURNING id`, coach, uuid.New()).Scan(&id); err != nil {
		t.Fatal(err)
	}
	tr := &noticeTransport{}
	svc := &Service{vault: vault, noticeURL: "https://main.example.test", noticeToken: strings.Repeat("n", 32), noticeClient: &http.Client{Transport: tr, Timeout: time.Second}}
	svc.notifyPending(context.Background())
	if tr.calls != 1 || tr.auth != "Bearer "+strings.Repeat("n", 32) {
		t.Fatalf("calls=%d auth=%q", tr.calls, tr.auth)
	}
	if tr.body["access_log_id"] != float64(id) || tr.body["coach_id"] != coach.String() {
		t.Fatalf("body=%+v", tr.body)
	}
	var notified bool
	if err := vault.QueryRow(context.Background(), "SELECT notified_at IS NOT NULL FROM identity_vault.access_log WHERE id=$1", id).Scan(&notified); err != nil || !notified {
		t.Fatalf("notified=%v err=%v", notified, err)
	}
	svc.notifyPending(context.Background())
	if tr.calls != 1 {
		t.Fatalf("calls after notified=%d", tr.calls)
	}
}
