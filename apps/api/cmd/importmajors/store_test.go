package main

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/competitions"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/internal/migrate"
	"github.com/jackc/pgx/v5/pgxpool"
)

// 写真が取れなかった回でも、前回取れていた写真を空で上書きしない。
func TestStoreMajorHostsKeepsPreviousImageWhenFetchFails(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is not set")
	}
	if err := config.RequireLocalDatabase(dsn); err != nil {
		t.Fatal(err)
	}
	// 新しい DB でもこのパッケージだけで動くよう、表を先に作っておく(他のパッケージのテストの順番に頼らない)。
	if err := migrate.Up(dsn); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	// kind は制約で決まっているので、本物の行とぶつからない遠い将来の年だけを使う。
	const kind = "olympics"
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM major_hosts WHERE kind = $1 AND year >= 2090`, kind) })
	host := func(year int, city, image string) competitions.MajorHost {
		return competitions.MajorHost{
			Kind: kind, Year: year, Name: "大会", City: city, Country: "日本", Venue: "競技場",
			StartsOn: time.Date(2090, 8, 1, 0, 0, 0, 0, time.UTC), EndsOn: time.Date(2090, 8, 5, 0, 0, 0, 0, time.UTC),
			ScheduleLabel: "2090年8月", PageURL: "https://example.com/", ImageURL: image,
		}
	}
	image := func(year int) string {
		var out string
		if err := pool.QueryRow(ctx, `SELECT image_url FROM major_hosts WHERE kind = $1 AND year = $2`, kind, year).Scan(&out); err != nil {
			t.Fatalf("year %d: %v", year, err)
		}
		return out
	}
	if err := storeMajorHosts(ctx, pool, kind, []competitions.MajorHost{host(2090, "東京", "https://img/a.jpg"), host(2091, "大阪", "https://img/b.jpg")}); err != nil {
		t.Fatal(err)
	}
	// 2回目は写真が取れず、2091年は取り込みからも外れる。同じ開催地の2090年は前回の写真を残す。
	if err := storeMajorHosts(ctx, pool, kind, []competitions.MajorHost{host(2090, "東京", "")}); err != nil {
		t.Fatal(err)
	}
	if got := image(2090); got != "https://img/a.jpg" {
		t.Fatalf("image kept = %q", got)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM major_hosts WHERE kind = $1 AND year = 2091`, kind).Scan(&n); err != nil || n != 0 {
		t.Fatalf("dropped year still stored: %d %v", n, err)
	}
	// 開催地が変わったときは、前の開催地の写真を引き継がない。
	if err := storeMajorHosts(ctx, pool, kind, []competitions.MajorHost{host(2090, "福岡", "")}); err != nil {
		t.Fatal(err)
	}
	if got := image(2090); got != "" {
		t.Fatalf("image for a different city = %q", got)
	}
}

// #1553 T6：写真の URL と表示情報（作者・ライセンス・出典・タイトル）は常に組で置き換え・残し・空にする。
func TestStoreMajorHostsKeepsPhotoAttributionAsPair(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is not set")
	}
	if err := config.RequireLocalDatabase(dsn); err != nil {
		t.Fatal(err)
	}
	if err := migrate.Up(dsn); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	const kind = "worlds"
	// プールを閉じる前に消す（defer は後に書いたものから動く）。
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM major_hosts WHERE kind = $1 AND year >= 2090`, kind) }()
	type pair struct{ URL, Author, License, LicenseURL, Source, Title string }
	host := func(city string, p pair) competitions.MajorHost {
		return competitions.MajorHost{
			Kind: kind, Year: 2092, Name: "大会", City: city, Country: "日本", Venue: "競技場",
			StartsOn: time.Date(2092, 8, 1, 0, 0, 0, 0, time.UTC), EndsOn: time.Date(2092, 8, 5, 0, 0, 0, 0, time.UTC),
			ScheduleLabel: "2092年8月", PageURL: "https://example.com/",
			ImageURL: p.URL, ImageAuthor: p.Author, ImageLicense: p.License, ImageLicenseURL: p.LicenseURL,
			ImageSourceURL: p.Source, ImageTitle: p.Title,
		}
	}
	stored := func() pair {
		var p pair
		if err := pool.QueryRow(ctx, `SELECT image_url, image_author, image_license, image_license_url, image_source_url, image_title
			FROM major_hosts WHERE kind = $1 AND year = 2092`, kind).Scan(&p.URL, &p.Author, &p.License, &p.LicenseURL, &p.Source, &p.Title); err != nil {
			t.Fatal(err)
		}
		return p
	}
	first := pair{"https://img/a.jpg", "Taro", "CC BY 4.0", "https://creativecommons.org/licenses/by/4.0", "https://commons.wikimedia.org/wiki/File:A.jpg", "A"}
	second := pair{"https://img/b.jpg", "", "Public domain", "", "https://commons.wikimedia.org/wiki/File:B.jpg", ""}
	if err := storeMajorHosts(ctx, pool, kind, []competitions.MajorHost{host("東京", first)}); err != nil {
		t.Fatal(err)
	}
	if got := stored(); got != first {
		t.Fatalf("first = %+v", got)
	}
	// (a) 新しい写真が取れたら、表示情報ごと置き換わる（作者・タイトル・ライセンス URL が空の組でも前の値を残さない）。
	if err := storeMajorHosts(ctx, pool, kind, []competitions.MajorHost{host("東京", second)}); err != nil {
		t.Fatal(err)
	}
	if got := stored(); got != second {
		t.Fatalf("replaced = %+v", got)
	}
	// (b) 取れず同じ開催地なら、前回の組がそのまま残る。
	if err := storeMajorHosts(ctx, pool, kind, []competitions.MajorHost{host("東京", pair{})}); err != nil {
		t.Fatal(err)
	}
	if got := stored(); got != second {
		t.Fatalf("kept = %+v", got)
	}
	// (c) 開催地が変わって写真が無ければ、組全体が空になる。
	if err := storeMajorHosts(ctx, pool, kind, []competitions.MajorHost{host("福岡", pair{})}); err != nil {
		t.Fatal(err)
	}
	if got := stored(); got != (pair{}) {
		t.Fatalf("cleared = %+v", got)
	}
}
