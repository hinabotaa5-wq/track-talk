package httpx_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/hinata/track-talk/apps/api/internal/httpx"
)

// 本体 #2193: 大会実況スレッド（kind=meet）へのコメントは、添削回答と同じ連絡先チェックを通す。
// 連絡先・誘導（URL・メール・電話番号・SNS の ID）を含むコメントは投稿・編集とも止まり、通常の応援コメントは通る。
// コミュニティの投稿へのコメントは対象外（従来どおり）。
func TestMeetCommentContactCheck(t *testing.T) {
	h := setup(t)
	ctx := context.Background()
	pool := openPool(t)
	seedSystemProfile(t, pool)

	author, other := uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO profiles (id) VALUES ($1), ($2)`, author, other); err != nil {
		t.Fatal(err)
	}
	meetPost, textPost := uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO posts (id, author_id, title, body, kind) VALUES ($1, $2, '大会スレッド', '', 'meet'), ($3, $4, '投稿', '本文', 'text')`,
		meetPost, httpx.SystemProfileID, textPost, author); err != nil {
		t.Fatal(err)
	}
	to := token(t, other)
	commentPath := "/v1/posts/" + meetPost.String() + "/comments"
	count := func() int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM comments WHERE post_id = $1`, meetPost).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	for _, body := range []string{
		"速報はこちら https://example.com/result",
		"詳しくは example.jp で",
		"連絡ください runner@example.com",
		"電話 090-1234-5678",
		"インスタ @fast_runner_01 フォローして",
		"LINE ID: runner123",
	} {
		rec := doJSON(t, h, http.MethodPost, commentPath, to, map[string]string{"body": body})
		if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"body"`) || !strings.Contains(rec.Body.String(), "連絡先らしきもの") {
			t.Fatalf("contact comment %q = %d %s", body, rec.Code, rec.Body.String())
		}
	}
	if n := count(); n != 0 {
		t.Fatalf("blocked comments saved = %d", n)
	}

	// 通常の応援・記録のコメントは従来どおり投稿できる。
	var created struct {
		ID string `json:"id"`
	}
	for _, body := range []string{"がんばれ！", "10.52 で自己ベスト更新おめでとう", "ラップ 12.1 12.3 12.4 安定してる", "スタートライン、緊張感すごい", "2組目の3レーン速い"} {
		rec := doJSON(t, h, http.MethodPost, commentPath, to, map[string]string{"body": body})
		if rec.Code != http.StatusCreated {
			t.Fatalf("normal comment %q = %d %s", body, rec.Code, rec.Body.String())
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(); n != 5 {
		t.Fatalf("normal comments = %d, want 5", n)
	}

	// 編集で連絡先を足すことはできず、本文は変わらない。通常の編集はできる。
	rec := doJSON(t, h, http.MethodPatch, "/v1/comments/"+created.ID, to, map[string]string{"body": "続きは https://example.com で"})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "連絡先らしきもの") {
		t.Fatalf("contact edit = %d %s", rec.Code, rec.Body.String())
	}
	var body string
	if err := pool.QueryRow(ctx, `SELECT body FROM comments WHERE id = $1`, created.ID).Scan(&body); err != nil {
		t.Fatal(err)
	}
	if body != "2組目の3レーン速い" {
		t.Fatalf("body after blocked edit = %q", body)
	}
	if rec := doJSON(t, h, http.MethodPatch, "/v1/comments/"+created.ID, to, map[string]string{"body": "2組目の3レーン速かった"}); rec.Code != http.StatusOK {
		t.Fatalf("normal edit = %d %s", rec.Code, rec.Body.String())
	}
	// 他人のコメントの編集は従来どおり 403（連絡先チェックより前に情報を漏らさない）。
	if rec := doJSON(t, h, http.MethodPatch, "/v1/comments/"+created.ID, token(t, author), map[string]string{"body": "書き換え"}); rec.Code != http.StatusForbidden {
		t.Fatalf("other's edit = %d %s", rec.Code, rec.Body.String())
	}

	// コミュニティの投稿へのコメントは対象外（従来どおり）。
	if rec := doJSON(t, h, http.MethodPost, "/v1/posts/"+textPost.String()+"/comments", to, map[string]string{"body": "参考 https://example.com"}); rec.Code != http.StatusCreated {
		t.Fatalf("text post comment = %d %s", rec.Code, rec.Body.String())
	}
}
