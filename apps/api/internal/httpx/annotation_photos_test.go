package httpx_test

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/jackc/pgx/v5"
)

// 本体 #2052：注釈写真。

// annotationCloud は、添削の動画の確認・注釈写真のアップロード・削除に答える Cloudinary の代わり。
// 上げられた写真の public_id と、消された public_id を返す。
func annotationCloud(t *testing.T) (uploaded func() []string, deleted func() []string) {
	t.Helper()
	var mu sync.Mutex
	var ups, dels []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodDelete:
			mu.Lock()
			dels = append(dels, r.URL.Query()["public_ids[]"]...)
			mu.Unlock()
			result := map[string]string{}
			for _, id := range r.URL.Query()["public_ids[]"] {
				result[id] = "deleted"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"deleted": result})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/image/upload"):
			if err := r.ParseMultipartForm(10 << 20); err != nil || r.FormValue("type") != "authenticated" || r.FormValue("signature") == "" {
				http.Error(w, "bad upload", http.StatusBadRequest)
				return
			}
			file, _, err := r.FormFile("file")
			if err != nil {
				http.Error(w, "no file", http.StatusBadRequest)
				return
			}
			defer file.Close()
			// サーバーが書き直した JPEG だけが届く。
			if _, format, err := image.DecodeConfig(file); err != nil || format != "jpeg" {
				http.Error(w, "not jpeg", http.StatusBadRequest)
				return
			}
			mu.Lock()
			ups = append(ups, r.FormValue("public_id"))
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"public_id": r.FormValue("public_id"), "type": "authenticated", "resource_type": "image"})
		case strings.Contains(r.URL.Path, "/resources/video/authenticated/track-talk-coaching/"):
			_, _ = w.Write([]byte(`{"resource_type":"video","type":"authenticated","format":"mp4","bytes":1024,"duration":12}`))
		default:
			_, _ = w.Write([]byte(`{"resources":[]}`))
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("CLOUDINARY_CLOUD_NAME", "demo")
	t.Setenv("CLOUDINARY_API_KEY", "key")
	t.Setenv("CLOUDINARY_API_SECRET", "secret")
	t.Setenv("CLOUDINARY_API_BASE", srv.URL)
	get := func(list *[]string) func() []string {
		return func() []string {
			mu.Lock()
			defer mu.Unlock()
			return slices.Clone(*list)
		}
	}
	return get(&ups), get(&dels)
}

func testPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		img.Set(x, h/2, color.RGBA{R: 255, A: 255})
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func testJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func uploadAnnotation(t *testing.T, h http.Handler, tok, requestID string, data []byte, filename string) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write(data)
	_ = form.Close()
	req := httptest.NewRequest(http.MethodPost, "/v1/coach/requests/"+requestID+"/annotation-photos", &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func annotationID(t *testing.T, h http.Handler, tok, requestID string) string {
	t.Helper()
	rec := uploadAnnotation(t, h, tok, requestID, testPNG(t, 640, 360), "frame.png")
	var got struct {
		ID  string  `json:"id"`
		URL *string `json:"url"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusCreated || got.ID == "" || got.URL == nil {
		t.Fatalf("upload %d %v %s", rec.Code, err, rec.Body.String())
	}
	if !strings.Contains(*got.URL, "/image/authenticated/") {
		t.Fatalf("annotation url is not authenticated: %s", *got.URL)
	}
	return got.ID
}

type annotationView struct {
	Response *struct {
		AnnotationPhotos []struct {
			ID            string  `json:"id"`
			GroupPosition *int16  `json:"group_position"`
			URL           *string `json:"url"`
			Expired       bool    `json:"expired"`
		} `json:"annotation_photos"`
	} `json:"response"`
}

func readAnnotations(t *testing.T, h http.Handler, path, tok string) annotationView {
	t.Helper()
	rec := doJSON(t, h, http.MethodGet, path, tok, nil)
	var got annotationView
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK || got.Response == nil {
		t.Fatalf("get %s %d %v %s", path, rec.Code, err, rec.Body.String())
	}
	return got
}

// スタンダード：中身で形式を確かめ、長辺・大きさの上限を超えるものと担当外は断る。2枚まで添付でき、0枚でも返せる。
// 選手と担当コーチには署名付き URL で見え、ほかの人は依頼に届かない。動画を消した後は期限切れになる。
func TestStandardAnnotationPhotos(t *testing.T) {
	uploaded, _ := annotationCloud(t)
	h := setup(t)
	tadmin := adminToken(t, h)
	_, tc := onDutyCoach(t, h, tadmin)
	_, tu := demoRequester(t, h, tadmin)
	id := acceptedReview(t, h, tadmin, tc, tu)

	// 形式は拡張子・Content-Type ではなく中身で見る。
	if rec := uploadAnnotation(t, h, tc, id, []byte("GIF89a not really"), "frame.png"); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "JPEG か PNG") {
		t.Fatalf("fake png %d %s", rec.Code, rec.Body.String())
	}
	if rec := uploadAnnotation(t, h, tc, id, testPNG(t, 2049, 10), "frame.png"); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "2048px") {
		t.Fatalf("too wide %d %s", rec.Code, rec.Body.String())
	}
	if rec := uploadAnnotation(t, h, tc, id, bytes.Repeat([]byte{0}, 5<<20+1), "frame.jpg"); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "5MB") {
		t.Fatalf("too large %d %s", rec.Code, rec.Body.String())
	}
	// 依頼者・担当外のコーチは置けない。
	if rec := uploadAnnotation(t, h, tu, id, testPNG(t, 64, 64), "frame.png"); rec.Code == http.StatusCreated {
		t.Fatalf("requester uploaded %d", rec.Code)
	}
	_, other := onDutyCoach(t, h, tadmin)
	if rec := uploadAnnotation(t, h, other, id, testPNG(t, 64, 64), "frame.png"); rec.Code != http.StatusNotFound {
		t.Fatalf("other coach %d %s", rec.Code, rec.Body.String())
	}
	if len(uploaded()) != 0 {
		t.Fatalf("rejected images reached storage %v", uploaded())
	}
	// JPEG も受け、どちらも JPEG に書き直して非公開で上げる。
	a := annotationID(t, h, tc, id)
	if rec := uploadAnnotation(t, h, tc, id, testJPEG(t, 320, 180), "frame.jpg"); rec.Code != http.StatusCreated {
		t.Fatalf("jpeg %d %s", rec.Code, rec.Body.String())
	}
	b := annotationID(t, h, tc, id)
	c := annotationID(t, h, tc, id)

	post := func(ids ...string) (int, string) {
		body := responseBody()
		body["annotation_photo_ids"] = ids
		rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, body)
		return rec.Code, rec.Body.String()
	}
	if code, raw := post(a, b, c); code != http.StatusUnprocessableEntity || !strings.Contains(raw, "2枚まで") {
		t.Fatalf("three photos %d %s", code, raw)
	}
	if code, raw := post(a, a); code != http.StatusUnprocessableEntity || !strings.Contains(raw, `"annotation_photo_ids"`) {
		t.Fatalf("duplicate %d %s", code, raw)
	}
	if code, raw := post(a, b); code != http.StatusOK {
		t.Fatalf("two photos %d %s", code, raw)
	}
	for _, v := range []annotationView{
		readAnnotations(t, h, "/v1/coaching/requests/"+id, tu),
		readAnnotations(t, h, "/v1/coach/requests/"+id, tc),
	} {
		got := v.Response.AnnotationPhotos
		if len(got) != 2 || got[0].GroupPosition != nil || got[0].URL == nil || got[0].Expired || !strings.Contains(*got[0].URL, "track-talk-coaching-annotation/") {
			t.Fatalf("view %+v", got)
		}
	}
	// 返却後は置けない。添付していない c は返答に出ない。
	if rec := uploadAnnotation(t, h, tc, id, testPNG(t, 64, 64), "frame.png"); rec.Code != http.StatusConflict {
		t.Fatalf("after return %d %s", rec.Code, rec.Body.String())
	}
	// ほかの選手・担当外のコーチは依頼に届かない。
	_, stranger := demoRequester(t, h, tadmin)
	if rec := doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+id, stranger, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("stranger %d", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodGet, "/v1/coach/requests/"+id, other, nil); rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), "track-talk-coaching-annotation/") {
		t.Fatalf("other coach sees annotations %s", rec.Body.String())
	}
	// 他人の写真（c は最初の依頼で tc が置いた写真）は、別の依頼・別のコーチの回答に添付できず、返却は巻き戻る。
	_, tu2 := demoRequester(t, h, tadmin)
	id2 := acceptedReview(t, h, tadmin, other, tu2)
	foreign := responseBody()
	foreign["annotation_photo_ids"] = []string{c}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id2+"/response", other, foreign); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "選び直して") {
		t.Fatalf("foreign photo %d %s", rec.Code, rec.Body.String())
	}
	// 0枚でも返せる。
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id2+"/response", other, responseBody()); rec.Code != http.StatusOK {
		t.Fatalf("zero photos %d %s", rec.Code, rec.Body.String())
	}
	if v := readAnnotations(t, h, "/v1/coaching/requests/"+id2, tu2); len(v.Response.AnnotationPhotos) != 0 {
		t.Fatalf("zero view %+v", v.Response.AnnotationPhotos)
	}
	// 動画を消した後（保持期限・削除）は、壊れた画像を出さず期限切れとして返す。
	execSQLArgs(t, `UPDATE review_requests SET videos_purged_at = now() WHERE id = $1`, id)
	for _, p := range readAnnotations(t, h, "/v1/coaching/requests/"+id, tu).Response.AnnotationPhotos {
		if p.URL != nil || !p.Expired {
			t.Fatalf("purged photo %+v", p)
		}
	}
}

// プレミアム：グループごとに2枚まで、別のグループなら足せる。まとめ（最上位）には付けられない。
func TestPremiumAnnotationPhotos(t *testing.T) {
	annotationCloud(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	setPremiumPrice(t, coach, 8000)
	_, tu := demoRequester(t, h, admin)
	created := createPremium(t, h, tu, premiumBody(t, h, tu, coach, g("race", 1), g("start", 1)), "pi_card_premium_annotation")
	premiumStart(t, h, tc, created.ID)
	ids := []string{}
	for range 5 {
		ids = append(ids, annotationID(t, h, tc, created.ID))
	}
	respond := func(top []string, first, second []string) (int, string) {
		sections := premiumSections(1, 2)
		sections[0]["annotation_photo_ids"] = first
		sections[1]["annotation_photo_ids"] = second
		body := map[string]any{"summary": premiumSummary(), "sections": sections}
		if top != nil {
			body["annotation_photo_ids"] = top
		}
		rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+created.ID+"/response", tc, body)
		return rec.Code, rec.Body.String()
	}
	if code, raw := respond(nil, ids[:3], nil); code != 422 || !strings.Contains(raw, `"sections.1.annotation_photo_ids"`) {
		t.Fatalf("three in one group %d %s", code, raw)
	}
	if code, raw := respond(ids[4:5], nil, nil); code != 422 || !strings.Contains(raw, "まとめには付けられません") {
		t.Fatalf("summary photo %d %s", code, raw)
	}
	if code, raw := respond(nil, ids[:2], ids[2:4]); code != 200 {
		t.Fatalf("two per group %d %s", code, raw)
	}
	got := readAnnotations(t, h, "/v1/coaching/requests/"+created.ID, tu).Response.AnnotationPhotos
	if len(got) != 4 || got[0].GroupPosition == nil || *got[0].GroupPosition != 1 || got[3].GroupPosition == nil || *got[3].GroupPosition != 2 {
		t.Fatalf("premium view %+v", got)
	}
}

// 保持：添付していない写真は48時間で行ごと消して実体も消す。添付した写真は選手動画と同じ30日の保持で実体ごと消え、
// 期限前は消えない。選手の退会でも消える。
func TestAnnotationPhotoRetention(t *testing.T) {
	_, deleted := annotationCloud(t)
	now := time.Now()
	h := setupConfig(t, func(c *config.Config) {
		c.StorageCleanupSecret = "storage-secret"
		c.Clock = func() time.Time { return now }
	})
	tadmin := adminToken(t, h)
	_, tc := onDutyCoach(t, h, tadmin)
	_, tu := demoRequester(t, h, tadmin)
	id := acceptedReview(t, h, tadmin, tc, tu)
	attached := annotationID(t, h, tc, id)
	stale := annotationID(t, h, tc, id)
	body := responseBody()
	body["annotation_photo_ids"] = []string{attached}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, body); rec.Code != http.StatusOK {
		t.Fatalf("return %d %s", rec.Code, rec.Body.String())
	}
	publicIDOf := func(photo string) string {
		var v string
		queryRowArgs(t, `SELECT public_id FROM review_annotation_photos WHERE id = $1`, []any{uuid.MustParse(photo)}, &v)
		return v
	}
	attachedPublic, stalePublic := publicIDOf(attached), publicIDOf(stale)
	// 48時間たっていない未添付と、期限前の添付は消さない。
	if rec := cleanupRequest(h, "storage-secret"); rec.Code != http.StatusOK {
		t.Fatalf("cleanup %d %s", rec.Code, rec.Body.String())
	}
	if got := deleted(); slices.Contains(got, attachedPublic) || slices.Contains(got, stalePublic) {
		t.Fatalf("deleted too early %v", got)
	}
	execSQLArgs(t, `UPDATE review_annotation_photos SET created_at = now() - interval '49 hours' WHERE id = $1`, stale)
	if rec := cleanupRequest(h, "storage-secret"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"annotation_photos_unattached":1`) {
		t.Fatalf("cleanup stale %d %s", rec.Code, rec.Body.String())
	}
	if got := deleted(); !slices.Contains(got, stalePublic) || slices.Contains(got, attachedPublic) {
		t.Fatalf("stale purge %v", got)
	}
	// 返却から30日を過ぎたら、選手動画と一緒に注釈写真の実体も消える。
	execSQLArgs(t, `UPDATE review_requests SET returned_at = now() - interval '31 days', updated_at = now() - interval '31 days' WHERE id = $1`, id)
	if rec := cleanupRequest(h, "storage-secret"); rec.Code != http.StatusOK {
		t.Fatalf("cleanup retention %d %s", rec.Code, rec.Body.String())
	}
	if !slices.Contains(deleted(), attachedPublic) {
		t.Fatalf("attached photo kept after retention %v", deleted())
	}
	for _, p := range readAnnotations(t, h, "/v1/coaching/requests/"+id, tu).Response.AnnotationPhotos {
		if p.URL != nil || !p.Expired {
			t.Fatalf("expired photo still served %+v", p)
		}
	}
}

// migration 000292 は、既存の行があっても down→up で戻せる（down で表と削除待ちの種類が消え、up で付き直す）。
func TestAnnotationPhotosMigrationRoundTrip(t *testing.T) {
	_ = setup(t)
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	run := func(direction string) {
		t.Helper()
		source, err := os.ReadFile("../../migrations/000292_review_annotation_photos." + direction + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, string(source)); err != nil {
			t.Fatalf("%s: %v", direction, err)
		}
	}
	requester, coach, request := uuid.New(), uuid.New(), uuid.New()
	if _, err := tx.Exec(ctx, `INSERT INTO profiles (id) VALUES ($1), ($2)`, requester, coach); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO review_requests (id, requester_id, tier, event, focus, video_public_id, status, due_at, coach_id, returned_at)
		VALUES ($1, $2, 'coach', '100m', ARRAY['start'], $3, 'returned', now(), $4, now())`, request, requester, coachingVideoID(), coach); err != nil {
		t.Fatal(err)
	}
	photo := "track-talk-coaching-annotation/" + uuid.NewString()
	insert := func() {
		t.Helper()
		if _, err := tx.Exec(ctx, `INSERT INTO review_annotation_photos (request_id, coach_id, public_id, width, height, bytes, attached_at)
			VALUES ($1, $2, $3, 640, 360, 1000, now())`, request, coach, photo); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO cloudinary_retirements (public_id, purge_resource, purge_delivery) VALUES ($1, 'image', 'authenticated')`, "track-talk-coaching-annotation/"+uuid.NewString()); err != nil {
			t.Fatal(err)
		}
	}
	assets := func() int {
		t.Helper()
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM video_retention_assets WHERE root_id = $1 AND asset_key LIKE 'annotation-%'`, request).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	insert()
	if assets() != 1 {
		t.Fatal("attached photo is not in retention assets")
	}
	run("down")
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT to_regclass('review_annotation_photos') IS NOT NULL`).Scan(&exists); err != nil || exists {
		t.Fatalf("table after down %v %v", exists, err)
	}
	run("up")
	insert()
	if assets() != 1 {
		t.Fatal("retention assets after up")
	}
	if _, err := tx.Exec(ctx, `INSERT INTO review_annotation_photos (request_id, coach_id, public_id, width, height, bytes) VALUES ($1, $2, 'track-talk-coaching/x', 1, 1, 1)`, request, coach); err == nil {
		t.Fatal("public id format not enforced")
	}
}
