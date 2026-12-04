package httpx_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/cloudinary"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/jackc/pgx/v5/pgconn"
)

// 本体 #1159（防御監査 API-4031-04）：review_request_videos の退役ガード（migration 000205）で、
// 回収（日次 storage cleanup）とプレミアム申込の並行が、どちらが先でも決定的に閉じることを確かめる。

// retireGuardCleanup は、プレミアムの動画1本（作成から8日）だけを Cloudinary の一覧に出す回収の環境を作る。
// listed は一覧を返したとき、deleted は削除要求を受けた ID を記録する。
func retireGuardCleanup(t *testing.T, video string) (http.Handler, chan struct{}, func() []string) {
	t.Helper()
	listed := make(chan struct{}, 4)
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
			assets = append(assets, cloudinary.StoredAsset{PublicID: video, CreatedAt: time.Now().Add(-8 * 24 * time.Hour)})
			listed <- struct{}{}
		}
		json.NewEncoder(w).Encode(map[string]any{"resources": assets})
	}))
	t.Cleanup(cloud.Close)
	h := setupConfig(t, func(c *config.Config) {
		c.StorageCleanupSecret = "storage-secret"
		c.CloudName = "demo"
		c.CloudAPIKey = "key"
		c.CloudAPISecret = "secret"
		c.CloudAPIBase = cloud.URL
	})
	return h, listed, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), deleted...)
	}
}

// seedPremiumParent は、動画行の親（支払い待ちのプレミアム依頼と1つ目のグループ）と、動画の発行記録を作る。
func seedPremiumParent(t *testing.T, video string) (request uuid.UUID) {
	t.Helper()
	requester, coach := uuid.New(), uuid.New()
	request = uuid.New()
	execSQLArgs(t, `INSERT INTO profiles(id,nickname) VALUES($1,$2),($3,$4)`, requester, requester.String()[:8], coach, coach.String()[:8])
	execSQLArgs(t, `INSERT INTO review_requests (id, requester_id, tier, event, focus, video_public_id, status, due_at, coach_id, plan)
		VALUES ($1, $2, 'coach', '100m', '{}', NULL, 'awaiting_payment', now(), $3, 'premium')`, request, requester, coach)
	execSQLArgs(t, `INSERT INTO review_request_video_groups (request_id, position, kind, title) VALUES ($1, 1, 'race', 'レース全体')`, request)
	execSQLArgs(t, `INSERT INTO cloudinary_uploads(public_id, owner_id) VALUES($1, $2)`, video, requester)
	return request
}

func retireState(t *testing.T, video string) (retired, uploadRecord, attached bool) {
	t.Helper()
	queryRowArgs(t, `SELECT EXISTS(SELECT 1 FROM cloudinary_retirements WHERE public_id=$1),
		EXISTS(SELECT 1 FROM cloudinary_uploads WHERE public_id=$1),
		EXISTS(SELECT 1 FROM review_request_videos WHERE video_public_id=$1)`, []any{video}, &retired, &uploadRecord, &attached)
	return
}

// T3：申込（動画行の挿入）が先。挿入した Tx を未コミットのまま保持して回収を走らせると、回収はガードのロック
// （media-retire:）で待ち、コミット後に「使用中」と判定して、退役・Cloudinary 削除・発行記録の削除のいずれもしない。
// 挿入側がロールバックした場合だけは、回収が通常どおり退役を完了する。
func TestPremiumVideoInsertBeforeCleanupKeepsVideo(t *testing.T) {
	for _, commit := range []bool{true, false} {
		name := "commit"
		if !commit {
			name = "rollback"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			video := coachingVideoID()
			h, listed, deleted := retireGuardCleanup(t, video)
			request := seedPremiumParent(t, video)
			pool := openPool(t)
			tx, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(ctx)
			if _, err := tx.Exec(ctx, `INSERT INTO review_request_videos (request_id, position, group_position, video_public_id) VALUES ($1, 1, 1, $2)`, request, video); err != nil {
				t.Fatal(err)
			}
			done := make(chan *httptest.ResponseRecorder, 1)
			go func() { done <- cleanupRequest(h, "storage-secret") }()
			select {
			case <-listed:
			case <-time.After(5 * time.Second):
				t.Fatal("assets not listed")
			}
			// 挿入側がロックを持っている間、回収は確定できない。
			select {
			case w := <-done:
				t.Fatalf("cleanup finished while the insert was open: %d %s", w.Code, w.Body.String())
			case <-time.After(500 * time.Millisecond):
			}
			if retired, _, _ := retireState(t, video); retired {
				t.Fatal("retired while the insert was open")
			}
			if commit {
				err = tx.Commit(ctx)
			} else {
				err = tx.Rollback(ctx)
			}
			if err != nil {
				t.Fatal(err)
			}
			select {
			case w := <-done:
				if w.Code != 200 {
					t.Fatalf("cleanup %d %s", w.Code, w.Body.String())
				}
			case <-time.After(5 * time.Second):
				t.Fatal("cleanup did not finish")
			}
			retired, uploadRecord, attached := retireState(t, video)
			got := deleted()
			if commit {
				if retired || !uploadRecord || !attached || len(got) != 0 {
					t.Fatalf("commit: retired=%v upload=%v attached=%v deleted=%v", retired, uploadRecord, attached, got)
				}
			} else {
				if !retired || uploadRecord || attached || len(got) != 1 || got[0] != video {
					t.Fatalf("rollback: retired=%v upload=%v attached=%v deleted=%v", retired, uploadRecord, attached, got)
				}
			}
		})
	}
}

// T4：回収が先。実際の回収で退役が確定した（退役記録あり・発行記録なし・実体削除済み）動画を、
// 申込と同じ挿入で紐づけようとすると 23514／cloudinary_media_retired で拒まれ、行は残らない。
func TestPremiumVideoInsertAfterCleanupRejected(t *testing.T) {
	ctx := context.Background()
	video := coachingVideoID()
	h, _, deleted := retireGuardCleanup(t, video)
	request := seedPremiumParent(t, video)
	if w := cleanupRequest(h, "storage-secret"); w.Code != 200 {
		t.Fatalf("cleanup %d %s", w.Code, w.Body.String())
	}
	if retired, uploadRecord, _ := retireState(t, video); !retired || uploadRecord {
		t.Fatalf("cleanup did not retire: retired=%v upload=%v", retired, uploadRecord)
	}
	if got := deleted(); len(got) != 1 || got[0] != video {
		t.Fatalf("deleted %v", got)
	}
	pool := openPool(t)
	_, err := pool.Exec(ctx, `INSERT INTO review_request_videos (request_id, position, group_position, video_public_id) VALUES ($1, 1, 1, $2)`, request, video)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23514" || pgErr.ConstraintName != "cloudinary_media_retired" {
		t.Fatalf("retired video insert not rejected: %v", err)
	}
	if _, _, attached := retireState(t, video); attached {
		t.Fatal("retired video attached")
	}
}

// T6：API 経由で発火したときの見え方。並行窓の瞬間（Tx 外の発行記録確認と Cloudinary の存在確認は通ったが、
// 挿入の前に回収が退役を確定した）と等価な状態として、発行記録と実体を残したまま退役記録だけを置く。
// プレミアム申込は既存の MapDBError により 422 validation_error と既存文言になり、依頼は作られない。
func TestPremiumRequestWithRetiredVideoReturns422(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	setPremiumPrice(t, coach, 8000)
	requester, tu := demoRequester(t, h, admin)
	body := premiumBody(t, h, tu, coach, g("race", 1), g("start", 2))
	videos := premiumVideosOf(body)
	execSQLArgs(t, `INSERT INTO cloudinary_retirements(public_id) VALUES($1)`, videos[2])
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, body)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "validation_error") ||
		!strings.Contains(rec.Body.String(), "保存期限が過ぎた画像・動画です。ファイルを選び直してアップロードしてください") {
		t.Fatalf("want 422 retired: %d %s", rec.Code, rec.Body.String())
	}
	var requests, attached, groups int
	queryRowArgs(t, `SELECT (SELECT count(*) FROM review_requests WHERE requester_id=$1),
		(SELECT count(*) FROM review_request_videos WHERE video_public_id = ANY($2)),
		(SELECT count(*) FROM review_request_video_groups g JOIN review_requests r ON r.id=g.request_id WHERE r.requester_id=$1)`,
		[]any{requester, videos}, &requests, &attached, &groups)
	if requests != 0 || attached != 0 || groups != 0 {
		t.Fatalf("rows left requests=%d videos=%d groups=%d", requests, attached, groups)
	}
	// 退役していない動画に差し替えれば、同じ申込は通る（T5 の一部）。
	premiumGroupsOf(body)[1]["videos"].([]map[string]any)[1]["video_public_id"] = signedCoachingVideo(t, h, tu)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, body); rec.Code != http.StatusCreated {
		t.Fatalf("create after replacing %d %s", rec.Code, rec.Body.String())
	}
}
