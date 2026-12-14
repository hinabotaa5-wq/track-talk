package httpx

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/auth"
	"github.com/hinata/track-talk/apps/api/internal/cloudinary"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/migrate"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestVideoDownloadLimitsAndLiveAPI(t *testing.T) {
	dsn := testDBDSN(t)
	if err := config.RequireLocalDatabase(dsn); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		t.Skipf("test database unavailable: %v", err)
	}
	if err := migrate.Up(dsn); err != nil {
		t.Fatal(err)
	}
	video, err := os.ReadFile("../../../web/public/samples/vertical.mp4")
	if err != nil {
		t.Fatal(err)
	}
	player, id, asset := uuid.New(), uuid.New(), cloudinary.NewCoachingPublicID()
	if _, err := pool.Exec(ctx, "INSERT INTO profiles (id) VALUES ($1)", player); err != nil {
		t.Fatal(err)
	}
	defer pool.Exec(context.Background(), "DELETE FROM profiles WHERE id = $1", player)
	defer pool.Exec(context.Background(), "DELETE FROM video_download_audit WHERE user_id = $1", player)
	if _, err := pool.Exec(ctx, `INSERT INTO review_requests
(id, requester_id, tier, event, focus, status, due_at, video_public_id)
VALUES ($1, $2, 'coach', '100m', ARRAY['start'], 'in_review', now() + interval '1 day', $3)`, id, player, asset); err != nil {
		t.Fatal(err)
	}

	reached := make(chan struct{}, 2)
	release := make(chan struct{})
	var unblock sync.Once
	defer unblock.Do(func() { close(release) })
	transport := downloadTransport(func(r *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()
		rec.Header().Set("Content-Type", "video/mp4")
		http.ServeContent(rec, r, "video.mp4", time.Time{}, bytes.NewReader(video))
		if r.Header.Get("Range") == "bytes=128-" {
			reached <- struct{}{}
			<-release
		}
		return rec.Result(), nil
	})
	s := &Server{pool: pool, q: db.New(pool), cloud: cloudinary.Client{Cloud: "test", Secret: "test-only", HTTP: &http.Client{Transport: transport}}}
	router := chi.NewRouter()
	router.Get("/health", s.health)
	path := "/v1/me/video-retention/review/" + id.String() + "/videos/video"
	router.Get("/v1/me/video-retention/{kind}/{id}/videos/{asset}", s.downloadVideoRetention)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer local-test-player" {
			r = r.WithContext(withUser(r.Context(), auth.Identity{UserID: player}))
		}
		router.ServeHTTP(w, r)
	}))
	defer server.Close()
	defer unblock.Do(func() { close(release) })

	request := func(authorize bool, rangeHeader string) (int, []byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+path, nil)
		if err != nil {
			return 0, nil, err
		}
		if authorize {
			req.Header.Set("Authorization", "Bearer local-test-player")
		}
		req.Header.Set("Range", rangeHeader)
		res, err := server.Client().Do(req)
		if err != nil {
			return 0, nil, err
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		return res.StatusCode, body, err
	}
	if status, _, err := request(false, ""); err != nil || status != 401 {
		t.Fatalf("unauthenticated: %d %v", status, err)
	}
	if status, body, err := request(true, ""); err != nil || status != 200 || !bytes.Equal(body, video) {
		t.Fatalf("full MP4: %d, %d bytes, %v", status, len(body), err)
	}
	probe := func() time.Duration {
		t.Helper()
		start := time.Now()
		for range 40 {
			res, err := server.Client().Get(server.URL + "/health")
			if err != nil {
				t.Fatal(err)
			}
			io.Copy(io.Discard, res.Body)
			res.Body.Close()
			if res.StatusCode != 200 {
				t.Fatalf("health: %d", res.StatusCode)
			}
		}
		return time.Since(start)
	}
	baseline := min(probe(), probe(), probe())
	var work sync.WaitGroup
	for range 2 {
		work.Go(func() {
			if status, body, err := request(true, "bytes=128-"); err != nil || status != 206 || !bytes.Equal(body, video[128:]) {
				t.Errorf("parallel range: %d, %d bytes, %v", status, len(body), err)
			}
		})
	}
	for range 2 {
		select {
		case <-reached:
		case <-time.After(5 * time.Second):
			t.Fatal("two download requests failed to reach the upstream")
		}
	}
	if status, _, err := request(true, ""); err != nil || status != 429 {
		t.Errorf("third concurrent download: %d %v", status, err)
	}
	concurrent := min(probe(), probe(), probe())
	unblock.Do(func() { close(release) })
	work.Wait()
	t.Logf("MP4 %d bytes; 40 /health responses with PostgreSQL: %v baseline, %v with two downloads (%.2fx)",
		len(video), baseline, concurrent, float64(concurrent)/float64(baseline))
	if concurrent > 2*baseline {
		t.Error("health responses took more than twice the baseline")
	}

	// 完了記録はハンドラが本文を書き終えた後に UPDATE する。Content-Length 付きの
	// 応答はクライアントが全バイトを受け取った時点でハンドラがまだ戻っていない
	// ことがあるため、記録が揃うまで短く待つ（CI で 1〜2 件のまま読む揺れがあった）。
	var completed int
	for deadline := time.Now().Add(5 * time.Second); ; {
		err = pool.QueryRow(ctx, "SELECT count(*) FROM video_download_audit WHERE user_id = $1 AND succeeded", player).Scan(&completed)
		if err != nil || completed == 3 || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil || completed != 3 {
		t.Fatalf("audit records: %d %v", completed, err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO video_download_audit
(user_id, root_type, root_id, asset_id, completed_at, succeeded)
SELECT $1, 'review', $2, $3, now(), true FROM generate_series(1, 17)`, player, id, asset); err != nil {
		t.Fatal(err)
	}
	if status, _, err := request(true, ""); err != nil || status != 429 {
		t.Errorf("twenty-first download today: %d %v", status, err)
	}
}
