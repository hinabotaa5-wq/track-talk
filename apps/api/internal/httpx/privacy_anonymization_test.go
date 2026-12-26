package httpx_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

func TestStorageCleanupPrivacyAnonymization(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"resources":[]}`))
	}))
	defer cloud.Close()
	h := setupConfig(t, func(c *config.Config) {
		c.StorageCleanupSecret = "cleanup"
		c.CloudName, c.CloudAPIKey, c.CloudAPISecret, c.CloudAPIBase = "demo", "key", "secret", cloud.URL
		c.Clock = func() time.Time { return now }
	})
	user := uuid.New()
	tok := token(t, user)
	if rec := doJSON(t, h, "GET", "/v1/me", tok, nil); rec.Code != 200 {
		t.Fatal(rec.Code)
	}
	admin := adminToken(t, h)
	cutoff := now.AddDate(-2, 0, 0)
	old, recent := cutoff.AddDate(-1, 0, 0), cutoff.Add(time.Second)
	for _, tc := range []struct {
		status                               string
		completed, denied, appealed, decided *time.Time
		eligible                             bool
	}{
		{"completed", &cutoff, nil, nil, nil, true},
		{"denied", nil, &old, nil, nil, true},
		{"completed", &recent, nil, nil, nil, false},
		{"denied", nil, &recent, nil, nil, false},
		{"received", nil, nil, nil, nil, false},
		{"processing", nil, nil, nil, nil, false},
		{"appealed", nil, &old, &old, nil, false},
		{"completed", &old, &old, &old, &recent, false},
		{"denied", nil, &cutoff, &old, nil, true},
		{"denied", nil, &old, &recent, nil, false},
		{"completed", nil, nil, nil, nil, false},
	} {
		id := uuid.New()
		execSQLArgs(t, `INSERT INTO privacy_rights_requests
   (id,user_id,kind,status,detail,denial_note,received_at,completed_at,denied_at,appeal_received_at,appeal_decided_at,reminded_deadline,overdue_notified_deadline)
   VALUES ($1,$2,'deletion',$3,'fixture','fixture',$4,$5,$6,$7,$8,$4,$4)`, id, user, tc.status, old, tc.completed, tc.denied, tc.appealed, tc.decided)
		if tc.eligible {
			execSQLArgs(t, `INSERT INTO privacy_propagation_records
    (request_id,target,vendor_name,executor,method,legal_hold_reason,legal_hold_until)
    VALUES ($1,'vendors','fixture','fixture','fixture','fixture','2040-01-01')`, id)
		}
	}
	cleanup := func(want int) {
		t.Helper()
		rec := cleanupRequest(h, "cleanup")
		var out struct {
			N int `json:"privacy_requests_anonymized"`
		}
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil || out.N != want {
			t.Fatalf("cleanup %d got %d want %d: %s", rec.Code, out.N, want, rec.Body.String())
		}
	}
	cleanup(3)
	var kept, clean int
	queryRowArgs(t, `SELECT count(*) FROM privacy_rights_requests WHERE user_id=$1 AND detail='fixture' AND denial_note='fixture' AND anonymized_at IS NULL`, []any{user}, &kept)
	queryRowArgs(t, `SELECT count(*) FROM privacy_rights_requests r JOIN privacy_propagation_records p ON p.request_id=r.id
 WHERE r.user_id IS NULL AND r.anonymized_at IS NOT NULL AND r.detail='' AND r.denial_note=''
 AND r.reminded_deadline IS NULL AND r.overdue_notified_deadline IS NULL
 AND p.vendor_name='' AND p.executor='' AND p.method='' AND p.legal_hold_reason='redacted' AND p.legal_hold_until='2040-01-01'`, nil, &clean)
	if kept != 8 || clean != 3 {
		t.Fatalf("kept %d clean %d", kept, clean)
	}
	var anonID string
	queryRowArgs(t, "SELECT id::text FROM privacy_rights_requests WHERE anonymized_at IS NOT NULL LIMIT 1", nil, &anonID)
	for path, auth := range map[string]string{"/v1/me/privacy-requests": tok, "/v1/admin/privacy-requests": admin} {
		rec := doJSON(t, h, http.MethodGet, path, auth, nil)
		if rec.Code != 200 || strings.Contains(rec.Body.String(), anonID) || !strings.Contains(rec.Body.String(), "fixture") {
			t.Fatalf("list %s %d", path, rec.Code)
		}
	}
	if rec := doJSON(t, h, "POST", "/v1/admin/privacy-requests/"+anonID+"/propagation", admin, map[string]any{"target": "coach", "method": "fixture"}); rec.Code != 404 {
		t.Fatal(rec.Code)
	}
	cleanup(0)
}
