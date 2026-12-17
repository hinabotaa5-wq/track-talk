package httpx_test

import (
	"context"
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

func cleanupRequest(h http.Handler, secret string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/internal/storage/cleanup", nil)
	r.Header.Set("X-Storage-Cleanup-Secret", secret)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestStorageCleanupPreservesUserDataAndRecoversFailedDeletion(t *testing.T) {
	now := time.Date(2026, 10, 24, 0, 0, 0, 0, time.UTC)
	live, orphan, recent, removed, productImage := cloudinary.NewPublicID(), cloudinary.NewPublicID(), cloudinary.NewPublicID(), cloudinary.NewPublicID(), cloudinary.NewPublicID()
	failed := true
	var mu sync.Mutex
	var deleted []string
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			mu.Lock()
			defer mu.Unlock()
			id := r.URL.Query().Get("public_ids[]")
			if !failed && id == removed {
				json.NewEncoder(w).Encode(map[string]any{"deleted": map[string]string{id: "not_found"}})
				return
			}
			if failed && id == orphan {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			deleted = append(deleted, id)
			json.NewEncoder(w).Encode(map[string]any{"deleted": map[string]string{id: "deleted"}})
			return
		}
		assets := []cloudinary.StoredAsset{}
		if strings.HasSuffix(r.URL.Path, "/image/upload") {
			for _, id := range []string{live, orphan, recent, removed, productImage} {
				at := now.Add(-49 * time.Hour)
				if id == recent {
					at = now.Add(-47 * time.Hour)
				}
				assets = append(assets, cloudinary.StoredAsset{PublicID: id, CreatedAt: at})
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"resources": assets})
	}))
	defer cloud.Close()
	h := setupConfig(t, func(c *config.Config) {
		c.StorageCleanupSecret = "storage-secret"
		c.CoachingEnabled = false
		c.Clock = func() time.Time { return now }
		c.CloudName = "demo"
		c.CloudAPIKey = "key"
		c.CloudAPISecret = "secret"
		c.CloudAPIBase = cloud.URL
	})
	author := uuid.New()
	execSQLArgs(t, `INSERT INTO profiles(id) VALUES($1)`, author)
	for _, item := range []struct {
		id      string
		deleted bool
	}{{live, false}, {removed, true}} {
		execSQLArgs(t, `INSERT INTO posts(id,author_id,kind,title,body,cloudinary_public_id,created_at,hidden_at,deleted_at) VALUES(gen_random_uuid(),$1,'text','投稿','残す本文',$2,now()-interval '3 years',now(),CASE WHEN $3 THEN now() ELSE NULL END)`, author, item.id, item.deleted)
	}
	injury := uuid.New()
	execSQLArgs(t, `INSERT INTO posts(id,author_id,kind,title,body) VALUES($1,$2,'injury','ケガ','ケガの経過')`, injury, author)
	execSQLArgs(t, `INSERT INTO injury_updates(id,post_id,stage,body) VALUES(gen_random_uuid(),$1,'resting','残す経過')`, injury)
	execSQLArgs(t, `INSERT INTO sense_notes(id,author_id,body) VALUES(gen_random_uuid(),$1,'残す感覚')`, author)
	execSQLArgs(t, `INSERT INTO race_records(id,author_id,raced_on,event,mark,memo) VALUES(gen_random_uuid(),$1,'2020-01-01','100m',1100,'残す記録')`, author)
	product := uuid.New()
	execSQLArgs(t, `INSERT INTO products(id,kind,brand,name,image_url) VALUES($1,'shoe','cleanup',$2,$3)`, product, product.String(), "https://res.cloudinary.com/demo/image/upload/"+productImage+".jpg")
	execSQLArgs(t, `INSERT INTO product_reviews(id,product_id,author_id,rating,body) VALUES(gen_random_uuid(),$1,$2,5,'残すレビュー')`, product, author)
	t.Cleanup(func() {
		execSQLArgs(t, `DELETE FROM product_reviews WHERE product_id=$1`, product)
		execSQLArgs(t, `DELETE FROM products WHERE id=$1`, product)
	})
	insertAgedNotifications(t, author, 100)
	insertAgedNotifications(t, author, 200)
	execSQLArgs(t, `INSERT INTO competitions(id,name,starts_on,prefecture,season_year,organizer_url,source_url,link_label) VALUES(gen_random_uuid(),'古い大会','2025-10-01','47',2025,'https://example.com','https://example.com','要項'),(gen_random_uuid(),'今期大会','2026-10-01','47',2026,'https://example.com','https://example.com','要項')`)
	execSQLArgs(t, `INSERT INTO domestic_majors(country,slug,year,name,category,starts_on,ends_on,schedule_label)
 VALUES('us','us-cleanup-test',2026,'Indoor','open','2026-02-01','2026-02-01','')`)
	t.Cleanup(func() { execSQLArgs(t, `DELETE FROM domestic_majors WHERE slug='us-cleanup-test'`) })
	execSQLArgs(t, `INSERT INTO domestic_majors(slug,year,name,category,starts_on,ends_on,schedule_label) VALUES('cleanup-past',2025,'古い主要大会','open','2026-03-30','2026-03-31',''),('cleanup-cross',2025,'年度をまたぐ大会','open','2026-03-30','2026-04-02','')`)
	t.Cleanup(func() {
		execSQLArgs(t, `DELETE FROM domestic_majors WHERE slug LIKE 'cleanup-%'`)
		execSQLArgs(t, `DELETE FROM competitions WHERE prefecture='47'`)
	})
	if w := cleanupRequest(h, ""); w.Code != 404 {
		t.Fatalf("unauthenticated %d", w.Code)
	}
	if w := cleanupRequest(h, "storage-secret"); w.Code != 200 {
		t.Fatalf("failure %d %s", w.Code, w.Body.String())
	}
	var retiredOrphan bool
	queryRowArgs(t, `SELECT EXISTS(SELECT FROM cloudinary_retirements WHERE public_id=$1)`, []any{orphan}, &retiredOrphan)
	if !retiredOrphan {
		t.Fatal("failed asset reusable")
	}
	mu.Lock()
	if len(deleted) != 1 || deleted[0] != removed {
		mu.Unlock()
		t.Fatal("failed asset blocked subsequent deletion")
	}
	failed = false
	mu.Unlock()
	w := cleanupRequest(h, "storage-secret")
	if w.Code != 200 {
		t.Fatalf("cleanup %d %s", w.Code, w.Body.String())
	}
	mu.Lock()
	got := strings.Join(deleted, ",")
	mu.Unlock()
	if len(deleted) != 2 || !strings.Contains(got, orphan) || !strings.Contains(got, removed) {
		t.Fatalf("deleted %v", deleted)
	}
	var count int
	for _, table := range []string{"posts", "sense_notes", "race_records", "injury_updates", "product_reviews"} {
		queryRowArgs(t, "SELECT count(*) FROM "+table, nil, &count)
		if count == 0 {
			t.Fatalf("protected table %s cleared", table)
		}
	}
	queryRowArgs(t, `SELECT count(*) FROM posts WHERE author_id=$1`, []any{author}, &count)
	if count != 3 {
		t.Fatalf("posts %d", count)
	}
	if read, unread := countNotificationsOf(t, author); read != 0 || unread != 1 {
		t.Fatalf("notifications %d %d", read, unread)
	}
	queryRowArgs(t, `SELECT count(*) FROM competitions WHERE prefecture='47' AND season_year=2025`, nil, &count)
	if count != 0 {
		t.Fatal("past season remained")
	}
	queryRowArgs(t, `SELECT count(*) FROM domestic_majors WHERE slug='us-cleanup-test'`, nil, &count)
	if count != 1 {
		t.Fatal("US indoor meet removed before year end")
	}
	queryRowArgs(t, `SELECT count(*) FROM domestic_majors WHERE slug='cleanup-cross'`, nil, &count)
	if count != 1 {
		t.Fatal("cross-season event removed")
	}
	pool := openPool(t)
	if _, err := pool.Exec(context.Background(), `INSERT INTO posts(id,author_id,kind,title,body,cloudinary_public_id) VALUES(gen_random_uuid(),$1,'text','投稿','古い画面からの再送',$2)`, author, orphan); err == nil {
		t.Fatal("retired file could be attached again")
	}
}

func TestStorageCleanupWaitsForConcurrentPostBeforeDeleting(t *testing.T) {
	id := cloudinary.NewPublicID()
	listed := make(chan struct{}, 1)
	var deleted bool
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			deleted = true
			t.Error("concurrently attached media deleted")
		}
		assets := []cloudinary.StoredAsset{}
		if strings.HasSuffix(r.URL.Path, "/image/upload") {
			assets = append(assets, cloudinary.StoredAsset{PublicID: id, CreatedAt: time.Now().Add(-49 * time.Hour)})
			listed <- struct{}{}
		}
		json.NewEncoder(w).Encode(map[string]any{"resources": assets})
	}))
	defer cloud.Close()
	h := setupConfig(t, func(c *config.Config) {
		c.StorageCleanupSecret = "secret"
		c.CloudName = "demo"
		c.CloudAPIKey = "key"
		c.CloudAPISecret = "secret"
		c.CloudAPIBase = cloud.URL
	})
	author := uuid.New()
	execSQLArgs(t, `INSERT INTO profiles(id) VALUES($1)`, author)
	pool := openPool(t)
	tx, err := pool.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	if _, err = tx.Exec(context.Background(), `INSERT INTO posts(id,author_id,kind,title,body,cloudinary_public_id) VALUES(gen_random_uuid(),$1,'text','投稿','保存中',$2)`, author, id); err != nil {
		t.Fatal(err)
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- cleanupRequest(h, "secret") }()
	select {
	case <-listed:
	case <-time.After(5 * time.Second):
		t.Fatal("assets not listed")
	}
	if err = tx.Commit(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case w := <-done:
		if w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cleanup did not finish")
	}
	if deleted {
		t.Fatal("media deleted")
	}
}

// Only expired histories belonging to deleted accounts are removed, including the no-transaction fallback.
func TestStorageCleanupUnusedBatchLimit(t *testing.T) {
	now := time.Now()
	var mu sync.Mutex
	remaining := map[string]bool{}
	for range 101 {
		remaining[coachingVideoID()] = true
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == "DELETE" {
			delete(remaining, r.URL.Query().Get("public_ids[]"))
			json.NewEncoder(w).Encode(map[string]any{"deleted": map[string]string{r.URL.Query().Get("public_ids[]"): "deleted"}})
			return
		}
		var assets []cloudinary.StoredAsset
		if strings.HasSuffix(r.URL.Path, "/video/authenticated") {
			for id := range remaining {
				assets = append(assets, cloudinary.StoredAsset{PublicID: id, CreatedAt: now.Add(-49 * time.Hour)})
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"resources": assets})
	}))
	defer srv.Close()
	h := setupConfig(t, func(c *config.Config) {
		c.CloudName = "demo"
		c.CloudAPIBase = srv.URL
		c.CloudAPIKey = "key"
		c.CloudAPISecret = "secret"
		c.StorageCleanupSecret = "cleanup"
	})
	author := uuid.New()
	execSQLArgs(t, `INSERT INTO profiles(id) VALUES($1)`, author)
	canceled := coachingVideoID()
	execSQLArgs(t, `INSERT INTO cloudinary_uploads(public_id,owner_id,created_at) VALUES($1,$2,now()-interval '49 hours')`, canceled, author)
	for _, want := range []int{100, 1} {
		r := cleanupRequest(h, "cleanup")
		var out struct {
			N int `json:"unused_assets_deleted"`
		}
		if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &out) != nil || out.N != want {
			t.Fatalf("want %d got %s", want, r.Body.String())
		}
		var exists bool
		queryRowArgs(t, `SELECT EXISTS(SELECT FROM cloudinary_uploads WHERE public_id=$1)`, []any{canceled}, &exists)
		if exists != (want == 100) {
			t.Fatal("missing uploads must only be retired after a full scan")
		}
	}
}

func TestStorageCleanupDocumentConsents(t *testing.T) {
	now := time.Date(2035, 11, 19, 0, 0, 0, 0, time.UTC)
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"resources": []any{}})
	}))
	defer cloud.Close()
	h := setupConfig(t, func(c *config.Config) {
		c.StorageCleanupSecret = "document-cleanup"
		c.Clock = func() time.Time { return now }
		c.CloudName = "demo"
		c.CloudAPIKey = "key"
		c.CloudAPISecret = "secret"
		c.CloudAPIBase = cloud.URL
	})
	execSQLArgs(t, `DELETE FROM document_consents`)
	cutoff := now.AddDate(-5, 0, 0)
	for _, tc := range []struct {
		deleted     bool
		consent     time.Time
		transaction *time.Time
	}{
		{false, cutoff.Add(-time.Hour), nil},
		{true, cutoff.Add(-time.Hour), nil},
		{true, cutoff, nil},
		{true, cutoff.Add(time.Hour), nil},
		{true, cutoff.Add(-time.Hour), &now},
		{true, now, func() *time.Time { v := cutoff.Add(-time.Hour); return &v }()},
	} {
		var deleted *time.Time
		if tc.deleted {
			deleted = &now
		}
		execSQLArgs(t, `INSERT INTO document_consents(user_id,document,version,consented_at,account_deleted_at,last_transaction_at) VALUES($1,'terms','test',$2,$3,$4)`, uuid.New(), tc.consent, deleted, tc.transaction)
	}
	rec := cleanupRequest(h, "document-cleanup")
	var body struct {
		Deleted int64 `json:"document_consents_deleted"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != 200 || body.Deleted != 2 {
		t.Fatalf("cleanup %d %s %v", rec.Code, rec.Body.String(), err)
	}
}

// プレミアムの動画（review_request_videos にだけ入る）は使用中として回収しない（本体 #1151 gap-2）。
// 回収が確定した public_id の発行記録は消し、実在する未紐づけアップロードの発行記録は残す（gap-1）。
func TestStorageCleanupProtectsPremiumVideosAndDropsRetiredUploadRecords(t *testing.T) {
	now := time.Now()
	checkout := coachingVideoID()
	premiumVideo, orphan, recent, backlog := coachingVideoID(), coachingVideoID(), coachingVideoID(), coachingVideoID()
	var mu sync.Mutex
	var deleted []string
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			mu.Lock()
			defer mu.Unlock()
			id := r.URL.Query().Get("public_ids[]")
			deleted = append(deleted, id)
			json.NewEncoder(w).Encode(map[string]any{"deleted": map[string]string{id: "deleted"}})
			return
		}
		assets := []cloudinary.StoredAsset{}
		if strings.HasSuffix(r.URL.Path, "/video/"+cloudinary.CoachingVideoType) {
			for _, id := range []string{premiumVideo, orphan, checkout} {
				assets = append(assets, cloudinary.StoredAsset{PublicID: id, CreatedAt: now.Add(-49 * time.Hour)})
			}
			assets = append(assets, cloudinary.StoredAsset{PublicID: recent, CreatedAt: now.Add(-47 * time.Hour)})
		}
		json.NewEncoder(w).Encode(map[string]any{"resources": assets})
	}))
	defer cloud.Close()
	h := setupConfig(t, func(c *config.Config) {
		c.StorageCleanupSecret = "storage-secret"
		c.CloudName = "demo"
		c.CloudAPIKey = "key"
		c.CloudAPISecret = "secret"
		c.CloudAPIBase = cloud.URL
	})
	seedNexusSale(t, "CA", "NY")
	execSQLArgs(t, `UPDATE commerce_us_checkouts SET video_public_ids=ARRAY[$1::text] WHERE video_public_ids=ARRAY['fixture']`, checkout)
	requester, coach, request := uuid.New(), uuid.New(), uuid.New()
	execSQLArgs(t, `INSERT INTO profiles(id) VALUES($1),($2)`, requester, coach)
	execSQLArgs(t, `INSERT INTO review_requests (id, requester_id, tier, event, focus, video_public_id, status, due_at, coach_id, returned_at, plan)
		VALUES ($1, $2, 'coach', '100m', '{}', NULL, 'returned', now(), $3, now(), 'premium')`, request, requester, coach)
	execSQLArgs(t, `INSERT INTO review_request_video_groups (request_id, position, kind, title) VALUES ($1, 1, 'race', 'レース全体')`, request)
	execSQLArgs(t, `INSERT INTO review_request_videos (request_id, position, group_position, video_public_id) VALUES ($1, 1, 1, $2)`, request, premiumVideo)
	for _, id := range []string{premiumVideo, orphan, recent, backlog} {
		execSQLArgs(t, `INSERT INTO cloudinary_uploads(public_id, owner_id) VALUES($1, $2)`, id, requester)
	}
	// 以前の回収で実資産は消えたが、発行記録だけが残っている分。
	execSQLArgs(t, `INSERT INTO cloudinary_retirements(public_id) VALUES($1)`, backlog)

	if w := cleanupRequest(h, "storage-secret"); w.Code != 200 {
		t.Fatalf("cleanup %d %s", w.Code, w.Body.String())
	}
	mu.Lock()
	got := append([]string(nil), deleted...)
	mu.Unlock()
	if len(got) != 1 || got[0] != orphan {
		t.Fatalf("deleted %v, want only %s", got, orphan)
	}
	var retired bool
	queryRowArgs(t, `SELECT EXISTS(SELECT 1 FROM cloudinary_retirements WHERE public_id=$1)`, []any{premiumVideo}, &retired)
	if retired {
		t.Fatal("premium video retired")
	}
	for _, c := range []struct {
		id   string
		want bool
	}{{premiumVideo, true}, {recent, true}, {orphan, false}, {backlog, false}} {
		var exists bool
		queryRowArgs(t, `SELECT EXISTS(SELECT 1 FROM cloudinary_uploads WHERE public_id=$1)`, []any{c.id}, &exists)
		if exists != c.want {
			t.Fatalf("upload record %s exists=%v, want %v", c.id, exists, c.want)
		}
	}
}

func TestStorageCleanupOrphanTranslations(t *testing.T) {
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"resources": []any{}})
	}))
	defer cloud.Close()
	h := setupConfig(t, func(c *config.Config) {
		c.StorageCleanupSecret = "cleanup"

		c.CloudName = "demo"
		c.CloudAPIKey = "key"
		c.CloudAPISecret = "secret"
		c.CloudAPIBase = cloud.URL
	})
	execSQLArgs(t, `INSERT INTO coaching_translation_items(ref_type,ref_id,item_key,source_hash,state,translation_version,updated_at)
SELECT CASE WHEN i=1002 THEN 'unknown' ELSE (ARRAY['message','review','consultation'])[i%3+1] END,gen_random_uuid(),'orphan-test','hash','done',1,
CASE WHEN i=1003 THEN now() ELSE now()-interval '25 hours' END FROM generate_series(1,1003) i`)
	for _, want := range []int{1000, 1, 0} {
		rec := cleanupRequest(h, "cleanup")
		var out struct {
			Deleted int `json:"translation_items_deleted"`
		}
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil || out.Deleted != want {
			t.Fatalf("want %d got %s", want, rec.Body.String())
		}
	}
	var n int
	queryRowArgs(t, `SELECT count(*) FROM coaching_translation_items WHERE item_key='orphan-test' AND (ref_type='unknown' OR updated_at>now()-interval '24 hours')`, nil, &n)
	if n != 2 {
		t.Fatal(n)
	}
}

func seedWithdrawalTranslation(t *testing.T, kind string, id any) {
	execSQLArgs(t, `INSERT INTO coaching_translation_items(ref_type,ref_id,item_key,source_hash,state,translation_version) VALUES($1,$2,'withdraw-test','hash','done',1)`, kind, id)
}
func checkWithdrawalTranslation(t *testing.T, kind string, id any, want int) {
	var n int
	queryRowArgs(t, `SELECT count(*) FROM coaching_translation_items WHERE ref_type=$1 AND ref_id=$2 AND item_key='withdraw-test'`, []any{kind, id}, &n)
	if n != want {
		t.Fatalf("%s items %d want %d", kind, n, want)
	}
}
