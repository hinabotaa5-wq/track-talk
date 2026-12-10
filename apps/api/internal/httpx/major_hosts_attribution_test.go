package httpx_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
)

// #1553 T8：GET /v1/major-hosts が写真の表示情報5項目を返し、既存の項目は変わらない。
func TestListMajorHostsReturnsPhotoAttribution(t *testing.T) {
	h := setup(t)
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	// 本物の行とぶつからない遠い将来の年だけを使う。接続を閉じる前に消す（defer は後に書いたものから動く）。
	clean := func() { _, _ = conn.Exec(context.Background(), `DELETE FROM major_hosts WHERE year >= 2095`) }
	clean()
	defer clean()
	if _, err := conn.Exec(ctx, `INSERT INTO major_hosts
		(kind, year, name, city, country, venue, starts_on, ends_on, schedule_label, image_url, page_url,
		 image_author, image_license, image_license_url, image_source_url, image_title)
		VALUES ('worlds', 2095, '大会', '東京', '日本', '国立競技場', '2095-09-01', '2095-09-10', '2095年9月',
		 'https://upload.wikimedia.org/a.jpg', 'https://ja.wikipedia.org/wiki/x',
		 'Taro', 'CC BY 4.0', 'https://creativecommons.org/licenses/by/4.0', 'https://commons.wikimedia.org/wiki/File:A.jpg', 'Tokyo')`); err != nil {
		t.Fatal(err)
	}
	rec := doJSON(t, h, http.MethodGet, "/v1/major-hosts", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Hosts []map[string]any `json:"hosts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	for _, host := range body.Hosts {
		if host["year"] == float64(2095) {
			got = host
		}
	}
	if got == nil {
		t.Fatalf("row missing: %s", rec.Body.String())
	}
	want := map[string]any{
		"kind": "worlds", "year": float64(2095), "name": "大会", "city": "東京", "country": "日本", "venue": "国立競技場",
		"schedule_label": "2095年9月", "image_url": "https://upload.wikimedia.org/a.jpg", "page_url": "https://ja.wikipedia.org/wiki/x",
		"image_author": "Taro", "image_license": "CC BY 4.0", "image_license_url": "https://creativecommons.org/licenses/by/4.0",
		"image_source_url": "https://commons.wikimedia.org/wiki/File:A.jpg", "image_title": "Tokyo",
	}
	for key, value := range want {
		if got[key] != value {
			t.Errorf("%s = %v, want %v", key, got[key], value)
		}
	}
	for _, key := range []string{"starts_on", "ends_on"} {
		if _, ok := got[key]; !ok {
			t.Errorf("%s missing", key)
		}
	}
	if len(got) != len(want)+2 {
		t.Errorf("unexpected fields: %v", got)
	}
}

// #1553 T7：migration 000227 の down / up。既存行を壊さず、up で5列が空で入り、down で5列が落ちる。
// トランザクションの中で試して最後に戻す。
func TestMajorHostsAttributionMigrationRoundTrip(t *testing.T) {
	_ = setup(t)
	ctx := context.Background()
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
	file := func(direction string) string {
		src, err := os.ReadFile("../../migrations/000227_major_hosts_photo_attribution." + direction + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		return string(src)
	}
	columns := func() int {
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns
			WHERE table_name = 'major_hosts' AND column_name IN ('image_author','image_license','image_license_url','image_source_url','image_title')`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if _, err := tx.Exec(ctx, file("down")); err != nil {
		t.Fatalf("down: %v", err)
	}
	if n := columns(); n != 0 {
		t.Fatalf("columns after down = %d", n)
	}
	// 移行前からある行（写真あり）。
	if _, err := tx.Exec(ctx, `INSERT INTO major_hosts (kind, year, name, city, starts_on, ends_on, schedule_label, image_url)
		VALUES ('olympics', 2096, '大会', '大阪', '2096-08-01', '2096-08-10', '2096年8月', 'https://upload.wikimedia.org/old.jpg')`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, file("up")); err != nil {
		t.Fatalf("up: %v", err)
	}
	if n := columns(); n != 5 {
		t.Fatalf("columns after up = %d", n)
	}
	var image, author, license, licenseURL, source, title string
	if err := tx.QueryRow(ctx, `SELECT image_url, image_author, image_license, image_license_url, image_source_url, image_title
		FROM major_hosts WHERE kind = 'olympics' AND year = 2096`).Scan(&image, &author, &license, &licenseURL, &source, &title); err != nil {
		t.Fatal(err)
	}
	if image != "https://upload.wikimedia.org/old.jpg" || author != "" || license != "" || licenseURL != "" || source != "" || title != "" {
		t.Fatalf("existing row after up: %q %q %q %q %q %q", image, author, license, licenseURL, source, title)
	}
	// 表示情報が入った状態でも down は失敗しない。
	if _, err := tx.Exec(ctx, `UPDATE major_hosts SET image_author = 'Taro', image_license = 'CC0' WHERE year = 2096`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, file("down")); err != nil {
		t.Fatalf("down with data: %v", err)
	}
	var still string
	if err := tx.QueryRow(ctx, `SELECT image_url FROM major_hosts WHERE kind = 'olympics' AND year = 2096`).Scan(&still); err != nil || still != image {
		t.Fatalf("row after down: %q %v", still, err)
	}
	if _, err := tx.Exec(ctx, file("up")); err != nil {
		t.Fatalf("up again: %v", err)
	}
}
