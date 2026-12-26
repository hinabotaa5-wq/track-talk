package httpx_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestHealthReviewQueueClosed(t *testing.T) {
	h := setup(t)
	_, admin := auditAdmin(t, h)
	path := "/v1/admin/coaching/health-review"
	for method, suffix := range map[string]string{"GET": "", "POST": "/" + uuid.NewString() + "/decide", "DELETE": "/" + uuid.NewString()} {
		if rec := doJSON(t, h, method, path+suffix, admin, nil); rec.Code != http.StatusNotFound {
			t.Fatalf("%s: %d", method, rec.Code)
		}
	}
}

func TestHealthChatWithoutQueue(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	coach, user, id := activeContract(t, h)
	path := "/v1/coaching/contracts/" + id + "/messages"
	sent := doJSON(t, h, "POST", path, user, map[string]any{"body": detectionSentence})
	read := doJSON(t, h, "GET", path, coach, nil)
	if sent.Code != 201 || read.Code != 200 {
		t.Fatalf("send/list: %d/%d", sent.Code, read.Code)
	}
	for _, raw := range []string{sent.Body.String(), read.Body.String()} {
		if strings.Contains(raw, detectionTerm) || strings.Contains(raw, "health_review") || !strings.Contains(raw, "今週は軽め") {
			t.Fatal("expected masked message without queue metadata")
		}
	}
	var count int
	queryRowArgs(t, "SELECT count(*) FROM health_review_items WHERE source_kind='coaching_message'", nil, &count)
	if count != 0 {
		t.Fatal("unexpected chat copy")
	}
}

// 収集と共有は別kindで記録され、別々に判定できる。
func TestHealthConsentSeparateKinds(t *testing.T) {
	h := setup(t)
	user := uuid.New()
	tok := token(t, user)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tok, nil); rec.Code != http.StatusOK {
		t.Fatalf("me %d", rec.Code)
	}
	rec := doJSON(t, h, http.MethodPost, "/v1/me/health-consent", tok,
		map[string]any{"collection": true, "sharing": false, "language": "en"})
	if rec.Code != http.StatusOK {
		t.Fatalf("consent %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		CollectionGranted bool `json:"collection_granted"`
		SharingGranted    bool `json:"sharing_granted"`
		CanCollect        bool `json:"can_collect"`
		CanShare          bool `json:"can_share"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.CollectionGranted || out.SharingGranted || !out.CanCollect || out.CanShare {
		t.Fatalf("consent = %+v", out)
	}
	rec = doJSON(t, h, http.MethodGet, "/v1/me/health-consent", tok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get consent %d", rec.Code)
	}
}
