package httpx_test

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/cloudinary"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

// 本体 #1422：退会で使われなくなったファイルは、退会のトランザクションで回収テーブルに削除待ちとして積まれ、
// 応答後の削除が失敗しても日次 storage cleanup が消す。もう一度 cleanup を走らせても何も消し直さない。
// ほかの人の投稿がまだ使っているファイルは積まず、消さない。
func TestWithdrawQueuesMediaAndStorageCleanupRecoversFailedPurge(t *testing.T) {
	image, video, coaching, shared := cloudinary.NewPublicID(), cloudinary.NewPublicID(), coachingVideoID(), cloudinary.NewPublicID()
	var failing atomic.Bool
	failing.Store(true)
	var mu sync.Mutex
	attempts := map[string]int{}
	var deleted []string
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			json.NewEncoder(w).Encode(map[string]any{"resources": []cloudinary.StoredAsset{}})
			return
		}
		ids := r.URL.Query()["public_ids[]"]
		kind := strings.TrimPrefix(r.URL.Path, "/v1_1/demo/resources/")
		mu.Lock()
		defer mu.Unlock()
		for _, id := range ids {
			attempts[id]++
		}
		if failing.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		for _, id := range ids {
			deleted = append(deleted, kind+":"+id)
		}
		json.NewEncoder(w).Encode(map[string]any{"deleted": map[string]string{}})
	}))
	defer cloud.Close()
	h := setupConfig(t, func(c *config.Config) {
		c.StorageCleanupSecret = "storage-secret"
		c.CloudName = "demo"
		c.CloudAPIKey = "key"
		c.CloudAPISecret = "secret"
		c.CloudAPIBase = cloud.URL
	})
	t.Cleanup(func() {
		execSQLArgs(t, `DELETE FROM cloudinary_retirements WHERE public_id = ANY($1)`, []string{image, video, coaching, shared})
	})

	leaver, other := uuid.New(), uuid.New()
	tok := token(t, leaver)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tok, nil); rec.Code != http.StatusOK {
		t.Fatalf("me %d %s", rec.Code, rec.Body.String())
	}
	execSQLArgs(t, `INSERT INTO profiles(id,nickname) VALUES($1,$2)`, other, other.String()[:8])
	execSQLArgs(t, `INSERT INTO posts(id,author_id,kind,title,body,cloudinary_public_id) VALUES
		(gen_random_uuid(),$1,'text','写真','退会で消える',$2),
		(gen_random_uuid(),$1,'video','動画','退会で消える',$3),
		(gen_random_uuid(),$1,'text','共有','退会で消える',$4)`, leaver, image, video, shared)
	// 同じファイルを、退会しない側（商品画像）もまだ使っている。
	product := uuid.New()
	execSQLArgs(t, `INSERT INTO products(id,kind,brand,name,image_url) VALUES($1,'shoe','withdraw',$2,$3)`, product, product.String(), "https://res.cloudinary.com/demo/image/upload/"+shared+".jpg")
	t.Cleanup(func() { execSQLArgs(t, `DELETE FROM products WHERE id=$1`, product) })
	execSQLArgs(t, `INSERT INTO review_requests (id, requester_id, tier, event, focus, video_public_id, status, due_at, plan)
		VALUES (gen_random_uuid(), $1, 'coach', '100m', '{start}', $2, 'returned', now(), 'standard')`, leaver, coaching)
	for _, id := range []string{image, video, coaching, shared} {
		execSQLArgs(t, `INSERT INTO cloudinary_uploads(public_id, owner_id) VALUES($1, $2)`, id, leaver)
	}

	if rec := doJSON(t, h, http.MethodDelete, "/v1/me", tok, map[string]string{"confirm": "退会する"}); rec.Code != http.StatusOK {
		t.Fatalf("withdraw %d %s", rec.Code, rec.Body.String())
	}
	pending := func(id string) (retired, waiting bool) {
		t.Helper()
		queryRowArgs(t, `SELECT EXISTS(SELECT 1 FROM cloudinary_retirements WHERE public_id=$1),
			EXISTS(SELECT 1 FROM cloudinary_retirements WHERE public_id=$1 AND purge_resource IS NOT NULL)`, []any{id}, &retired, &waiting)
		return
	}
	for _, id := range []string{image, video, coaching} {
		if retired, waiting := pending(id); !retired || !waiting {
			t.Fatalf("%s retired=%v waiting=%v, want queued", id, retired, waiting)
		}
		var upload bool
		queryRowArgs(t, `SELECT EXISTS(SELECT 1 FROM cloudinary_uploads WHERE public_id=$1)`, []any{id}, &upload)
		if upload {
			t.Fatalf("upload record of %s remained", id)
		}
	}
	if retired, _ := pending(shared); retired {
		t.Fatal("file still used by another post was queued")
	}

	// 応答後の削除は、再試行（1・2・4秒）を使い切って諦める。それでも削除待ちは残る。
	deadline := time.Now().Add(30 * time.Second)
	for {
		mu.Lock()
		n := attempts[image]
		mu.Unlock()
		if n >= 4 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("immediate purge attempts %d", n)
		}
		time.Sleep(100 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	for _, id := range []string{image, video, coaching} {
		if _, waiting := pending(id); !waiting {
			t.Fatalf("%s left the queue after a failed purge", id)
		}
	}

	failing.Store(false)
	w := cleanupRequest(h, "storage-secret")
	if w.Code != http.StatusOK {
		t.Fatalf("cleanup %d %s", w.Code, w.Body.String())
	}
	var out struct {
		QueuedMedia int `json:"queued_media_deleted"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if out.QueuedMedia != 3 {
		t.Fatalf("queued_media_deleted %d %s", out.QueuedMedia, w.Body.String())
	}
	mu.Lock()
	got := strings.Join(deleted, ",")
	mu.Unlock()
	for _, want := range []string{"image/upload:" + image, "video/upload:" + video, "video/" + cloudinary.CoachingVideoType + ":" + coaching} {
		if !strings.Contains(got, want) {
			t.Fatalf("deleted %s, want %s", got, want)
		}
	}
	if strings.Contains(got, shared) {
		t.Fatal("shared file deleted")
	}
	for _, id := range []string{image, video, coaching} {
		if retired, waiting := pending(id); !retired || waiting {
			t.Fatalf("%s retired=%v waiting=%v after cleanup", id, retired, waiting)
		}
	}

	// 回収後にもう一度走らせても、消し直さない（冪等）。
	mu.Lock()
	before := len(deleted)
	mu.Unlock()
	w = cleanupRequest(h, "storage-secret")
	if w.Code != http.StatusOK {
		t.Fatalf("second cleanup %d %s", w.Code, w.Body.String())
	}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	mu.Lock()
	after := len(deleted)
	mu.Unlock()
	if out.QueuedMedia != 0 || after != before {
		t.Fatalf("second cleanup deleted again: %d, calls %d→%d", out.QueuedMedia, before, after)
	}

	// 回収済みのファイルは、古い画面から付け直せない。
	if _, err := openPool(t).Exec(t.Context(), `INSERT INTO posts(id,author_id,kind,title,body,cloudinary_public_id) VALUES(gen_random_uuid(),$1,'text','再送','古い画面から',$2)`, other, image); err == nil {
		t.Fatal("withdrawn file could be attached again")
	}
}

// 本体 #1422：認証ユーザーの削除に失敗したら、ログベースのアラートが拾う目印（event=withdraw_auth_orphan）と
// user_id を ERROR で残し、deleted_accounts に載る（運営者が孤児を突き合わせる手がかり）。
// 同じトークンで退会をもう一度送ると、認証ユーザーの削除だけをやり直せる（データ側は何も壊れない）。
func TestWithdrawAuthOrphanIsLoggedAndRetryable(t *testing.T) {
	var authFails atomic.Bool
	authFails.Store(true)
	var deletes atomic.Int32
	authSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/auth/v1/user" {
			w.WriteHeader(http.StatusOK)
			return
		}
		if r.Method != http.MethodDelete {
			t.Errorf("method %s", r.Method)
		}
		deletes.Add(1)
		if authFails.Load() {
			http.Error(w, "nope", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(authSrv.Close)
	h := setupConfig(t, func(cfg *config.Config) {
		cfg.SupabaseURL = authSrv.URL
		cfg.SupabaseServiceRoleKey = "service-role-test"
	})
	leaver := uuid.New()
	tok := tokenWithSession(t, leaver, uuid.NewString())
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tok, nil); rec.Code != http.StatusOK {
		t.Fatalf("me %d %s", rec.Code, rec.Body.String())
	}

	var logs strings.Builder
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	withdraw := func() bool {
		t.Helper()
		rec := doJSON(t, h, http.MethodDelete, "/v1/me", tok, map[string]string{"confirm": "退会する"})
		if rec.Code != http.StatusOK {
			t.Fatalf("withdraw %d %s", rec.Code, rec.Body.String())
		}
		var out struct {
			AuthDeleted bool `json:"auth_deleted"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out.AuthDeleted
	}
	if withdraw() {
		t.Fatal("auth user deleted after supabase error")
	}
	line := ""
	for _, l := range strings.Split(logs.String(), "\n") {
		if strings.Contains(l, "event=withdraw_auth_orphan") {
			line = l
		}
	}
	if line == "" || !strings.Contains(line, "level=ERROR") || !strings.Contains(line, "user_id="+leaver.String()) {
		t.Fatalf("orphan log %q in %s", line, logs.String())
	}
	var remembered, profile bool
	queryRowArgs(t, `SELECT EXISTS(SELECT 1 FROM deleted_accounts WHERE id=$1), EXISTS(SELECT 1 FROM profiles WHERE id=$1)`, []any{leaver}, &remembered, &profile)
	if !remembered || profile {
		t.Fatalf("deleted_accounts=%v profile=%v", remembered, profile)
	}

	// 回収：同じ退会をもう一度送ると、認証ユーザーの削除だけをやり直し、データ側は変わらない。
	authFails.Store(false)
	logs.Reset()
	if !withdraw() {
		t.Fatal("retry did not delete the auth user")
	}
	if strings.Contains(logs.String(), "event=withdraw_auth_orphan") {
		t.Fatalf("orphan logged after successful retry: %s", logs.String())
	}
	if deletes.Load() != 2 {
		t.Fatalf("auth deletes %d", deletes.Load())
	}
	queryRowArgs(t, `SELECT EXISTS(SELECT 1 FROM deleted_accounts WHERE id=$1), EXISTS(SELECT 1 FROM profiles WHERE id=$1)`, []any{leaver}, &remembered, &profile)
	if !remembered || profile {
		t.Fatalf("after retry deleted_accounts=%v profile=%v", remembered, profile)
	}
}
