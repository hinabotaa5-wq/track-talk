package httpx_test

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

func TestDeleteAccountRemovesUserData(t *testing.T) {
	h := setup(t)
	authorID := uuid.New()
	otherID := uuid.New()
	author, other := token(t, authorID), token(t, otherID)

	rec := doJSON(t, h, http.MethodDelete, "/v1/me", "", map[string]string{"confirm": "退会する"})
	if rec.Code != 401 {
		t.Fatalf("anon %d", rec.Code)
	}
	rec = doJSON(t, h, http.MethodDelete, "/v1/me", author, map[string]string{"confirm": "やめる"})
	if rec.Code != 422 {
		t.Fatalf("confirm %d %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, h, http.MethodPost, "/v1/posts", author, map[string]any{
		"title": "自分の投稿", "body": "退会で消える本文です",
	})
	if rec.Code != 201 {
		t.Fatalf("author post %d %s", rec.Code, rec.Body.String())
	}
	var authorPost struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &authorPost)

	rec = doJSON(t, h, http.MethodPost, "/v1/posts", other, map[string]any{
		"title": "他人の投稿", "body": "残る本文です",
	})
	if rec.Code != 201 {
		t.Fatalf("other post %d %s", rec.Code, rec.Body.String())
	}
	var otherPost struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &otherPost)

	rec = doJSON(t, h, http.MethodPost, "/v1/posts/"+otherPost.ID+"/comments", author, map[string]string{"body": "残ってはいけないコメント"})
	if rec.Code != 201 {
		t.Fatalf("comment %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodPost, "/v1/posts/"+authorPost.ID+"/comments", other, map[string]string{"body": "投稿ごと消えるコメント"})
	if rec.Code != 201 {
		t.Fatalf("reply %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodPost, "/v1/posts/"+otherPost.ID+"/likes", author, nil)
	if rec.Code != 204 {
		t.Fatalf("like %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodPost, "/v1/posts/"+otherPost.ID+"/saves", author, nil)
	if rec.Code != 204 {
		t.Fatalf("save %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodPost, "/v1/reports", author, map[string]string{
		"target_type": "post", "target_id": otherPost.ID, "reason": "spam", "detail": "",
	})
	if rec.Code != 201 {
		t.Fatalf("report %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodPost, "/v1/me/inquiries", author, map[string]string{
		"category": "other", "subject": "退会前", "body": "問い合わせ本文", "email": "runner@example.com",
	})
	if rec.Code != 201 {
		t.Fatalf("inquiry %d %s", rec.Code, rec.Body.String())
	}

	loc, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Fatal(err)
	}
	starts := time.Now().In(loc).Add(72 * time.Hour)
	starts = time.Date(starts.Year(), starts.Month(), starts.Day(), 18, 0, 0, 0, loc)
	rec = doJSON(t, h, http.MethodPost, "/v1/posts", other, map[string]any{
		"kind": "practice", "body": "残る練習です", "venue": "競技場",
		"starts_at": starts.Format(time.RFC3339), "event": "100m", "capacity": 2, "prefecture": "13",
	})
	if rec.Code != 201 {
		t.Fatalf("practice %d %s", rec.Code, rec.Body.String())
	}
	var practice struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &practice)
	rec = doJSON(t, h, http.MethodPost, "/v1/posts/"+practice.ID+"/practice/applications", author, nil)
	if rec.Code != 201 {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	var applied struct {
		Practice struct {
			MyApplicationID string `json:"my_application_id"`
		} `json:"practice"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &applied)
	applicationID := applied.Practice.MyApplicationID
	rec = doJSON(t, h, http.MethodPost, "/v1/posts/"+practice.ID+"/practice/applications/"+applicationID+"/accept", other, nil)
	if rec.Code != 200 {
		t.Fatalf("accept %d %s", rec.Code, rec.Body.String())
	}
	practiceHeld(t, practice.ID)
	rec = doJSON(t, h, http.MethodPost, "/v1/posts/"+practice.ID+"/practice/dissolve", other, nil)
	if rec.Code != 200 {
		t.Fatalf("dissolve %d %s", rec.Code, rec.Body.String())
	}
	rating := map[string]any{"score": "good", "comment": "時間通りでした"}
	rec = doJSON(t, h, http.MethodPost, "/v1/posts/"+practice.ID+"/practice/applications/"+applicationID+"/rating", author, rating)
	if rec.Code != 201 {
		t.Fatalf("author rate %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodPost, "/v1/posts/"+practice.ID+"/practice/applications/"+applicationID+"/rating", other, map[string]any{"score": "ok", "comment": ""})
	if rec.Code != 200 && rec.Code != 201 {
		t.Fatalf("other rate %d %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, h, http.MethodDelete, "/v1/me", author, map[string]string{"confirm": "退会する"})
	if rec.Code != 200 {
		t.Fatalf("delete %d %s", rec.Code, rec.Body.String())
	}
	var deleted struct {
		AuthDeleted bool `json:"auth_deleted"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &deleted)
	if deleted.AuthDeleted {
		t.Fatal("auth user deleted without service role key")
	}

	rec = doJSON(t, h, http.MethodGet, "/v1/posts/"+authorPost.ID, other, nil)
	if rec.Code != 404 {
		t.Fatalf("author post remains %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodGet, "/v1/posts/"+otherPost.ID, other, nil)
	if rec.Code != 200 {
		t.Fatalf("other post %d %s", rec.Code, rec.Body.String())
	}
	var kept struct {
		LikeCount    int `json:"like_count"`
		CommentCount int `json:"comment_count"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &kept)
	if kept.LikeCount != 0 || kept.CommentCount != 0 {
		t.Fatalf("counts %+v", kept)
	}
	rec = doJSON(t, h, http.MethodGet, "/v1/posts/"+otherPost.ID+"/comments", other, nil)
	var comments struct {
		Comments []any `json:"comments"`
		Meta     struct {
			Total int `json:"total"`
		} `json:"meta"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &comments)
	if rec.Code != 200 || comments.Meta.Total != 0 || len(comments.Comments) != 0 {
		t.Fatalf("comments %d %+v", rec.Code, comments)
	}

	rec = doJSON(t, h, http.MethodGet, "/v1/posts/"+practice.ID, other, nil)
	var practiceLeft struct {
		Practice struct {
			Applications []any `json:"applications"`
		} `json:"practice"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &practiceLeft)
	if rec.Code != 200 || len(practiceLeft.Practice.Applications) != 0 {
		t.Fatalf("practice %d %+v", rec.Code, practiceLeft.Practice)
	}
	rec = doJSON(t, h, http.MethodGet, "/v1/me/practice-reputation", other, nil)
	var reputation struct {
		Good int `json:"good"`
		Ok   int `json:"ok"`
		Bad  int `json:"bad"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &reputation)
	if rec.Code != 200 || reputation.Good != 0 || reputation.Ok != 0 || reputation.Bad != 0 {
		t.Fatalf("reputation %d %+v", rec.Code, reputation)
	}

	// 退会したアカウントのトークンでは、自分のページも開けない（プロフィールを作り直さない）。
	for _, path := range []string{"/v1/me/posts", "/v1/me/saves", "/v1/me/inquiries"} {
		if rec := doJSON(t, h, http.MethodGet, path, author, nil); rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s after withdraw %d %s", path, rec.Code, rec.Body.String())
		}
	}
}

func TestDeleteAccountKeepsPurgeWhenAuthDeleteFails(t *testing.T) {
	authSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/auth/v1/user" {
			w.WriteHeader(http.StatusOK)
			return
		}
		if r.Method != http.MethodDelete {
			t.Errorf("method %s", r.Method)
		}
		http.Error(w, "nope", http.StatusInternalServerError)
	}))
	t.Cleanup(authSrv.Close)

	h := setupConfig(t, func(cfg *config.Config) {
		cfg.SupabaseURL = authSrv.URL
		cfg.SupabaseServiceRoleKey = "service-role-test"
	})
	authorID := uuid.New()
	author := tokenWithSession(t, authorID, uuid.NewString())
	rec := doJSON(t, h, http.MethodPost, "/v1/posts", author, map[string]any{
		"title": "消える投稿", "body": "認証削除に失敗しても投稿は残しません",
	})
	if rec.Code != 201 {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)

	var logs strings.Builder
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	rec = doJSON(t, h, http.MethodDelete, "/v1/me", author, map[string]string{"confirm": "退会する"})
	if rec.Code != http.StatusOK {
		t.Fatalf("delete %d %s", rec.Code, rec.Body.String())
	}
	var deleted struct {
		AuthDeleted bool `json:"auth_deleted"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &deleted)
	if deleted.AuthDeleted {
		t.Fatal("auth user deleted after supabase error")
	}
	if !strings.Contains(logs.String(), authorID.String()) || !strings.Contains(logs.String(), "auth user remains after account purge") {
		t.Fatalf("retry log %s", logs.String())
	}
	rec = doJSON(t, h, http.MethodGet, "/v1/posts/"+created.ID, "", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("purge rolled back %d %s", rec.Code, rec.Body.String())
	}
}

// 退会したあと、手元に残ったトークンでプロフィールを作り直させない。
func TestDeletedAccountTokenCannotRecreateProfile(t *testing.T) {
	h := setup(t)
	ta := token(t, uuid.New())
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", ta, nil); rec.Code != http.StatusOK {
		t.Fatalf("me %d", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodDelete, "/v1/me", ta, map[string]string{"confirm": "退会する"}); rec.Code != http.StatusOK {
		t.Fatalf("withdraw %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/posts", ta, map[string]any{"title": "退会後", "body": "本文"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("post after withdraw %d %s", rec.Code, rec.Body.String())
	}
	// 退会をもう一度送っても（Auth の削除のやり直し）、エラーにならない。
	if rec := doJSON(t, h, http.MethodDelete, "/v1/me", ta, map[string]string{"confirm": "退会する"}); rec.Code != http.StatusOK {
		t.Fatalf("withdraw again %d %s", rec.Code, rec.Body.String())
	}
}

// 退会したコーチが公開一覧に残らないこと（Issue #665 の回帰テスト）。
// 承認済みコーチ＋公開プラン1件＋受付設定（無料相談の受付＋空き状況）を作り、退会後に
// profiles／coach_profiles の行が消え、公開一覧・詳細・サポートプラン一覧のいずれにも
// 出ないことを確かめる。
func TestDeleteAccountRemovesApprovedCoach(t *testing.T) {
	_, deleted := retentionCloud(t)
	h := setupConfig(t, func(c *config.Config) { c.StorageCleanupSecret = "cleanup" })
	coach, tc := consultCoach(t, h)
	if rec := doJSON(t, h, http.MethodPut, "/v1/coach/me/availability", tc, availabilityBody(availabilityDay(2), "available", "")); rec.Code != http.StatusOK {
		t.Fatalf("availability %d %s", rec.Code, rec.Body.String())
	}

	// 退会前は公開一覧・詳細・サポートプラン一覧のすべてに出る。
	if body := doJSON(t, h, http.MethodGet, "/v1/coaches", "", nil).Body.String(); !strings.Contains(body, coach.String()) {
		t.Fatalf("coach missing from public list before withdraw: %s", body)
	}
	if rec := doJSON(t, h, http.MethodGet, "/v1/coaches/"+coach.String(), "", nil); rec.Code != http.StatusOK {
		t.Fatalf("detail before withdraw %d %s", rec.Code, rec.Body.String())
	}
	if body := doJSON(t, h, http.MethodGet, "/v1/coaches/support-plan", "", nil).Body.String(); !strings.Contains(body, coach.String()) {
		t.Fatalf("coach missing from support-plan list before withdraw: %s", body)
	}

	pics := setWithdrawPhotos(t, coach)
	rec := doJSON(t, h, http.MethodDelete, "/v1/me", tc, map[string]string{"confirm": "退会する"})
	if rec.Code != http.StatusOK {
		t.Fatalf("delete %d %s", rec.Code, rec.Body.String())
	}

	if r := cleanupRequest(h, "cleanup"); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	for _, pic := range pics {
		if !slices.Contains(deleted(), pic) {
			t.Fatal("photo deletion missing")
		}
		checkMediaRetired(t, pic, true)
	}
	var profiles, coachProfiles int
	queryRowArgs(t, `SELECT count(*) FROM profiles WHERE id = $1`, []any{coach}, &profiles)
	queryRowArgs(t, `SELECT count(*) FROM coach_profiles WHERE profile_id = $1`, []any{coach}, &coachProfiles)
	if profiles != 0 {
		t.Fatalf("profiles row remains after withdraw")
	}
	if coachProfiles != 0 {
		t.Fatalf("coach_profiles row remains after withdraw")
	}

	if body := doJSON(t, h, http.MethodGet, "/v1/coaches", "", nil).Body.String(); strings.Contains(body, coach.String()) {
		t.Fatalf("coach remains in public list after withdraw: %s", body)
	}
	if rec := doJSON(t, h, http.MethodGet, "/v1/coaches/"+coach.String(), "", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("detail after withdraw %d %s", rec.Code, rec.Body.String())
	}
	if body := doJSON(t, h, http.MethodGet, "/v1/coaches/support-plan", "", nil).Body.String(); strings.Contains(body, coach.String()) {
		t.Fatalf("coach remains in support-plan list after withdraw: %s", body)
	}
}

// 審査待ち（pending）のコーチが退会できること（Issue #1448 の回帰テスト）。
// pending の行は reviewed_at が空で、RetireCoachProfileForWithdraw がそのまま
// withdrawn へ動かすと coach_profiles_check に違反して 500 になっていた。
// 顔写真あり・なしの両方で、退会が成功し行が消えることを確かめる。
func TestDeleteAccountRemovesPendingCoach(t *testing.T) {
	h := setup(t)

	for _, withPhoto := range []bool{true, false} {
		coach := uuid.New()
		tc := token(t, coach)
		if rec := applyCoach(t, h, tc, coachApplicationBody()); rec.Code != http.StatusOK {
			t.Fatalf("apply (photo=%v) %d %s", withPhoto, rec.Code, rec.Body.String())
		}
		if withPhoto {
			withCoachPhoto(t, coach)
		}

		// 退会前の前提：審査待ちで reviewed_at が空の行がある。
		var status string
		var reviewedAt *time.Time
		queryRowArgs(t, `SELECT status, reviewed_at FROM coach_profiles WHERE profile_id = $1`, []any{coach}, &status, &reviewedAt)
		if status != "pending" || reviewedAt != nil {
			t.Fatalf("precondition (photo=%v): status=%s reviewed_at=%v", withPhoto, status, reviewedAt)
		}

		rec := doJSON(t, h, http.MethodDelete, "/v1/me", tc, map[string]string{"confirm": "退会する"})
		if rec.Code != http.StatusOK {
			t.Fatalf("delete (photo=%v) %d %s", withPhoto, rec.Code, rec.Body.String())
		}

		var profiles, coachProfiles int
		queryRowArgs(t, `SELECT count(*) FROM profiles WHERE id = $1`, []any{coach}, &profiles)
		queryRowArgs(t, `SELECT count(*) FROM coach_profiles WHERE profile_id = $1`, []any{coach}, &coachProfiles)
		if profiles != 0 || coachProfiles != 0 {
			t.Fatalf("rows remain after withdraw (photo=%v): profiles=%d coach_profiles=%d", withPhoto, profiles, coachProfiles)
		}
	}
}
