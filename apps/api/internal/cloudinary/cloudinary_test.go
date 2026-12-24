package cloudinary

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/joho/godotenv"
)

func TestSignOrdersParams(t *testing.T) {
	got := Sign(map[string]string{"timestamp": "1315060510", "public_id": "sample"}, "abcd")
	want := "0d4fe14b2b4a3f68a97ccc5097c43908b623d24293c296826a9390c14d891509"
	if got != want {
		t.Fatalf("got %s want %s", got, want)
	}
}

func TestVideoURLs(t *testing.T) {
	c := Client{Cloud: "demo"}
	id := "track-talk/11111111-1111-4111-8111-111111111111"
	thumb := c.ThumbnailURL(id)
	play := c.PlaybackURL(id)
	if !strings.Contains(thumb, "/demo/video/upload/so_auto,c_limit,w_800,q_auto,f_jpg/track-talk/") || !strings.HasSuffix(thumb, ".jpg") {
		t.Fatal(thumb)
	}
	if !strings.Contains(play, "/demo/video/upload/c_limit,w_1280,h_1280,q_auto/track-talk/") || !strings.HasSuffix(play, ".mp4") {
		t.Fatal(play)
	}
}

func TestCardURLs(t *testing.T) {
	c := Client{Cloud: "demo"}
	id := "track-talk/11111111-1111-4111-8111-111111111111"
	if got := c.CardImageURL(id); !strings.Contains(got, "/demo/image/upload/c_limit,w_600,q_auto,f_auto/track-talk/") {
		t.Fatal(got)
	}
	if got := c.CardThumbnailURL(id); !strings.Contains(got, "/demo/video/upload/so_auto,c_limit,w_600,q_auto,f_jpg/track-talk/") || !strings.HasSuffix(got, ".jpg") {
		t.Fatal(got)
	}
	if (Client{}).CardImageURL(id) != "" || c.CardThumbnailURL("") != "" {
		t.Fatal("空の設定では URL を作らない")
	}
}

func TestImageURL(t *testing.T) {
	c := Client{Cloud: "demo"}
	id := "track-talk/11111111-1111-4111-8111-111111111111"
	got := c.ImageURL(id)
	if !strings.Contains(got, "/demo/image/upload/c_limit,w_1600,q_auto,f_auto/track-talk/") {
		t.Fatal(got)
	}
}

func TestSignedUploadBindsPresetAndFormats(t *testing.T) {
	c := Client{Cloud: "demo", Key: "key", Secret: "secret"}
	now := time.Unix(1315060510, 0)
	image, err := c.SignedUpload(now, "image")
	if err != nil {
		t.Fatal(err)
	}
	if image.UploadPreset != ImagePreset || image.AllowedFormats != ImageFormats || image.ResourceType != "image" {
		t.Fatalf("image %+v", image)
	}
	want := Sign(map[string]string{
		"allowed_formats": image.AllowedFormats,
		"public_id":       image.PublicID,
		"timestamp":       "1315060510",
		"upload_preset":   image.UploadPreset,
	}, "secret")
	if image.Signature != want {
		t.Fatalf("signature %s want %s", image.Signature, want)
	}
	video, err := c.SignedUpload(now, "video")
	if err != nil {
		t.Fatal(err)
	}
	if video.UploadPreset != VideoPreset || video.AllowedFormats != VideoFormats {
		t.Fatalf("video %+v", video)
	}
	if _, err := c.SignedUpload(now, "raw"); err == nil {
		t.Fatal("expected invalid resource")
	}
}

func TestReadyRejectsOversizedAndWrongFormat(t *testing.T) {
	var payload string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(payload))
	}))
	defer srv.Close()
	c := Client{Cloud: "demo", Key: "key", Secret: "secret", APIBase: srv.URL}
	id := "track-talk/11111111-1111-4111-8111-111111111111"
	ctx := context.Background()

	payload = `{"resource_type":"image","format":"jpg","bytes":1024}`
	if err := c.ImageReady(ctx, id); err != nil {
		t.Fatal(err)
	}
	payload = `{"resource_type":"image","format":"jpg","bytes":10485761}`
	if err := c.ImageReady(ctx, id); err != ErrTooLarge {
		t.Fatalf("size: %v", err)
	}
	payload = `{"resource_type":"image","format":"exe","bytes":1024}`
	if err := c.ImageReady(ctx, id); err != ErrRejected {
		t.Fatalf("format: %v", err)
	}
}

func TestEnsureUploadPresetsUpdatesAnExistingPreset(t *testing.T) {
	var gotMethod string
	transformations := map[string]string{}
	tags := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "key" || pass != "secret" {
			http.Error(w, "auth", http.StatusUnauthorized)
			return
		}
		gotMethod = r.Method
		if err := r.ParseForm(); err == nil && r.Method == http.MethodPut {
			transformations[r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]] = r.PostForm.Get("transformation")
			tags[r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]] = r.PostForm.Get("tags")
		}
		if r.Method == http.MethodPost {
			http.Error(w, "already exists", http.StatusBadRequest)
			return
		}
		if r.Method != http.MethodPut || !strings.Contains(r.URL.Path, ImagePreset) && !strings.Contains(r.URL.Path, VideoPreset) {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	c := Client{Cloud: "demo", Key: "key", Secret: "secret", APIBase: srv.URL}
	if err := c.EnsureUploadPresets(context.Background()); err != nil {
		t.Fatal(err)
	}
	if gotMethod != http.MethodPut {
		t.Fatalf("method %s", gotMethod)
	}
	if transformations[ImagePreset] != ImageIncoming || transformations[VideoPreset] != VideoIncoming {
		t.Fatalf("transformations %v", transformations)
	}
	// 保存する写真・動画からメタデータ（GPS など）を落とす指定が、プリセットに入る（本体 #2430）。
	for _, preset := range []string{ImagePreset, VideoPreset} {
		if !strings.Contains(transformations[preset], "fl_force_strip") {
			t.Fatalf("preset %s has no fl_force_strip: %q", preset, transformations[preset])
		}
	}
	// 縮めない動画のプリセットは incoming 変換を持たない（同期処理の上限に当たらないように）。
	if got, ok := transformations[VideoAsyncPreset]; !ok || got != "" {
		t.Fatalf("async preset transformation %q (seen %v)", got, ok)
	}
	// 縮めない動画にだけ、置き換え待ちの印が付く。
	if tags[VideoAsyncPreset] != OriginalTag || tags[VideoPreset] != "" || tags[ImagePreset] != "" {
		t.Fatalf("tags %v", tags)
	}
}

func TestDeleteSendsPublicIDs(t *testing.T) {
	var gotPath string
	var gotIDs []string
	var status = http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "key" || pass != "secret" || r.Method != http.MethodDelete {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		gotPath = r.URL.Path
		gotIDs = r.URL.Query()["public_ids[]"]
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"deleted":{}}`))
	}))
	defer srv.Close()
	c := Client{Cloud: "demo", Key: "key", Secret: "secret", APIBase: srv.URL}
	ids := []string{"track-talk/11111111-1111-4111-8111-111111111111", "track-talk/22222222-2222-4222-8222-222222222222"}
	ctx := context.Background()
	if err := c.Delete(ctx, "image", ids); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/v1_1/demo/resources/image/upload" || len(gotIDs) != 2 || gotIDs[0] != ids[0] || gotIDs[1] != ids[1] {
		t.Fatalf("path %s ids %v", gotPath, gotIDs)
	}
	if err := c.Delete(ctx, "video", []string{"other/sample"}); err != ErrInvalid {
		t.Fatalf("invalid id: %v", err)
	}
	status = http.StatusInternalServerError
	if err := c.Delete(ctx, "video", ids[:1]); err == nil {
		t.Fatal("expected error")
	}
	if err := (Client{}).Delete(ctx, "image", ids); err != nil {
		t.Fatalf("not configured: %v", err)
	}

	// 非公開の動画は authenticated から消す。公開側の ID は受け付けない。
	status = http.StatusOK
	coaching := []string{CoachingFolder + "/33333333-3333-4333-8333-333333333333"}
	if err := c.DeleteCoachingVideos(ctx, coaching); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/v1_1/demo/resources/video/authenticated" || len(gotIDs) != 1 || gotIDs[0] != coaching[0] {
		t.Fatalf("coaching path %s ids %v", gotPath, gotIDs)
	}
	if err := c.DeleteCoachingVideos(ctx, ids[:1]); err != ErrInvalid {
		t.Fatalf("public id as coaching: %v", err)
	}
}

func TestEnsureUploadPresetsLive(t *testing.T) {
	if os.Getenv("CLOUDINARY_ENSURE") != "1" {
		t.Skip()
	}
	_ = godotenv.Load("../../../../.env")
	c := Client{
		Cloud:  os.Getenv("CLOUDINARY_CLOUD_NAME"),
		Key:    os.Getenv("CLOUDINARY_API_KEY"),
		Secret: os.Getenv("CLOUDINARY_API_SECRET"),
	}
	if !c.Configured() {
		t.Fatal("cloudinary credentials are missing")
	}
	if err := c.EnsureUploadPresets(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestValidPublicID(t *testing.T) {
	if !ValidPublicID("track-talk/11111111-1111-4111-8111-111111111111") {
		t.Fatal("expected valid")
	}
	if ValidPublicID("tracktalk/sample") || ValidPublicID("other/11111111-1111-4111-8111-111111111111") {
		t.Fatal("expected invalid")
	}
}

func TestCoachingUploadIsAuthenticated(t *testing.T) {
	c := Client{Cloud: "demo", Key: "key", Secret: "secret"}
	signed, err := c.SignedCoachingUpload(time.Unix(1700000000, 0))
	if err != nil {
		t.Fatal(err)
	}
	if !ValidCoachingPublicID(signed.PublicID) || ValidPublicID(signed.PublicID) {
		t.Fatalf("public id %q", signed.PublicID)
	}
	if signed.Type != "authenticated" || signed.ResourceType != "video" {
		t.Fatalf("signed %+v", signed)
	}
	want := Sign(map[string]string{
		"allowed_formats": VideoFormats,
		"public_id":       signed.PublicID,
		"timestamp":       "1700000000",
		"type":            "authenticated",
		"upload_preset":   VideoPreset,
	}, "secret")
	if signed.Signature != want {
		t.Fatalf("signature %s want %s", signed.Signature, want)
	}
	if _, err := (Client{}).SignedCoachingUpload(time.Now()); err != ErrNotConfigured {
		t.Fatalf("unconfigured: %v", err)
	}
}

func TestCoachingURLsAreSigned(t *testing.T) {
	c := Client{Cloud: "demo", Key: "key", Secret: "secret"}
	id := "track-talk-coaching/0b8f0f5e-0c39-4f7e-9d3a-5f0b5d6c7a11"
	// 期待値は Cloudinary の公式 SDK と同じ手順（SHA-256 → URL 用 Base64 の先頭8文字）で別に計算したもの。
	// 再生は、保存前に縮めなくなった動画も長辺1280px以内で配信する（#494）。
	if got, want := c.CoachingPlaybackURL(id), "https://res.cloudinary.com/demo/video/authenticated/s--HxgT-m1t--/c_limit,w_1280,h_1280,q_auto,du_60/v1/"+id+".mp4"; got != want {
		t.Fatalf("playback\n got %s\nwant %s", got, want)
	}
	if got, want := c.CoachingThumbnailURL(id), "https://res.cloudinary.com/demo/video/authenticated/s--AF2cg9FF--/so_auto,c_limit,w_800,f_jpg/v1/"+id+".jpg"; got != want {
		t.Fatalf("thumbnail\n got %s\nwant %s", got, want)
	}
	if c.CoachingPlaybackURL("track-talk/0b8f0f5e-0c39-4f7e-9d3a-5f0b5d6c7a11") != "" {
		t.Fatal("public folder must not be signed as coaching")
	}
}

func TestCoachingVideoReadyChecksTypeAndLength(t *testing.T) {
	var payload, path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(payload))
	}))
	defer srv.Close()
	c := Client{Cloud: "demo", Key: "key", Secret: "secret", APIBase: srv.URL}
	id := "track-talk-coaching/11111111-1111-4111-8111-111111111111"
	ctx := context.Background()

	payload = `{"resource_type":"video","type":"authenticated","format":"mp4","bytes":1024,"duration":29.9}`
	if err := c.CoachingVideoReady(ctx, id); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(path, "/resources/video/authenticated/track-talk-coaching/") {
		t.Fatalf("path %s", path)
	}
	// 上限は60秒（#1036）。31秒・60秒（と誤差0.5秒まで）は通し、61秒は長すぎる。
	for _, d := range []string{"31", "60", "60.5"} {
		payload = `{"resource_type":"video","type":"authenticated","format":"mp4","bytes":1024,"duration":` + d + `}`
		if err := c.CoachingVideoReady(ctx, id); err != nil {
			t.Fatalf("%s seconds: %v", d, err)
		}
	}
	payload = `{"resource_type":"video","type":"authenticated","format":"mp4","bytes":1024,"duration":61}`
	if err := c.CoachingVideoReady(ctx, id); err != ErrTooLong {
		t.Fatalf("length: %v", err)
	}
	payload = `{"resource_type":"video","type":"upload","format":"mp4","bytes":1024,"duration":10}`
	if err := c.CoachingVideoReady(ctx, id); err != ErrRejected {
		t.Fatalf("public type: %v", err)
	}
	payload = `{"resource_type":"video","type":"authenticated","format":"mp4","bytes":104857601,"duration":10}`
	if err := c.CoachingVideoReady(ctx, id); err != ErrTooLarge {
		t.Fatalf("size: %v", err)
	}
	if err := c.CoachingVideoReady(ctx, "track-talk/11111111-1111-4111-8111-111111111111"); err != ErrInvalid {
		t.Fatalf("folder: %v", err)
	}
}

// トークン認証の鍵があれば、非公開の動画の URL に期限付きのトークンを付け、その動画だけに使えるようにする。
func TestCoachingURLsCarryExpiringTokenWithAuthKey(t *testing.T) {
	c := Client{
		Cloud: "demo", Key: "key", Secret: "secret",
		AuthTokenKey: "00112233445566778899aabbccddeeff",
		Now:          func() time.Time { return time.Unix(1800000000, 0).Add(-AuthTokenTTL) },
	}
	id := "track-talk-coaching/0b8f0f5e-0c39-4f7e-9d3a-5f0b5d6c7a11"
	play, thumb := c.CoachingPlaybackURL(id), c.CoachingThumbnailURL(id)
	key, _ := hex.DecodeString(c.AuthTokenKey)
	// CDNの代わりに署名、時刻、パスを独立に検証する。
	valid := func(raw, path string, now int64) bool {
		_, token, ok := strings.Cut(raw, "?__cld_token__=")
		if !ok {
			return false
		}
		parts, sig, ok := strings.Cut(token, "~hmac=")
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(parts))
		if !ok || sig != hex.EncodeToString(mac.Sum(nil)) {
			return false
		}
		exp, encoded, ok := strings.Cut(parts, "~acl=")
		expires, err := strconv.ParseInt(strings.TrimPrefix(exp, "exp="), 10, 64)
		acl, decodeErr := url.PathUnescape(encoded)
		return ok && err == nil && decodeErr == nil && now < expires && acl == path && !strings.ContainsAny(acl, "*!") && encoded == strings.ReplaceAll(path, "/", "%2f")
	}
	base := "/demo/video/authenticated/"
	video := base + "c_limit,w_1280,h_1280,q_auto,du_60/v1/" + id + ".mp4"
	image := base + "so_auto,c_limit,w_800,f_jpg/v1/" + id + ".jpg"
	for raw, path := range map[string]string{play: video, thumb: image} {
		if !strings.HasPrefix(raw, "https://res.cloudinary.com"+path+"?") || !valid(raw, path, 1799999999) || valid(raw, path, 1800000000) {
			t.Fatal("invalid expiry or path")
		}
		for _, other := range []string{video, image, base + id + ".mp4", base + "v1/" + id + ".mp4", strings.Replace(video, ",du_60", "", 1), strings.Replace(video, "w_1280", "w_1920", 1), strings.Replace(path, "/v1/", "/v2/", 1)} {
			if other != path && valid(raw, other, 1799999999) {
				t.Fatal("token reused for a different rendition")
			}
		}
	}
	c.Now = func() time.Time { return time.Unix(1800000000, 0) }
	if !valid(c.CoachingPlaybackURL(id), video, 1800000001) || !valid(c.CoachingThumbnailURL(id), image, 1800000001) {
		t.Fatal("reissue failed")
	}
	c.AuthTokenKey = "not-hex"
	if c.CoachingPlaybackURL(id) != "" {
		t.Fatal("a broken key must not fall back to a URL without expiry")
	}
}

// 大きな動画は、配信用の変換を eager（非同期）で作らせる。署名には eager と eager_async も入る（#494）。
func TestAsyncVideoUploadsSignEager(t *testing.T) {
	c := Client{Cloud: "demo", Key: "key", Secret: "secret"}
	now := time.Unix(1700000000, 0)

	video, err := c.SignedAsyncVideoUpload(now)
	if err != nil {
		t.Fatal(err)
	}
	wantEager := "c_limit,w_1280,h_1280,q_auto/mp4|so_auto,c_limit,w_800,q_auto,f_jpg/jpg|so_auto,c_limit,w_600,q_auto,f_jpg/jpg"
	if video.UploadPreset != VideoAsyncPreset || video.Eager != wantEager || video.EagerAsync != "true" || video.Type != "" {
		t.Fatalf("video %+v", video)
	}
	want := Sign(map[string]string{
		"allowed_formats": VideoFormats,
		"eager":           wantEager,
		"eager_async":     "true",
		"public_id":       video.PublicID,
		"timestamp":       "1700000000",
		"upload_preset":   VideoAsyncPreset,
	}, "secret")
	if video.Signature != want {
		t.Fatalf("signature %s want %s", video.Signature, want)
	}

	coaching, err := c.SignedAsyncCoachingUpload(now)
	if err != nil {
		t.Fatal(err)
	}
	wantCoaching := "c_limit,w_1280,h_1280,q_auto,du_60/mp4|so_auto,c_limit,w_800,f_jpg/jpg"
	if coaching.UploadPreset != VideoAsyncPreset || coaching.Eager != wantCoaching || coaching.EagerAsync != "true" || coaching.Type != CoachingVideoType {
		t.Fatalf("coaching %+v", coaching)
	}
	want = Sign(map[string]string{
		"allowed_formats": VideoFormats,
		"eager":           wantCoaching,
		"eager_async":     "true",
		"public_id":       coaching.PublicID,
		"timestamp":       "1700000000",
		"type":            CoachingVideoType,
		"upload_preset":   VideoAsyncPreset,
	}, "secret")
	if coaching.Signature != want {
		t.Fatalf("coaching signature %s want %s", coaching.Signature, want)
	}

	// 古い画面向けの署名は変えない（eager を送らない画面で署名が合わなくならないように）。
	old, err := c.SignedUpload(now, "video")
	if err != nil {
		t.Fatal(err)
	}
	if old.UploadPreset != VideoPreset || old.Eager != "" || old.EagerAsync != "" {
		t.Fatalf("old %+v", old)
	}
}

// eager で作る変換と、配信 URL の変換が一字一句同じであること。違うと配信のときに同期で作ろうとして失敗する。
func TestEagerMatchesDeliveryURLs(t *testing.T) {
	c := Client{Cloud: "demo", Key: "key", Secret: "secret"}
	id := "track-talk/0b8f0f5e-0c39-4f7e-9d3a-5f0b5d6c7a11"
	urls := []string{c.PlaybackURL(id), c.ThumbnailURL(id), c.CardThumbnailURL(id)}
	for i, d := range publicVideoDerived {
		if want := "/video/upload/" + d.transformation + "/" + id + "." + d.ext; !strings.HasSuffix(urls[i], want) {
			t.Fatalf("public %d: %s does not end with %s", i, urls[i], want)
		}
	}
	coachingID := "track-talk-coaching/0b8f0f5e-0c39-4f7e-9d3a-5f0b5d6c7a11"
	coachingURLs := []string{c.CoachingPlaybackURL(coachingID), c.CoachingThumbnailURL(coachingID)}
	for i, d := range coachingVideoDerived {
		if want := "/" + d.transformation + "/v1/" + coachingID + "." + d.ext; !strings.HasSuffix(coachingURLs[i], want) {
			t.Fatalf("coaching %d: %s does not end with %s", i, coachingURLs[i], want)
		}
	}
	if !strings.Contains(coachingPlayback, fmt.Sprintf("du_%d", MaxCoachingSeconds)) {
		t.Fatalf("coaching playback %s must cut at %d seconds", coachingPlayback, MaxCoachingSeconds)
	}
}

// 同期で作れない大きさの動画は、配信に使う派生がそろうまで ErrProcessing を返す。小さい動画は待たない。
func TestReadyWaitsForEagerDerivedOnLargeVideos(t *testing.T) {
	var payload string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(payload))
	}))
	defer srv.Close()
	c := Client{Cloud: "demo", Key: "key", Secret: "secret", APIBase: srv.URL}
	ctx := context.Background()
	id := "track-talk/11111111-1111-4111-8111-111111111111"
	large := SyncVideoMaxBytes + 1

	payload = `{"resource_type":"video","format":"mov","bytes":1024}`
	if err := c.Ready(ctx, id); err != nil {
		t.Fatalf("small without derived: %v", err)
	}
	payload = fmt.Sprintf(`{"resource_type":"video","format":"mov","bytes":%d,"derived":[]}`, large)
	if err := c.Ready(ctx, id); err != ErrProcessing {
		t.Fatalf("large without derived: %v", err)
	}
	payload = fmt.Sprintf(`{"resource_type":"video","format":"mov","bytes":%d,"derived":[
		{"transformation":"c_limit,h_1280,q_auto,w_1280/mp4","format":"mp4"},
		{"transformation":"so_auto,c_limit,w_800,q_auto,f_jpg/jpg","format":"jpg"}]}`, large)
	if err := c.Ready(ctx, id); err != ErrProcessing {
		t.Fatalf("large with card thumbnail missing: %v", err)
	}
	payload = fmt.Sprintf(`{"resource_type":"video","format":"mov","bytes":%d,"derived":[
		{"transformation":"c_limit,h_1280,q_auto,w_1280/mp4","format":"mp4"},
		{"transformation":"so_auto,c_limit,w_800,q_auto,f_jpg","format":"jpg"},
		{"transformation":"so_auto,c_limit,w_600,q_auto,f_jpg/jpg"}]}`, large)
	if err := c.Ready(ctx, id); err != nil {
		t.Fatalf("large with all derived: %v", err)
	}
	// 形式が違う派生（例: 同じ変換の webm）は数えない。
	payload = fmt.Sprintf(`{"resource_type":"video","format":"mov","bytes":%d,"derived":[
		{"transformation":"c_limit,w_1280,h_1280,q_auto","format":"webm"},
		{"transformation":"so_auto,c_limit,w_800,q_auto,f_jpg","format":"jpg"},
		{"transformation":"so_auto,c_limit,w_600,q_auto,f_jpg","format":"jpg"}]}`, large)
	if err := c.Ready(ctx, id); err != ErrProcessing {
		t.Fatalf("wrong format: %v", err)
	}

	coachingID := "track-talk-coaching/11111111-1111-4111-8111-111111111111"
	payload = fmt.Sprintf(`{"resource_type":"video","type":"authenticated","format":"mov","bytes":%d,"duration":10}`, large)
	if err := c.CoachingVideoReady(ctx, coachingID); err != ErrProcessing {
		t.Fatalf("coaching large without derived: %v", err)
	}
	payload = fmt.Sprintf(`{"resource_type":"video","type":"authenticated","format":"mov","bytes":%d,"duration":10,"derived":[
		{"transformation":"c_limit,w_1280,h_1280,q_auto,du_60/mp4","format":"mp4"},
		{"transformation":"so_auto,c_limit,w_800,f_jpg/jpg","format":"jpg"}]}`, large)
	if err := c.CoachingVideoReady(ctx, coachingID); err != nil {
		t.Fatalf("coaching large with derived: %v", err)
	}
}

// 上限を超えた資産は、確認の時点でその場で消す。署名・プリセットでは
// サイズを強制できないため、保存・帯域の消費をここで止める（S5-06）。
func TestReadyDeletesOversizedAsset(t *testing.T) {
	var payload string
	var deletes []string
	deleteStatus := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			deletes = append(deletes, r.URL.Path+"?"+r.URL.RawQuery)
			w.WriteHeader(deleteStatus)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(payload))
	}))
	defer srv.Close()
	c := Client{Cloud: "demo", Key: "key", Secret: "secret", APIBase: srv.URL}
	ctx := context.Background()
	id := "track-talk/11111111-1111-4111-8111-111111111111"
	coachingID := "track-talk-coaching/11111111-1111-4111-8111-111111111111"

	// 上限内は消さない。
	payload = `{"resource_type":"image","format":"jpg","bytes":1024}`
	if err := c.ImageReady(ctx, id); err != nil {
		t.Fatal(err)
	}
	if len(deletes) != 0 {
		t.Fatalf("within limit must not delete: %v", deletes)
	}

	// 画像の上限超過は即時削除し、利用は成立させない。
	payload = `{"resource_type":"image","format":"jpg","bytes":10485761}`
	if err := c.ImageReady(ctx, id); err != ErrTooLarge {
		t.Fatalf("oversized image: %v", err)
	}
	if len(deletes) != 1 || !strings.Contains(deletes[0], "/resources/image/upload") ||
		!strings.Contains(deletes[0], "public_ids%5B%5D=track-talk%2F11111111-1111-4111-8111-111111111111") {
		t.Fatalf("oversized image delete: %v", deletes)
	}

	// 削除に失敗しても上限超過として拒否し、次回の確認で再び削除を試みる。
	deleteStatus = http.StatusInternalServerError
	if err := c.ImageReady(ctx, id); err != ErrTooLarge {
		t.Fatalf("delete failure still rejects: %v", err)
	}
	if len(deletes) != 2 {
		t.Fatalf("delete retried on next check: %v", deletes)
	}
	deleteStatus = http.StatusOK

	// 添削動画の上限超過も、非公開の種別で即時削除する。
	payload = `{"resource_type":"video","type":"authenticated","format":"mp4","bytes":104857601,"duration":10}`
	if err := c.CoachingVideoReady(ctx, coachingID); err != ErrTooLarge {
		t.Fatalf("oversized coaching video: %v", err)
	}
	if len(deletes) != 3 || !strings.Contains(deletes[2], "/resources/video/authenticated") {
		t.Fatalf("oversized coaching delete: %v", deletes)
	}

	// 対象フォルダ外の資産は、確認自体が通らず削除もされない。
	if err := c.ImageReady(ctx, "other/11111111-1111-4111-8111-111111111111"); err != ErrInvalid {
		t.Fatalf("foreign folder: %v", err)
	}
	if err := c.CoachingVideoReady(ctx, id); err != ErrInvalid {
		t.Fatalf("public folder as coaching: %v", err)
	}
	if len(deletes) != 3 {
		t.Fatalf("foreign asset must not be deleted: %v", deletes)
	}
}

func TestRejectedCoachingVideoImmediateDeletion(t *testing.T) {
	id := NewCoachingPublicID()
	for _, tc := range []struct {
		format  string
		bytes   int64
		seconds int
		want    error
	}{{"mp4", 1024, 61, ErrTooLong}, {"bad", 1024, 30, ErrRejected}, {"mp4", MaxVideoBytes + 1, 30, ErrTooLarge}, {"mp4", 1024, 60, nil}} {
		deleted := make(chan string, 1)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == "DELETE" {
				deleted <- r.URL.Query().Get("public_ids[]")
				w.WriteHeader(503)
				return
			}
			fmt.Fprintf(w, `{"resource_type":"video","type":"authenticated","format":%q,"bytes":%d,"duration":%d}`, tc.format, tc.bytes, tc.seconds)
		}))
		c := Client{Cloud: "demo", Key: "key", Secret: "secret", APIBase: srv.URL}
		err := c.CoachingVideoReady(t.Context(), id)
		srv.Close()
		if err != tc.want {
			t.Fatal(err)
		}
		if tc.want == nil && len(deleted) != 0 || tc.want != nil && (len(deleted) != 1 || <-deleted != id) {
			t.Fatal("unexpected deletion")
		}
	}
}
