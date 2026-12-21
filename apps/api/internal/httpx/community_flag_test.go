package httpx_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/internal/httpx"
)

// 無料コミュニティの提供フラグ（本体 #1962・#2207）。閉鎖中は作成系 API が 404 になり、
// 募集投稿による全員へのベル・プッシュ通知も成立しない。投稿の一覧・保存一覧・商品レビューの
// 読み取りも 404 になり、大会実況（kind=meet）以外の投稿は、書いた本人と運営だけが読める。
// 削除・管理用の非表示と、大会実況の閲覧・コメント・通報は残る。

func setupNoCommunity(t *testing.T) http.Handler {
	return setupConfig(t, func(cfg *config.Config) { cfg.CommunityEnabled = false })
}

func TestCommunityRoutesAreHiddenUntilEnabled(t *testing.T) {
	h := setupNoCommunity(t)
	tok := token(t, uuid.New())
	id := "00000000-0000-0000-0000-000000000001"
	routes := []struct {
		method, path, tok string
	}{
		{http.MethodPost, "/v1/posts", tok},
		{http.MethodPost, "/v1/posts/youtube", tok},
		{http.MethodPost, "/v1/posts/instagram", tok},
		{http.MethodPost, "/v1/posts/x", tok},
		{http.MethodPost, "/v1/uploads/video", tok},
		{http.MethodPost, "/v1/uploads/video/status", tok},
		{http.MethodPatch, "/v1/posts/" + id, tok},
		{http.MethodGet, "/v1/practice", ""},
		{http.MethodPost, "/v1/posts/" + id + "/practice/applications", tok},
		{http.MethodPost, "/v1/posts/" + id + "/practice/applications/" + id + "/accept", tok},
		{http.MethodPost, "/v1/posts/" + id + "/practice/applications/" + id + "/decline", tok},
		{http.MethodPost, "/v1/posts/" + id + "/practice/applications/" + id + "/rating", tok},
		{http.MethodPost, "/v1/posts/" + id + "/practice/dissolve", tok},
		{http.MethodPost, "/v1/products/" + id + "/reviews", tok},
		{http.MethodPost, "/v1/product-requests", tok},
		// 閉鎖中の読み取り（本体 #2207）。ログインの有無にかかわらず閉じる。
		{http.MethodGet, "/v1/posts", ""},
		{http.MethodGet, "/v1/posts", tok},
		{http.MethodGet, "/v1/posts?pagination=cursor", ""},
		{http.MethodGet, "/v1/posts?kind=recruitment", ""},
		{http.MethodGet, "/v1/me/saves", tok},
		{http.MethodGet, "/v1/me/saves?pagination=cursor", tok},
		{http.MethodGet, "/v1/products/ranking?kind=spike", ""},
		{http.MethodGet, "/v1/products/" + id + "/reviews", ""},
	}
	for _, route := range routes {
		t.Run(route.method+" "+route.path, func(t *testing.T) {
			rec := doJSON(t, h, route.method, route.path, route.tok, map[string]any{})
			if rec.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want 404; body=%s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestCommunityClosedKeepsReadingDeletionAndMeetComments(t *testing.T) {
	h := setupNoCommunity(t)
	ctx := context.Background()
	pool := openPool(t)
	seedSystemProfile(t, pool)

	author, other, admin := uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO profiles (id, is_admin) VALUES ($1, false), ($2, false), ($3, true)`, author, other, admin); err != nil {
		t.Fatal(err)
	}
	textPost, meetPost, commentID := uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO posts (id, author_id, title, body, kind) VALUES ($1, $2, '過去の投稿', '本文', 'text'), ($3, $4, '大会スレッド', '', 'meet')`,
		textPost, author, meetPost, httpx.SystemProfileID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO comments (id, post_id, author_id, body) VALUES ($1, $2, $3, '過去のコメント')`, commentID, textPost, other); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO post_likes (post_id, user_id) VALUES ($1, $2)`, textPost, other); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO post_saves (post_id, user_id) VALUES ($1, $2)`, textPost, other); err != nil {
		t.Fatal(err)
	}
	ta, to, tad := token(t, author), token(t, other), token(t, admin)

	// 募集投稿は作れず、全員ベル通知も発生しない。
	rec := doJSON(t, h, http.MethodPost, "/v1/posts", ta, map[string]any{
		"kind": "recruitment", "title": "仲間募集", "body": "本文",
		"prefectures": []string{"13"}, "schedule": "毎週火曜",
	})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("recruitment create %d %s", rec.Code, rec.Body.String())
	}
	var notifications int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM notifications`).Scan(&notifications); err != nil {
		t.Fatal(err)
	}
	if notifications != 0 {
		t.Fatalf("notifications = %d, want 0", notifications)
	}

	// 通常投稿へのコメント・いいね・保存の付与は 404。
	if rec := doJSON(t, h, http.MethodPost, "/v1/posts/"+textPost.String()+"/comments", to, map[string]string{"body": "コメント"}); rec.Code != http.StatusNotFound {
		t.Fatalf("comment on text post %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/posts/"+textPost.String()+"/likes", ta, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("like text post %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/posts/"+textPost.String()+"/saves", ta, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("save text post %d %s", rec.Code, rec.Body.String())
	}

	// 大会実況へのコメントは従来どおりできる。
	if rec := doJSON(t, h, http.MethodPost, "/v1/posts/"+meetPost.String()+"/comments", to, map[string]string{"body": "実況コメント"}); rec.Code != http.StatusCreated {
		t.Fatalf("comment on meet post %d %s", rec.Code, rec.Body.String())
	}

	// 投稿の一覧と、通常投稿の詳細・コメントは、ログインなし・他人では読めない（本体 #2207）。
	for _, path := range []string{"/v1/posts", "/v1/posts/" + textPost.String(), "/v1/posts/" + textPost.String() + "/comments"} {
		for _, tok := range []string{"", to} {
			if rec := doJSON(t, h, http.MethodGet, path, tok, nil); rec.Code != http.StatusNotFound {
				t.Fatalf("GET %s (token=%t) = %d, want 404; %s", path, tok != "", rec.Code, rec.Body.String())
			}
		}
	}
	// 書いた本人（削除のため）と運営（通報の対応のため）は、通常投稿の詳細とコメントを読める。
	for _, tok := range []string{ta, tad} {
		for _, path := range []string{"/v1/posts/" + textPost.String(), "/v1/posts/" + textPost.String() + "/comments"} {
			if rec := doJSON(t, h, http.MethodGet, path, tok, nil); rec.Code != http.StatusOK {
				t.Fatalf("GET %s as author/admin = %d %s", path, rec.Code, rec.Body.String())
			}
		}
	}
	// 大会実況はログインなしでも読める。商品の一覧（運営が登録する内容）も残る。
	for _, path := range []string{"/v1/posts/" + meetPost.String(), "/v1/posts/" + meetPost.String() + "/comments", "/v1/products"} {
		if rec := doJSON(t, h, http.MethodGet, path, "", nil); rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body.String())
		}
	}
	// 自分の投稿一覧は本人だけのもので、閉鎖中も読める（削除の入口）。
	if rec := doJSON(t, h, http.MethodGet, "/v1/me/posts", ta, nil); rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/me/posts = %d %s", rec.Code, rec.Body.String())
	}

	// いいね・保存の取り消し、自分のコメント編集・削除は残る。
	if rec := doJSON(t, h, http.MethodDelete, "/v1/posts/"+textPost.String()+"/likes", to, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("unlike %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodDelete, "/v1/posts/"+textPost.String()+"/saves", to, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("unsave %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPatch, "/v1/comments/"+commentID.String(), to, map[string]string{"body": "編集後"}); rec.Code != http.StatusOK {
		t.Fatalf("edit own comment %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodDelete, "/v1/comments/"+commentID.String(), to, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete own comment %d %s", rec.Code, rec.Body.String())
	}

	// 大会実況の通報と管理者の非表示は残る。読めない通常投稿は、他人からは通報できない（本人が読めるものだけ通報できる）。
	if rec := doJSON(t, h, http.MethodPost, "/v1/reports", to, map[string]string{
		"target_type": "post", "target_id": meetPost.String(), "reason": "spam", "detail": "",
	}); rec.Code != http.StatusCreated && rec.Code != http.StatusOK && rec.Code != http.StatusNoContent {
		t.Fatalf("report meet post %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/reports", to, map[string]string{
		"target_type": "post", "target_id": textPost.String(), "reason": "spam", "detail": "",
	}); rec.Code != http.StatusNotFound {
		t.Fatalf("report closed text post %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/posts/"+textPost.String()+"/hide", tad, nil); rec.Code != http.StatusOK && rec.Code != http.StatusNoContent {
		t.Fatalf("admin hide %d %s", rec.Code, rec.Body.String())
	}

	// 自分の投稿の削除は残る（非表示後でも本人は消せる）。
	if rec := doJSON(t, h, http.MethodDelete, "/v1/posts/"+textPost.String(), ta, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete own post %d %s", rec.Code, rec.Body.String())
	}
}

// 投稿用の動画を閉じていても、添削の申込みは同じ状態確認APIを使う。
func TestCommunityClosedCoachingVideoStatus(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setupNoCommunity(t)
	owner := token(t, uuid.New())
	rec := doJSON(t, h, http.MethodPost, "/v1/uploads/coaching-video?eager=1", owner, nil)
	var signed struct {
		PublicID string `json:"public_id"`
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &signed) != nil || signed.PublicID == "" {
		t.Fatalf("sign %d", rec.Code)
	}
	const path = "/v1/uploads/video/status"
	check := func(tok, id string, want int) {
		t.Helper()
		rec := doJSON(t, h, http.MethodPost, path, tok, map[string]string{"public_id": id})
		var status struct {
			Ready bool `json:"ready"`
		}
		if rec.Code != want || want == 200 && (json.Unmarshal(rec.Body.Bytes(), &status) != nil || !status.Ready) {
			t.Fatalf("status %d want %d: %s", rec.Code, want, rec.Body.String())
		}
	}
	check(owner, signed.PublicID, 200)
	check(token(t, uuid.New()), signed.PublicID, 422)
	check(owner, "track-talk/"+uuid.NewString(), 404)
}

func TestCoachingVideoStatusHiddenWithoutCoaching(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setupConfig(t, func(c *config.Config) { c.CoachingEnabled = false })
	owner := token(t, uuid.New())
	id := signedCoachingVideo(t, h, owner)
	if rec := doJSON(t, h, http.MethodPost, "/v1/uploads/video/status", owner, map[string]string{"public_id": id}); rec.Code != 404 {
		t.Fatalf("status %d", rec.Code)
	}
}

// 県ページの中身はクラブチームの募集だけなので、閉鎖中は県名だけを返し、募集は空にする（本体 #2207）。
func TestCommunityClosedPrefecturePageHidesRecruitments(t *testing.T) {
	h := setupNoCommunity(t)
	ctx := context.Background()
	pool := openPool(t)
	author := uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO profiles (id) VALUES ($1)`, author); err != nil {
		t.Fatal(err)
	}
	post := uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO posts (id, author_id, title, body, kind) VALUES ($1, $2, 'クラブ募集', '本文', 'recruitment')`, post, author); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO recruitment_details (post_id, schedule) VALUES ($1, '毎週火曜')`, post); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO recruitment_prefectures (post_id, prefecture, position) VALUES ($1, '13', 0)`, post); err != nil {
		t.Fatal(err)
	}
	rec := doJSON(t, h, http.MethodGet, "/v1/prefectures/13", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("prefecture page %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Prefecture       map[string]string `json:"prefecture"`
		Recruitments     []json.RawMessage `json:"recruitments"`
		RecruitmentTotal int64             `json:"recruitment_total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Prefecture["code"] != "13" || body.Prefecture["name"] == "" {
		t.Fatalf("prefecture = %v", body.Prefecture)
	}
	if body.Recruitments == nil || len(body.Recruitments) != 0 || body.RecruitmentTotal != 0 {
		t.Fatalf("recruitments = %v total = %d, want empty", body.Recruitments, body.RecruitmentTotal)
	}
}
