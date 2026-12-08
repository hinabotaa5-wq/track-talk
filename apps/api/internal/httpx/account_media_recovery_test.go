package httpx_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/cloudinary"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

func TestWithdrawRetiresUnusedMediaForStorageCleanup(t *testing.T) {
	now := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	image, video, shared := cloudinary.NewPublicID(), cloudinary.NewPublicID(), cloudinary.NewPublicID()
	coaching := "track-talk-coaching/" + uuid.NewString()
	assets := map[string][]string{
		"/image/upload":                          {image, shared},
		"/video/upload":                          {video},
		"/video/" + cloudinary.CoachingVideoType: {coaching},
	}
	var mu sync.Mutex
	listed := false
	collected := make(map[string]bool)
	fastAttempted := make(chan struct{}, 1)
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodDelete {
			if !listed {
				select {
				case fastAttempted <- struct{}{}:
				default:
				}
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			id := r.URL.Query().Get("public_ids[]")
			collected[id] = true
			_ = json.NewEncoder(w).Encode(map[string]any{"deleted": map[string]string{id: "deleted"}})
			return
		}
		var out []cloudinary.StoredAsset
		for endpoint, ids := range assets {
			if strings.HasSuffix(r.URL.Path, endpoint) {
				listed = true
				for _, id := range ids {
					out = append(out, cloudinary.StoredAsset{PublicID: id, CreatedAt: now.Add(-8 * 24 * time.Hour)})
				}
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"resources": out})
	}))
	defer cloud.Close()

	h := setupConfig(t, func(c *config.Config) {
		c.StorageCleanupSecret = "storage-secret"
		c.Clock = func() time.Time { return now }
		c.CloudName, c.CloudAPIKey, c.CloudAPISecret, c.CloudAPIBase = "demo", "key", "secret", cloud.URL
	})
	uid, tok, _ := planCoach(t, h, 5)
	other := uuid.New()
	for _, id := range []string{image, coaching} {
		grantUpload(t, h, tok, id)
	}
	// Keep these issuance rows outside the withdrawn profile's FK cascade.
	otherToken := token(t, other)
	grantUpload(t, h, otherToken, video)
	grantUpload(t, h, otherToken, shared)
	if rec := applyCoach(t, h, otherToken, coachApplicationBody()); rec.Code != http.StatusOK {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	execSQLArgs(t, `UPDATE coach_profiles SET photo_public_id=$2 WHERE profile_id=$1`, uid, image)
	execSQLArgs(t, `UPDATE coach_profiles SET photo_public_id=$2 WHERE profile_id=$1`, other, shared)
	t.Cleanup(func() {
		execSQLArgs(t, `DELETE FROM cloudinary_retirements WHERE public_id = ANY($1)`, []string{image, video, coaching, shared})
	})
	for _, row := range []struct {
		uid      uuid.UUID
		kind, id string
	}{{uid, "text", image}, {uid, "video", video}, {uid, "text", shared}} {
		execSQLArgs(t, `INSERT INTO posts(id,author_id,kind,title,body,cloudinary_public_id)
			VALUES (gen_random_uuid(),$1,$2,'退会の回収テスト','本文',$3)`, row.uid, row.kind, row.id)
	}
	execSQLArgs(t, `INSERT INTO review_requests(id,requester_id,tier,event,focus,video_public_id,status,due_at)
		VALUES (gen_random_uuid(),$1,'coach','100m',ARRAY['start'],$2,'queued',now()+interval '1 day')`, uid, coaching)

	if rec := doJSON(t, h, http.MethodDelete, "/v1/me", tok, map[string]string{"confirm": "退会する"}); rec.Code != http.StatusOK {
		t.Fatalf("withdraw %d %s", rec.Code, rec.Body.String())
	}
	for _, id := range []string{image, video, coaching, shared} {
		var retired, issued bool
		queryRowArgs(t, `SELECT EXISTS(SELECT 1 FROM cloudinary_retirements WHERE public_id=$1),
			EXISTS(SELECT 1 FROM cloudinary_uploads WHERE public_id=$1)`, []any{id}, &retired, &issued)
		if retired != (id != shared) || issued != (id == shared) {
			t.Fatalf("%s: retired=%t issued=%t", id, retired, issued)
		}
	}

	// 即時経路には失敗を返し、日次回収の一覧取得以降に削除を受け付ける。
	// 日次回収は既に退役した ID を同じ台帳に記録し直しても進行できる。
	select {
	case <-fastAttempted:
	case <-time.After(5 * time.Second):
		t.Fatal("immediate deletion was not attempted")
	}
	rec := cleanupRequest(h, "storage-secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("cleanup %d %s", rec.Code, rec.Body.String())
	}
	var result struct {
		Deleted int `json:"unused_assets_deleted"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || result.Deleted != 3 {
		t.Fatalf("cleanup result: %s (%v)", rec.Body.String(), err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !collected[image] || !collected[video] || !collected[coaching] || collected[shared] {
		t.Fatalf("deleted Cloudinary assets: %v", collected)
	}
}
