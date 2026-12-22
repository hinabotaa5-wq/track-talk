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
)

// 特集ページの証拠リンク・証拠画像とコーチが選ぶ写真（本体 #1413）。
// T1〜T6・T15・T17 を確かめる（T7 は既存の特集のテストがそのまま通ること）。

// fakeGalleryCloudinary は、写真が Cloudinary に届いているように答え、消した ID を記録する。
// ID に "notready" を含む写真だけは届いていない（404）ことにする。
// 本体 #1456：UUID が 00000404- で始まる写真は届いていない（404）、badf0000- で始まる写真は届いているが
// 形式が許可外（拒否→purge の対象）ということにする（どちらも ID の形式は正しい）。
func fakeGalleryCloudinary(t *testing.T) func() []string {
	t.Helper()
	var mu sync.Mutex
	var deleted []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			mu.Lock()
			deleted = append(deleted, r.URL.Query()["public_ids[]"]...)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"deleted":{}}`))
			return
		}
		if !strings.Contains(r.URL.Path, "/resources/image/upload/track-talk/") || strings.Contains(r.URL.Path, "notready") || strings.Contains(r.URL.Path, "/00000404-") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/badf0000-") {
			_, _ = w.Write([]byte(`{"resource_type":"image","format":"exe","bytes":1024}`))
			return
		}
		_, _ = w.Write([]byte(`{"resource_type":"image","format":"jpg","bytes":1024}`))
	}))
	t.Cleanup(srv.Close)
	t.Setenv("CLOUDINARY_CLOUD_NAME", "demo")
	t.Setenv("CLOUDINARY_API_KEY", "key")
	t.Setenv("CLOUDINARY_API_SECRET", "secret")
	t.Setenv("CLOUDINARY_API_BASE", srv.URL)
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), deleted...)
	}
}

func grantedImage(t *testing.T, h http.Handler, tok string) string {
	t.Helper()
	id := "track-talk/" + uuid.NewString()
	grantUpload(t, h, tok, id)
	return id
}

func storedProfilePhotos(t *testing.T, id uuid.UUID) []string {
	t.Helper()
	var ids []string
	queryRowArgs(t, `SELECT profile_photo_public_ids FROM coach_profiles WHERE profile_id = $1`, []any{id}, &ids)
	return ids
}

func storedProof(t *testing.T, id uuid.UUID) (*string, *string) {
	t.Helper()
	var u, img *string
	queryRowArgs(t, `SELECT proof_url, proof_image_public_id FROM coach_profiles WHERE profile_id = $1`, []any{id}, &u, &img)
	return u, img
}

func putPhotos(t *testing.T, h http.Handler, tok string, ids []string) *httptest.ResponseRecorder {
	t.Helper()
	return doJSON(t, h, http.MethodPut, "/v1/coach/me/photos", tok, map[string]any{"photo_public_ids": ids})
}

// publicCoachByID は、公開のコーチ一覧から id のコーチを返す。
func publicCoachByID(t *testing.T, h http.Handler, id uuid.UUID) map[string]any {
	t.Helper()
	rec := doJSON(t, h, http.MethodGet, "/v1/coaches", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("coaches %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Coaches []map[string]any `json:"coaches"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	for _, c := range out.Coaches {
		if c["id"] == id.String() {
			return c
		}
	}
	t.Fatalf("coach %s not public: %s", id, rec.Body.String())
	return nil
}

func stringsOf(t *testing.T, v any) []string {
	t.Helper()
	raw, ok := v.([]any)
	if !ok {
		t.Fatalf("not an array: %#v", v)
	}
	out := make([]string, 0, len(raw))
	for _, x := range raw {
		out = append(out, x.(string))
	}
	return out
}

func applicationOf(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out struct {
		Application map[string]any `json:"application"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Application == nil {
		t.Fatalf("application missing %v %s", err, rec.Body.String())
	}
	return out.Application
}

// waitDeleted は、裏で消す処理を少し待って、消した ID の一覧を返す。
func waitDeleted(get func() []string, want int) []string {
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if got := get(); len(got) >= want {
			return got
		}
		time.Sleep(20 * time.Millisecond)
	}
	return get()
}

// T1・T2・T3・T15：写真の全置換、順序、上限、形式・他人宛て・未完了・重複の拒否、外した写真の掃除。
func TestCoachProfilePhotos(t *testing.T) {
	deleted := fakeGalleryCloudinary(t)
	h := setup(t)
	tadmin := adminToken(t, h)

	// 応募する前は登録できない（setCoachPhoto と同じ）。
	before := uuid.New()
	tb := token(t, before)
	if rec := putPhotos(t, h, tb, []string{grantedImage(t, h, tb)}); rec.Code != http.StatusConflict {
		t.Fatalf("before apply %d %s", rec.Code, rec.Body.String())
	}

	id, tc := approvedReviewCoach(t, h, tadmin)
	p := []string{grantedImage(t, h, tc), grantedImage(t, h, tc), grantedImage(t, h, tc), grantedImage(t, h, tc)}

	// T1：4件が保存でき、応答と公開 JSON が順序どおり。
	rec := putPhotos(t, h, tc, p)
	if rec.Code != http.StatusOK {
		t.Fatalf("4 photos %d %s", rec.Code, rec.Body.String())
	}
	app := applicationOf(t, rec)
	if got := stringsOf(t, app["profile_photo_public_ids"]); strings.Join(got, ",") != strings.Join(p, ",") {
		t.Fatalf("response ids %v", got)
	}
	urls := stringsOf(t, publicCoachByID(t, h, id)["profile_photo_urls"])
	if len(urls) != 4 {
		t.Fatalf("public urls %v", urls)
	}
	for i, u := range urls {
		if !strings.HasSuffix(u, "/"+p[i]) || strings.Contains(u, "c_fill") {
			t.Fatalf("public url %d %s (want %s, aspect kept)", i, u, p[i])
		}
	}

	// T2：5件はエラーで、値は変わらない。
	five := append(append([]string(nil), p...), grantedImage(t, h, tc))
	if rec := putPhotos(t, h, tc, five); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "photo_public_ids") {
		t.Fatalf("5 photos %d %s", rec.Code, rec.Body.String())
	}
	// T3：不正な形式。
	if rec := putPhotos(t, h, tc, []string{"../x"}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad id %d %s", rec.Code, rec.Body.String())
	}
	// T15：他人宛てに発行された写真。
	other := token(t, uuid.New())
	if rec := putPhotos(t, h, tc, []string{grantedImage(t, h, other)}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("other's upload %d %s", rec.Code, rec.Body.String())
	}
	// T15：Cloudinary に届いていない写真。
	notReady := "track-talk/notready-" + uuid.NewString()
	grantUpload(t, h, tc, notReady)
	if rec := putPhotos(t, h, tc, []string{notReady}); rec.Code < 400 {
		t.Fatalf("not ready %d %s", rec.Code, rec.Body.String())
	}
	// T15：重複。
	if rec := putPhotos(t, h, tc, []string{p[0], p[0]}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("duplicate %d %s", rec.Code, rec.Body.String())
	}
	if got := storedProfilePhotos(t, id); strings.Join(got, ",") != strings.Join(p, ",") {
		t.Fatalf("stored changed after errors %v", got)
	}
	if got := deleted(); len(got) != 0 {
		t.Fatalf("deleted on errors %v", got)
	}

	// 並べ替え・一部の削除（登録済みの写真は発行記録が無くなっていても並びに残せる）。外した写真は消す。
	execSQLArgs(t, `DELETE FROM cloudinary_uploads WHERE public_id = $1`, p[3])
	rec = putPhotos(t, h, tc, []string{p[3], p[1]})
	if rec.Code != http.StatusOK {
		t.Fatalf("reorder %d %s", rec.Code, rec.Body.String())
	}
	if got := storedProfilePhotos(t, id); strings.Join(got, ",") != p[3]+","+p[1] {
		t.Fatalf("stored after reorder %v", got)
	}
	if got := waitDeleted(deleted, 2); len(got) != 2 || !contains(got, p[0]) || !contains(got, p[2]) {
		t.Fatalf("deleted %v", got)
	}

	// T15：他で使っている写真は外しても消さない（他人の投稿の写真）。
	shared := grantedImage(t, h, tc)
	if rec := putPhotos(t, h, tc, []string{p[3], p[1], shared}); rec.Code != http.StatusOK {
		t.Fatalf("add shared %d %s", rec.Code, rec.Body.String())
	}
	grantUpload(t, h, other, shared)
	if rec := doJSON(t, h, http.MethodPost, "/v1/posts", other, map[string]any{"title": "写真の投稿", "body": "", "image_public_id": shared}); rec.Code != http.StatusCreated {
		t.Fatalf("other's post %d %s", rec.Code, rec.Body.String())
	}
	countBefore := len(deleted())
	// T1：0件で全消去。
	rec = putPhotos(t, h, tc, []string{})
	if rec.Code != http.StatusOK {
		t.Fatalf("clear %d %s", rec.Code, rec.Body.String())
	}
	if got := stringsOf(t, publicCoachByID(t, h, id)["profile_photo_urls"]); len(got) != 0 {
		t.Fatalf("public after clear %v", got)
	}
	got := waitDeleted(deleted, countBefore+2)
	if contains(got, shared) || !contains(got, p[3]) || !contains(got, p[1]) {
		t.Fatalf("deleted after clear %v (shared %s must stay)", got, shared)
	}
	// 本文に配列が無いときはエラー。
	if rec := doJSON(t, h, http.MethodPut, "/v1/coach/me/photos", tc, map[string]any{}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("missing %d %s", rec.Code, rec.Body.String())
	}
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// 使っている写真は、ストレージの回収（使用中の判定）でも使用中として数える。
func TestCoachGalleryMediaCountsAsInUse(t *testing.T) {
	fakeGalleryCloudinary(t)
	h := setup(t)
	tadmin := adminToken(t, h)
	id, tc := approvedReviewCoach(t, h, tadmin)
	photo := grantedImage(t, h, tc)
	if rec := putPhotos(t, h, tc, []string{photo}); rec.Code != http.StatusOK {
		t.Fatalf("photos %d %s", rec.Code, rec.Body.String())
	}
	proof := grantedImage(t, h, tadmin)
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+id.String()+"/proof", tadmin, map[string]any{"proof_url": "https://worldathletics.org/athletes/x", "proof_image_public_id": proof}); rec.Code != http.StatusOK {
		t.Fatalf("proof %d %s", rec.Code, rec.Body.String())
	}
	// 回収済みにされたファイルは、写真の並びにも証拠画像にも付け直せない（guard_retired_media と同じ守り）。
	retired := grantedImage(t, h, tc)
	execSQLArgs(t, `INSERT INTO cloudinary_retirements (public_id) VALUES ($1)`, retired)
	if rec := putPhotos(t, h, tc, []string{photo, retired}); rec.Code == http.StatusOK {
		t.Fatalf("retired photo accepted %s", rec.Body.String())
	}
	if got := storedProfilePhotos(t, id); len(got) != 1 || got[0] != photo {
		t.Fatalf("stored %v", got)
	}
	retiredProof := grantedImage(t, h, tadmin)
	execSQLArgs(t, `INSERT INTO cloudinary_retirements (public_id) VALUES ($1)`, retiredProof)
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+id.String()+"/proof", tadmin, map[string]any{"proof_image_public_id": retiredProof}); rec.Code == http.StatusOK {
		t.Fatalf("retired proof accepted %s", rec.Body.String())
	}
}

// T4・T5・T6・T17：運営の証拠設定。権限、URL の検証、解除、運営者宛てでない画像の拒否、履歴、コーチ側の経路で変わらないこと。
func TestCoachProofAdmin(t *testing.T) {
	deleted := fakeGalleryCloudinary(t)
	h := setup(t)
	tadmin := adminToken(t, h)
	id, tc := approvedReviewCoach(t, h, tadmin)
	url := "/v1/admin/coaching/coaches/" + id.String() + "/proof"
	proofURL := "https://worldathletics.org/athletes/japan/example-1"

	// T4：コーチ本人・選手・未認証は通らない。
	img := grantedImage(t, h, tadmin)
	body := map[string]any{"proof_url": proofURL, "proof_image_public_id": img}
	if rec := doJSON(t, h, http.MethodPost, url, tc, body); rec.Code != http.StatusForbidden {
		t.Fatalf("coach %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, url, token(t, uuid.New()), body); rec.Code != http.StatusForbidden {
		t.Fatalf("player %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, url, "", body); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous %d %s", rec.Code, rec.Body.String())
	}
	if u, i := storedProof(t, id); u != nil || i != nil {
		t.Fatalf("changed by non-admin %v %v", u, i)
	}

	// T17：運営者宛てでない（コーチ本人に発行された）画像はエラー。
	coachImg := grantedImage(t, h, tc)
	if rec := doJSON(t, h, http.MethodPost, url, tadmin, map[string]any{"proof_url": proofURL, "proof_image_public_id": coachImg}); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "proof_image_public_id") {
		t.Fatalf("coach's upload %d %s", rec.Code, rec.Body.String())
	}

	// T4：管理者で成功し、更新後の application（coachProfileJSON）を返す。
	rec := doJSON(t, h, http.MethodPost, url, tadmin, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin %d %s", rec.Code, rec.Body.String())
	}
	app := applicationOf(t, rec)
	if app["proof_url"] != proofURL || !strings.HasSuffix(app["proof_image_url"].(string), "/"+img) {
		t.Fatalf("response %v %v", app["proof_url"], app["proof_image_url"])
	}
	pub := publicCoachByID(t, h, id)
	if pub["proof_url"] != proofURL || !strings.HasSuffix(pub["proof_image_url"].(string), "/"+img) {
		t.Fatalf("public %v %v", pub["proof_url"], pub["proof_image_url"])
	}
	// 管理画面の一覧にも現在の値が出る。
	if list := doJSON(t, h, http.MethodGet, "/v1/admin/coach-applications?status=approved", tadmin, nil).Body.String(); !strings.Contains(list, proofURL) || !strings.Contains(list, `"proof_image_url":"https://`) {
		t.Fatalf("admin list %s", list)
	}

	// T17：履歴は特集指定と同じく source=handler・前後の状態つきで1件残る。
	var action, source string
	var after string
	queryRowArgs(t, `SELECT action, source, after_state::text FROM admin_actions WHERE target_id = $1 AND action = 'coach.proof' ORDER BY created_at DESC LIMIT 1`, []any{id.String()}, &action, &source, &after)
	if action != "coach.proof" || source != "handler" || !strings.Contains(after, proofURL) || !strings.Contains(after, img) {
		t.Fatalf("audit %s %s %s", action, source, after)
	}

	// T5：https 以外（http 含む）・userinfo 付き・ホスト無し・長すぎる URL はエラー。
	for _, bad := range []string{"javascript:alert(1)", "http://worldathletics.org/athletes/x", "ftp://example.com/x", "https://user:pw@example.com/", "https://", "example.com/x", "https://example.com/" + strings.Repeat("a", 300)} {
		if rec := doJSON(t, h, http.MethodPost, url, tadmin, map[string]any{"proof_url": bad, "proof_image_public_id": img}); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "proof_url") {
			t.Fatalf("bad url %q %d %s", bad, rec.Code, rec.Body.String())
		}
	}
	if u, i := storedProof(t, id); u == nil || *u != proofURL || i == nil || *i != img {
		t.Fatalf("changed by bad input %v %v", u, i)
	}

	// T6：コーチのプロフィール更新に proof 系を混ぜても変わらない（未知の項目として 400 で断られる）。
	update := map[string]any{
		"name": "テストコーチ", "events": []string{"100m"}, "best_record": "100m 10秒50", "achievements": "全国大会出場",
		"sns_urls": []string{"https://www.instagram.com/example_coach/"}, "hitokoto": "よろしく",
		"proof_url": "https://evil.example.com/", "proof_image_public_id": coachImg, "proof_image_url": "https://evil.example.com/x.png",
	}
	if rec := doJSON(t, h, http.MethodPut, "/v1/coach/me/profile", tc, update); rec.Code == http.StatusOK {
		t.Fatalf("profile update with proof accepted %s", rec.Body.String())
	}
	if u, i := storedProof(t, id); u == nil || *u != proofURL || i == nil || *i != img {
		t.Fatalf("changed by coach profile update %v %v", u, i)
	}
	// 応募の経路（自力応募は閉じている＝409）からも変わらない。
	if rec := applyCoach(t, h, tc, map[string]any{"proof_url": "https://evil.example.com/", "proof_image_public_id": coachImg}); rec.Code == http.StatusOK {
		t.Fatalf("application accepted %s", rec.Body.String())
	}
	if u, i := storedProof(t, id); u == nil || *u != proofURL || i == nil || *i != img {
		t.Fatalf("changed by application %v %v", u, i)
	}

	// 画像の差し替えで前の画像を消す。
	img2 := grantedImage(t, h, tadmin)
	if rec := doJSON(t, h, http.MethodPost, url, tadmin, map[string]any{"proof_url": proofURL, "proof_image_public_id": img2}); rec.Code != http.StatusOK {
		t.Fatalf("replace %d %s", rec.Code, rec.Body.String())
	}
	if got := waitDeleted(deleted, 1); len(got) != 1 || got[0] != img {
		t.Fatalf("deleted %v", got)
	}
	// 同じ画像のまま URL だけ変えるときは、発行記録が無くなっていても通る。
	execSQLArgs(t, `DELETE FROM cloudinary_uploads WHERE public_id = $1`, img2)
	if rec := doJSON(t, h, http.MethodPost, url, tadmin, map[string]any{"proof_url": proofURL + "?v=2", "proof_image_public_id": img2}); rec.Code != http.StatusOK {
		t.Fatalf("same image %d %s", rec.Code, rec.Body.String())
	}

	// T5：空で解除できる。公開 JSON も空になる。
	rec = doJSON(t, h, http.MethodPost, url, tadmin, map[string]any{"proof_url": "", "proof_image_public_id": nil})
	if rec.Code != http.StatusOK {
		t.Fatalf("clear %d %s", rec.Code, rec.Body.String())
	}
	if u, i := storedProof(t, id); u != nil || i != nil {
		t.Fatalf("not cleared %v %v", u, i)
	}
	pub = publicCoachByID(t, h, id)
	if pub["proof_url"] != "" || pub["proof_image_url"] != "" {
		t.Fatalf("public after clear %v %v", pub["proof_url"], pub["proof_image_url"])
	}
	if got := waitDeleted(deleted, 2); len(got) != 2 || got[1] != img2 {
		t.Fatalf("deleted after clear %v", got)
	}

	// 存在しないコーチは 404、型の違う値はフィールドエラー。
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+uuid.NewString()+"/proof", tadmin, map[string]any{"proof_url": proofURL}); rec.Code != http.StatusNotFound {
		t.Fatalf("missing coach %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, url, tadmin, map[string]any{"proof_url": 3}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("number %d %s", rec.Code, rec.Body.String())
	}
}

func postAdminPhotos(t *testing.T, h http.Handler, tok string, id uuid.UUID, body any) *httptest.ResponseRecorder {
	t.Helper()
	return doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+id.String()+"/photos", tok, body)
}

// 本体 #1456 T1〜T13：運営がコーチの写真（最大4枚）を設定する。
// T14（コーチ側 PUT /v1/coach/me/photos の挙動不変）は TestCoachProfilePhotos が無変更で通ることで確かめる。
func TestCoachProfilePhotosAdmin(t *testing.T) {
	deleted := fakeGalleryCloudinary(t)
	h := setup(t)
	tadmin := adminToken(t, h)
	id, tc := approvedReviewCoach(t, h, tadmin)
	ids := func(v ...string) map[string]any { return map[string]any{"photo_public_ids": append([]string{}, v...)} }

	// T10：コーチ本人・一般ユーザー・未認証は拒否され、値は変わらない。
	img := grantedImage(t, h, tadmin)
	if rec := postAdminPhotos(t, h, tc, id, ids(img)); rec.Code != http.StatusForbidden {
		t.Fatalf("coach %d %s", rec.Code, rec.Body.String())
	}
	if rec := postAdminPhotos(t, h, token(t, uuid.New()), id, ids(img)); rec.Code != http.StatusForbidden {
		t.Fatalf("player %d %s", rec.Code, rec.Body.String())
	}
	if rec := postAdminPhotos(t, h, "", id, ids(img)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous %d %s", rec.Code, rec.Body.String())
	}
	if got := storedProfilePhotos(t, id); len(got) != 0 {
		t.Fatalf("changed by non-admin %v", got)
	}

	// T1：2枚を設定。応答の ids・URL が並び順どおりで、DB とも一致する。
	a, b := img, grantedImage(t, h, tadmin)
	rec := postAdminPhotos(t, h, tadmin, id, ids(a, b))
	if rec.Code != http.StatusOK {
		t.Fatalf("set %d %s", rec.Code, rec.Body.String())
	}
	app := applicationOf(t, rec)
	if got := stringsOf(t, app["profile_photo_public_ids"]); strings.Join(got, ",") != a+","+b {
		t.Fatalf("response ids %v", got)
	}
	urls := stringsOf(t, app["profile_photo_urls"])
	if len(urls) != 2 || !strings.HasSuffix(urls[0], "/"+a) || !strings.HasSuffix(urls[1], "/"+b) {
		t.Fatalf("response urls %v", urls)
	}
	if got := storedProfilePhotos(t, id); strings.Join(got, ",") != a+","+b {
		t.Fatalf("stored %v", got)
	}
	// 管理画面の一覧にも現在の ids と URL が並び順で出る（補足1）。
	var list struct {
		Applications []map[string]any `json:"applications"`
	}
	if err := json.Unmarshal(doJSON(t, h, http.MethodGet, "/v1/admin/coach-applications?status=approved", tadmin, nil).Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, x := range list.Applications {
		if x["profile_id"] != id.String() {
			continue
		}
		found = true
		if got := stringsOf(t, x["profile_photo_public_ids"]); strings.Join(got, ",") != a+","+b {
			t.Fatalf("list ids %v", got)
		}
		if got := stringsOf(t, x["profile_photo_urls"]); len(got) != 2 || !strings.HasSuffix(got[0], "/"+a) || !strings.HasSuffix(got[1], "/"+b) {
			t.Fatalf("list urls %v", got)
		}
	}
	if !found {
		t.Fatalf("coach not in admin list")
	}

	// T12：admin_actions に coach.photos で変更前後が残る。
	var source, before, after string
	queryRowArgs(t, `SELECT source, before_state::text, after_state::text FROM admin_actions WHERE target_id = $1 AND action = 'coach.photos' ORDER BY created_at DESC LIMIT 1`, []any{id.String()}, &source, &before, &after)
	if source != "handler" || !strings.Contains(before, `"profile_photo_public_ids": []`) || !strings.Contains(after, a) || !strings.Contains(after, b) {
		t.Fatalf("audit %s before=%s after=%s", source, before, after)
	}

	// T2：並び替え。既に並んでいる写真は発行記録が無くても残せる。
	execSQLArgs(t, `DELETE FROM cloudinary_uploads WHERE public_id = ANY($1)`, []string{a, b})
	if rec := postAdminPhotos(t, h, tadmin, id, ids(b, a)); rec.Code != http.StatusOK {
		t.Fatalf("reorder %d %s", rec.Code, rec.Body.String())
	}
	if got := storedProfilePhotos(t, id); strings.Join(got, ",") != b+","+a {
		t.Fatalf("stored after reorder %v", got)
	}
	if got := deleted(); len(got) != 0 {
		t.Fatalf("deleted on reorder %v", got)
	}

	// T4〜T8：エラーでは値が変わらない。
	want := b + "," + a
	five := []string{b, a, grantedImage(t, h, tadmin), grantedImage(t, h, tadmin), grantedImage(t, h, tadmin)}
	other := token(t, uuid.New())
	notReady := "track-talk/00000404-" + uuid.NewString()[9:]
	grantUpload(t, h, tadmin, notReady)
	for _, c := range []struct {
		name string
		body any
		code int
		msg  string
	}{
		{"T4 five", ids(five...), http.StatusUnprocessableEntity, "写真は4枚まで登録できます"},
		{"T5 duplicate", ids(b, b), http.StatusUnprocessableEntity, "同じ写真が重なっています"},
		{"T6 bad id", ids("../x"), http.StatusUnprocessableEntity, "photo_public_ids"},
		{"T7 missing", map[string]any{}, http.StatusUnprocessableEntity, "写真を指定してください"},
		{"T7 null", map[string]any{"photo_public_ids": nil}, http.StatusUnprocessableEntity, "写真を指定してください"},
		{"T8 other's upload", ids(b, grantedImage(t, h, other)), http.StatusUnprocessableEntity, "photo_public_ids"},
		{"T8 coach's upload", ids(grantedImage(t, h, tc)), http.StatusUnprocessableEntity, "photo_public_ids"},
		{"bad json type", map[string]any{"photo_public_ids": []any{1}}, http.StatusBadRequest, "JSONが不正です"},
	} {
		rec := postAdminPhotos(t, h, tadmin, id, c.body)
		if rec.Code != c.code || !strings.Contains(rec.Body.String(), c.msg) {
			t.Fatalf("%s: %d %s", c.name, rec.Code, rec.Body.String())
		}
		if got := storedProfilePhotos(t, id); strings.Join(got, ",") != want {
			t.Fatalf("%s: stored changed %v", c.name, got)
		}
	}
	// T8：Cloudinary 未到達は資産準備エラーで、値は変わらない。
	if rec := postAdminPhotos(t, h, tadmin, id, ids(b, notReady)); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "写真が見つかりません") {
		t.Fatalf("not ready %d %s", rec.Code, rec.Body.String())
	}
	if got := storedProfilePhotos(t, id); strings.Join(got, ",") != want {
		t.Fatalf("not ready: stored changed %v", got)
	}
	// T8：拒否される写真（許可外の形式）は資産準備エラーで、Cloudinary から purge される。
	bad := "track-talk/badf0000-" + uuid.NewString()[9:]
	grantUpload(t, h, tadmin, bad)
	if rec := postAdminPhotos(t, h, tadmin, id, ids(b, bad)); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "対応していないファイル形式です") {
		t.Fatalf("rejected %d %s", rec.Code, rec.Body.String())
	}
	if got := storedProfilePhotos(t, id); strings.Join(got, ",") != want {
		t.Fatalf("rejected: stored changed %v", got)
	}
	if got := waitDeleted(deleted, 1); len(got) != 1 || got[0] != bad {
		t.Fatalf("rejected upload not purged %v", got)
	}
	purgedCount := len(deleted())

	// T9：存在しないコーチは 404。
	if rec := postAdminPhotos(t, h, tadmin, uuid.New(), ids()); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "コーチが見つかりません") {
		t.Fatalf("missing coach %d %s", rec.Code, rec.Body.String())
	}

	// T13：他で使用中の写真は並びから外しても消えない。T3：空配列で全解除し、未使用の写真は消える。
	grantUpload(t, h, other, a)
	if rec := doJSON(t, h, http.MethodPost, "/v1/posts", other, map[string]any{"title": "写真の投稿", "body": "", "image_public_id": a}); rec.Code != http.StatusCreated {
		t.Fatalf("other's post %d %s", rec.Code, rec.Body.String())
	}
	rec = postAdminPhotos(t, h, tadmin, id, ids())
	if rec.Code != http.StatusOK {
		t.Fatalf("clear %d %s", rec.Code, rec.Body.String())
	}
	if got := stringsOf(t, applicationOf(t, rec)["profile_photo_public_ids"]); len(got) != 0 {
		t.Fatalf("response after clear %v", got)
	}
	if got := storedProfilePhotos(t, id); len(got) != 0 {
		t.Fatalf("stored after clear %v", got)
	}
	waitDeleted(deleted, purgedCount+1)
	time.Sleep(100 * time.Millisecond)
	got := deleted()[purgedCount:]
	if !contains(got, b) || contains(got, a) {
		t.Fatalf("deleted after clear %v (a=%s in use, b=%s unused)", got, a, b)
	}

	// T11：審査中（pending）のコーチにも設定できる。
	pending := uuid.New()
	tp := token(t, pending)
	if rec := applyCoach(t, h, tp, coachApplicationBody()); rec.Code != http.StatusOK {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	var status string
	queryRowArgs(t, `SELECT status FROM coach_profiles WHERE profile_id = $1`, []any{pending}, &status)
	if status != "pending" {
		t.Fatalf("status %s", status)
	}
	pimg := grantedImage(t, h, tadmin)
	if rec := postAdminPhotos(t, h, tadmin, pending, ids(pimg)); rec.Code != http.StatusOK {
		t.Fatalf("pending %d %s", rec.Code, rec.Body.String())
	}
	if got := storedProfilePhotos(t, pending); len(got) != 1 || got[0] != pimg {
		t.Fatalf("pending stored %v", got)
	}
	// 停止中でも運営は触れる（状態を問わない）。
	execSQLArgs(t, `UPDATE coach_profiles SET status = 'suspended' WHERE profile_id = $1`, id)
	s1 := grantedImage(t, h, tadmin)
	if rec := postAdminPhotos(t, h, tadmin, id, ids(s1)); rec.Code != http.StatusOK {
		t.Fatalf("suspended %d %s", rec.Code, rec.Body.String())
	}
}
