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

const retentionConsentVersion = "video-retention-2026-12-13"

type videoRetentionStatus struct {
	Assets []struct {
		ID       string `json:"id"`
		Owner    string `json:"owner"`
		State    string `json:"state"`
		Download bool   `json:"download"`
	} `json:"assets"`
	Policy    string    `json:"policy"`
	PlayerDue time.Time `json:"player_until"`
	CoachDue  time.Time `json:"coach_until"`
	CanExtend bool      `json:"can_extend"`
	CanRevoke bool      `json:"can_revoke"`
}

func retentionEndpoint(kind, id string) string {
	return "/v1/me/video-retention/" + kind + "/" + id
}

func readVideoRetention(t *testing.T, h http.Handler, path, token string) videoRetentionStatus {
	t.Helper()
	rec := doJSON(t, h, http.MethodGet, path, token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("retention status %d: %s", rec.Code, rec.Body.String())
	}
	var status videoRetentionStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	return status
}

func TestVideoRetentionSelectionAndRefusal(t *testing.T) {
	retentionCloud(t)
	now := time.Now()
	h := setupConfig(t, func(cfg *config.Config) {
		cfg.Clock = func() time.Time { return now }
	})
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	player, other := uuid.New(), uuid.New()
	tu, tx := token(t, player), token(t, other)
	for _, key := range []string{tu, tx} {
		if rec := doJSON(t, h, http.MethodGet, "/v1/me", key, nil); rec.Code != 200 {
			t.Fatalf("profile %d: %s", rec.Code, rec.Body)
		}
	}
	execSQLArgs(t, "UPDATE profiles SET birth_year = 1990 WHERE id = $1", player)
	review := seedReview(t, player, coach, "returned", "8 days", "", "8 days")
	path := retentionEndpoint("review", review.id)
	for method, suffix := range map[string]string{"GET": "/videos/video", "DELETE": "/videos", "PUT": "/selection"} {
		rec := doJSON(t, h, method, path+suffix, tx, map[string]any{"days": 180, "version": retentionConsentVersion})
		if rec.Code != http.StatusNotFound && !(method == "PUT" && rec.Code == http.StatusForbidden) {
			t.Errorf("other user %s %d: %s", method, rec.Code, rec.Body)
		}
	}

	rec := doJSON(t, h, http.MethodPost, "/v1/me/consents/documents/refuse", tu, nil)
	if rec.Code != 204 {
		t.Fatalf("refuse %d: %s", rec.Code, rec.Body)
	}
	base := readVideoRetention(t, h, path, tu)
	if base.Policy != "default30" || base.CanExtend || !base.PlayerDue.Equal(base.CoachDue) {
		t.Fatalf("default/refused: %+v", base)
	}
	if rec := doJSON(t, h, http.MethodGet, "/v1/me/coaching/requests", tu, nil); rec.Code != 403 {
		t.Fatalf("refusal allowed regular orders view: %d %s", rec.Code, rec.Body)
	}
	if rec := doJSON(t, h, http.MethodGet, path+"/response.txt", tu, nil); rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), "よいところ") || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("text while refused: %d %s", rec.Code, rec.Body)
	}

	acceptPurchaseConsents(t, h, tu)
	body := func(days int) map[string]any { return map[string]any{"days": days, "version": retentionConsentVersion} }
	if rec := doJSON(t, h, http.MethodPut, path+"/selection", tu, body(181)); rec.Code != 400 {
		t.Fatalf("over cap: %d %s", rec.Code, rec.Body)
	}
	if rec := doJSON(t, h, http.MethodPut, path+"/selection", tu, body(180)); rec.Code != 204 {
		t.Fatalf("selection %d: %s", rec.Code, rec.Body)
	}
	selected := readVideoRetention(t, h, path, tu)
	if selected.Policy != "extended" || !selected.CanRevoke || !selected.CoachDue.Equal(base.CoachDue) ||
		selected.PlayerDue.Sub(base.PlayerDue) != 150*24*time.Hour {
		t.Fatalf("athlete-only extension: %+v, base: %+v", selected, base)
	}
	if rec := doJSON(t, h, http.MethodPut, "/v1/coach/me/video-retention-consent", tc, map[string]any{
		"consent": true, "version": retentionConsentVersion,
	}); rec.Code != 204 {
		t.Fatalf("coach consent %d: %s", rec.Code, rec.Body)
	}
	if status := readVideoRetention(t, h, path, tu); !status.CoachDue.Equal(selected.PlayerDue) {
		t.Fatalf("late coach consent: %+v", status)
	}
	if rec := doJSON(t, h, http.MethodPut, path+"/selection", tu, map[string]any{"revoke": true}); rec.Code != 204 {
		t.Fatalf("revoke %d: %s", rec.Code, rec.Body)
	}
	if status := readVideoRetention(t, h, path, tu); status.Policy != "default30" || !status.PlayerDue.Equal(base.PlayerDue) ||
		!status.CoachDue.Equal(base.CoachDue) {
		t.Fatalf("revoked dates: %+v", status)
	}
	var revoked int
	queryRowArgs(t, "SELECT count(*) FROM video_retention_consents WHERE root_id = $1 AND revoked_at IS NOT NULL", []any{review.id}, &revoked)
	if revoked != 1 {
		t.Fatalf("revoked consent record count %d", revoked)
	}
}

func TestVideoRetentionImmediateDeletionAndHold(t *testing.T) {
	_, deleted := retentionCloud(t)
	h := setupConfig(t, func(cfg *config.Config) { cfg.StorageCleanupSecret = "storage-secret" })
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	player := uuid.New()
	tu := token(t, player)
	doJSON(t, h, http.MethodGet, "/v1/me", tu, nil)
	review := seedReview(t, player, coach, "returned", "8 days", "", "8 days")
	path := retentionEndpoint("review", review.id)
	setHold := func(hold bool) {
		t.Helper()
		rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/retention-hold", admin,
			map[string]any{"target": "review", "id": review.id, "hold": hold})
		if rec.Code != 200 {
			t.Fatalf("hold %d: %s", rec.Code, rec.Body)
		}
	}
	setHold(true)
	if rec := doJSON(t, h, http.MethodDelete, path+"/videos", tu, nil); rec.Code != 409 ||
		!strings.Contains(rec.Body.String(), "対応中のため、今は削除できません") || len(deleted()) != 0 {
		t.Fatalf("hold did not block deletion: %d %s", rec.Code, rec.Body)
	}
	setHold(false)
	if rec := doJSON(t, h, http.MethodDelete, path+"/videos", tc, nil); rec.Code != 202 {
		t.Fatalf("coach deletion %d: %s", rec.Code, rec.Body)
	}
	status := readVideoRetention(t, h, path, tu)
	if len(status.Assets) != 2 || len(deleted()) != 1 || deleted()[0] != review.demo {
		t.Fatalf("coach removed other assets: %+v deleted: %v", status, deleted())
	}
	if rec := doJSON(t, h, http.MethodDelete, path+"/videos", tu, nil); rec.Code != 202 {
		t.Fatalf("player deletion %d: %s", rec.Code, rec.Body)
	}
	if rec := doJSON(t, h, http.MethodGet, path+"/videos/video", tu, nil); rec.Code != 404 {
		t.Fatalf("driver still accessible %d: %s", rec.Code, rec.Body)
	}
	if rec := doJSON(t, h, http.MethodGet, path+"/response.txt", tu, nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), "よいところ") {
		t.Fatalf("text lost %d: %s", rec.Code, rec.Body)
	}
	var deletedEvidence int
	queryRowArgs(t, "SELECT count(*) FROM video_deletion_evidence WHERE root_id = $1 AND outcome = 'deleted'", []any{review.id}, &deletedEvidence)
	if deletedEvidence != 2 {
		t.Fatalf("deletion evidence: %d", deletedEvidence)
	}
}

func TestVideoRetentionNoticeClaimsAndLocale(t *testing.T) {
	retentionCloud(t)
	now := time.Now()
	h := setupConfig(t, func(cfg *config.Config) {
		cfg.Clock = func() time.Time { return now }
		cfg.StorageCleanupSecret = "storage-secret"
	})
	coach, player := uuid.New(), uuid.New()
	execSQLArgs(t, "INSERT INTO profiles (id, locale) VALUES ($1, 'en'), ($2, 'ja')", player, coach)
	review := seedReview(t, player, coach, "returned", "30 days", "", "30 days")
	noticeJob := func() int {
		r := httptest.NewRequest(http.MethodPost, "/internal/storage/retention-notices", nil)
		r.Header.Set("X-Storage-Cleanup-Secret", "storage-secret")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusNoContent {
			t.Errorf("notification job %d: %s", w.Code, w.Body)
		}
		return w.Code
	}
	noticeJob()
	noticeJob()
	var notices int
	var language string
	queryRowArgs(t, `SELECT count(*), COALESCE(max(n.title), '') FROM retention_notices p
LEFT JOIN notifications n ON n.id = p.id AND n.recipient_id = $2
WHERE p.root_id = $1 AND p.stage = 'seven_days'`, []any{review.id, player}, &notices, &language)
	if notices != 6 || language != "Your video retention deadline" {
		t.Fatalf("seven-day notices %d %q", notices, language)
	}
	now = now.Add(6 * 24 * time.Hour)
	noticeJob()
	noticeJob()
	queryRowArgs(t, "SELECT count(*) FROM retention_notices WHERE root_id = $1 AND stage = 'one_day'", []any{review.id}, &notices)
	if notices != 6 {
		t.Fatalf("one-day notices %d", notices)
	}
}
