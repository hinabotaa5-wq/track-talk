package competitions

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"unicode/utf8"
)

// licensed は、テスト用に表示情報の揃った候補にする（CC BY-SA 4.0・作者あり）。
func licensed(image commonsImage) commonsImage {
	image.SourceURL = "https://commons.wikimedia.org/wiki/" + strings.ReplaceAll(image.Title, " ", "_")
	image.Artist = "Photographer"
	image.LicenseShortName = "CC BY-SA 4.0"
	image.LicenseURL = "https://creativecommons.org/licenses/by-sa/4.0"
	image.AttributionRequired = "true"
	return image
}

// T1：extmetadata 付きの Commons API 応答から表示情報を取り出す。Attribution は Artist より優先。
func TestParseCommonsImagesReadsAttribution(t *testing.T) {
	body := []byte(`{"query":{"pages":[{"title":"File:Beijing Skyline.jpg","imageinfo":[{
		"thumburl":"https://upload.wikimedia.org/wikipedia/commons/thumb/a/a3/Beijing_Skyline.jpg/960px-Beijing_Skyline.jpg",
		"url":"https://upload.wikimedia.org/wikipedia/commons/a/a3/Beijing_Skyline.jpg",
		"descriptionurl":"https://commons.wikimedia.org/wiki/File:Beijing_Skyline.jpg",
		"width":3000,"height":2000,"mime":"image/jpeg",
		"extmetadata":{
			"Artist":{"value":"<a href=\"//commons.wikimedia.org/wiki/User:Taro\" title=\"User:Taro\">Taro</a>","source":"commons-desc-page"},
			"Attribution":{"value":"Photo by Taro Yamada","source":"commons-desc-page"},
			"LicenseShortName":{"value":"CC BY-SA 4.0","source":"commons-desc-page"},
			"LicenseUrl":{"value":"https://creativecommons.org/licenses/by-sa/4.0","source":"commons-desc-page"},
			"AttributionRequired":{"value":"true","source":"commons-desc-page"},
			"ObjectName":{"value":"Beijing &amp; CBD skyline","source":"commons-desc-page"},
			"DateTime":{"value":20200101,"source":"mediawiki-metadata"}
		}}]}]}}`)
	images := parseCommonsImages(body)
	if len(images) != 1 {
		t.Fatalf("images: %+v", images)
	}
	photo, ok := images[0].photo()
	if !ok {
		t.Fatalf("photo rejected: %+v", images[0])
	}
	want := CityPhoto{
		URL:        "https://upload.wikimedia.org/wikipedia/commons/thumb/a/a3/Beijing_Skyline.jpg/960px-Beijing_Skyline.jpg",
		Author:     "Photo by Taro Yamada",
		License:    "CC BY-SA 4.0",
		LicenseURL: "https://creativecommons.org/licenses/by-sa/4.0",
		SourceURL:  "https://commons.wikimedia.org/wiki/File:Beijing_Skyline.jpg",
		Title:      "Beijing & CBD skyline",
	}
	if photo != want {
		t.Fatalf("photo:\n got %+v\nwant %+v", photo, want)
	}
	// Attribution が空なら Artist（HTML を除いたもの）。
	images[0].Attribution = ""
	photo, _ = images[0].photo()
	if photo.Author != "Taro" {
		t.Fatalf("artist fallback: %q", photo.Author)
	}
}

// T2：HTML・リンク・エンティティを除いた平文にし、200ルーンを超えたら「…」で切る。
func TestAttributionTextStripsHTML(t *testing.T) {
	cases := map[string]string{
		`<a href="//commons.wikimedia.org/wiki/User:A">A&nbsp;B</a>`:      "A B",
		"<span class=\"fn\">Jos&eacute;   Smith</span>\n<br/>(2019)":      "José Smith (2019)",
		`Taro<script>alert("x")</script> Yamada<style>p{}</style>`:        "Taro Yamada",
		`&lt;b&gt;bold&lt;/b&gt;`:                                         "<b>bold</b>",
		`<div><p>First</p><p>Second</p></div>`:                            "First Second",
		`Photo by <a href="https://example.test">Hanako</a>, <i>2010</i>`: "Photo by Hanako, 2010",
		`<img src=x onerror=alert(1)>Name`:                                "Name",
		"   ":                                                             "",
	}
	for in, want := range cases {
		if got := attributionText(in); got != want {
			t.Errorf("attributionText(%q) = %q, want %q", in, got, want)
		}
	}
	for _, in := range []string{`<script>alert(1)</script>`, `<iframe src="x"></iframe>`} {
		if got := attributionText(in); strings.Contains(got, "<") || strings.Contains(got, "alert") {
			t.Errorf("tag left as text: %q", got)
		}
	}
	long := strings.Repeat("あ", 250)
	got := attributionText("<b>" + long + "</b>")
	if utf8.RuneCountInString(got) != 201 || !strings.HasSuffix(got, "…") || !strings.HasPrefix(got, strings.Repeat("あ", 200)) {
		t.Fatalf("truncate: %d runes %q", utf8.RuneCountInString(got), got)
	}
	exact := strings.Repeat("い", 200)
	if attributionText(exact) != exact {
		t.Fatal("200 runes should not be cut")
	}
}

// T3：許可リストと作者の要否。
func TestCommonsPhotoLicenseAllowList(t *testing.T) {
	base := func(license, required, artist string) commonsImage {
		return commonsImage{
			Title: "File:City.jpg", URL: "https://upload.wikimedia.org/x.jpg", Width: 2000, Height: 1500, MIME: "image/jpeg",
			SourceURL: "https://commons.wikimedia.org/wiki/File:City.jpg", Artist: artist,
			LicenseShortName: license, AttributionRequired: required,
		}
	}
	for _, license := range []string{"CC BY 4.0", "CC BY 2.0", "CC BY", "CC BY-SA 3.0", "CC BY-SA 4.0", "CC BY-SA", "CC0", "CC0 1.0", "Public domain", "Public Domain"} {
		if _, ok := base(license, "true", "Taro").photo(); !ok {
			t.Errorf("%q should be allowed", license)
		}
	}
	for _, license := range []string{
		"CC BY-NC 4.0", "CC BY-ND 4.0", "CC BY-NC-SA 2.0", "GFDL", "GFDL 1.2", "", "Unknown", "Copyrighted free use",
		"CC BY-SA 3.0, GFDL", "CC BY-SA 3.0 / GFDL", "CC BY-SA 2.0 de", "cc by 4.0", "CC-BY 4.0", "Attribution",
	} {
		if _, ok := base(license, "false", "Taro").photo(); ok {
			t.Errorf("%q should be rejected", license)
		}
	}
	// 作者の表示が要るのに作者が空なら使わない。パブリックドメインで作者が空なら使う。
	if _, ok := base("CC BY 4.0", "true", "").photo(); ok {
		t.Error("attribution required without author should be rejected")
	}
	if _, ok := base("CC BY 4.0", "true", "<a href=x></a>").photo(); ok {
		t.Error("author that is only markup should count as empty")
	}
	if photo, ok := base("Public domain", "false", "").photo(); !ok || photo.Author != "" {
		t.Errorf("public domain without author: %+v %v", photo, ok)
	}
	// AttributionRequired は文字列 "true" のときだけ真。
	if _, ok := base("CC0", "", "").photo(); !ok {
		t.Error("missing AttributionRequired should not require an author")
	}
	// 出典・ライセンス URL の形。
	bad := base("CC BY 4.0", "true", "Taro")
	bad.SourceURL = "https://en.wikipedia.org/wiki/File:City.jpg"
	if _, ok := bad.photo(); ok {
		t.Error("non-Commons description URL should be rejected")
	}
	bad = base("CC BY 4.0", "true", "Taro")
	bad.LicenseURL = "http://creativecommons.org/licenses/by/4.0"
	if _, ok := bad.photo(); ok {
		t.Error("non-https license URL should be rejected")
	}
	noLicenseURL := base("CC BY 4.0", "true", "Taro")
	if photo, ok := noLicenseURL.photo(); !ok || photo.LicenseURL != "" {
		t.Errorf("license without URL should be kept without link: %+v %v", photo, ok)
	}
}

// T4：最上位の候補が許可リスト外でも、次点の適合候補に繰り上がる。適合候補が無ければ写真なし。
func TestChooseCityPhotoSkipsUnlicensedCandidates(t *testing.T) {
	top := licensed(commonsImage{Title: "File:Beijing Skyline night.jpg", URL: "https://example.test/top.jpg", Width: 4000, Height: 3000, MIME: "image/jpeg"})
	top.LicenseShortName = "CC BY-NC 4.0"
	second := licensed(commonsImage{Title: "File:Beijing view.jpg", URL: "https://example.test/second.jpg", Width: 2000, Height: 1500, MIME: "image/jpeg"})
	third := licensed(commonsImage{Title: "File:Beijing small.jpg", URL: "https://example.test/third.jpg", Width: 900, Height: 700, MIME: "image/jpeg"})
	got, ok := chooseCityPhoto([]commonsImage{top, third, second})
	if !ok || got.URL != "https://example.test/second.jpg" || got.License != "CC BY-SA 4.0" || got.Author != "Photographer" {
		t.Fatalf("chosen: %+v %v", got, ok)
	}
	noAuthor := second
	noAuthor.Artist = ""
	if _, ok := chooseCityPhoto([]commonsImage{top, noAuthor}); ok {
		t.Fatal("no usable candidate should mean no photo")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// stubWiki は、Commons の File: 照会だけに答える。files に無いファイルは missing を返す。ほかの通信は 404。
func stubWiki(t *testing.T, files map[string]string) *[]string {
	t.Helper()
	var asked []string
	old := getBodyClient
	getBodyClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		reply := func(code int, body string) (*http.Response, error) {
			return &http.Response{StatusCode: code, Status: http.StatusText(code), Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
		}
		if r.URL.Host != "commons.wikimedia.org" {
			return reply(http.StatusNotFound, "")
		}
		q := r.URL.Query()
		if q.Get("iiprop") != commonsInfoProps || q.Get("iiextmetadatafilter") != commonsMetadataFields {
			t.Errorf("commons query missing extmetadata: %s", r.URL.RawQuery)
		}
		title := q.Get("titles")
		asked = append(asked, title)
		if body, ok := files[title]; ok {
			return reply(http.StatusOK, body)
		}
		return reply(http.StatusOK, `{"query":{"pages":[{"title":`+jsonString(title)+`,"missing":true}]}}`)
	})}
	t.Cleanup(func() { getBodyClient = old })
	return &asked
}

func jsonString(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
}

func commonsFileBody(title, license, required, artist string) string {
	return `{"query":{"pages":[{"title":` + jsonString(title) + `,"imageinfo":[{
		"thumburl":"https://upload.wikimedia.org/wikipedia/commons/thumb/a/ab/X.jpg/960px-X.jpg",
		"descriptionurl":"https://commons.wikimedia.org/wiki/` + url.PathEscape(strings.ReplaceAll(title, " ", "_")) + `",
		"width":3000,"height":2000,"mime":"image/jpeg",
		"extmetadata":{
			"Artist":{"value":` + jsonString(artist) + `},
			"LicenseShortName":{"value":` + jsonString(license) + `},
			"LicenseUrl":{"value":"https://creativecommons.org/licenses/by/4.0"},
			"AttributionRequired":{"value":` + jsonString(required) + `}
		}}]}]}}`
}

// T5：日本語版代表画像の URL からファイル名を取り出す（thumb 形・直接形）。
func TestCommonsFileFromURL(t *testing.T) {
	cases := map[string]string{
		"https://upload.wikimedia.org/wikipedia/commons/thumb/a/a3/Beijing_Skyline.jpg/330px-Beijing_Skyline.jpg":               "Beijing_Skyline.jpg",
		"https://upload.wikimedia.org/wikipedia/commons/a/a3/Beijing_Skyline.jpg":                                               "Beijing_Skyline.jpg",
		"https://upload.wikimedia.org/wikipedia/commons/thumb/1/12/Stadtbild_M%C3%BCnchen.jpg/330px-Stadtbild_M%C3%BCnchen.jpg": "Stadtbild_München.jpg",
	}
	for in, want := range cases {
		if got, ok := commonsFileFromURL(in); !ok || got != want {
			t.Errorf("%s: %q %v", in, got, ok)
		}
	}
	for _, in := range []string{
		"https://upload.wikimedia.org/wikipedia/ja/thumb/a/a3/Local.jpg/330px-Local.jpg",
		"https://example.test/wikipedia/commons/a/a3/X.jpg",
		"https://upload.wikimedia.org/wikipedia/commons/a/X.jpg",
		"",
	} {
		if got, ok := commonsFileFromURL(in); ok {
			t.Errorf("%s should be rejected: %q", in, got)
		}
	}
}

// T5：フォールバックは Commons で照合でき、適合すれば表示情報付き。不適合・Commons に無いものは次へ、尽きれば写真なし。
func TestLeadPhotoFromCommonsChecksLicense(t *testing.T) {
	asked := stubWiki(t, map[string]string{
		"File:Good_City.jpg": commonsFileBody("File:Good City.jpg", "CC BY 4.0", "true", "<a href=\"x\">Hanako</a>"),
		"File:NC_City.jpg":   commonsFileBody("File:NC City.jpg", "CC BY-NC 4.0", "true", "Hanako"),
	})
	ctx := context.Background()
	lead := "https://upload.wikimedia.org/wikipedia/commons/thumb/a/ab/Good_City.jpg/330px-Good_City.jpg?x=1"
	photo, ok := leadPhotoFromCommons(ctx, lead)
	if !ok || photo.URL != "https://upload.wikimedia.org/wikipedia/commons/thumb/a/ab/Good_City.jpg/330px-Good_City.jpg" ||
		photo.Author != "Hanako" || photo.License != "CC BY 4.0" || photo.SourceURL != "https://commons.wikimedia.org/wiki/File:Good_City.jpg" {
		t.Fatalf("good: %+v %v", photo, ok)
	}
	if _, ok := leadPhotoFromCommons(ctx, "https://upload.wikimedia.org/wikipedia/commons/a/ab/NC_City.jpg"); ok {
		t.Fatal("NC license should be rejected")
	}
	if _, ok := leadPhotoFromCommons(ctx, "https://upload.wikimedia.org/wikipedia/commons/a/ab/Missing_City.jpg"); ok {
		t.Fatal("file missing on Commons should be rejected")
	}
	before := len(*asked)
	if _, ok := leadPhotoFromCommons(ctx, "https://upload.wikimedia.org/wikipedia/ja/a/ab/Good_City.jpg"); ok || len(*asked) != before {
		t.Fatal("ja-local file should not be looked up on Commons")
	}
	// モンタージュ・ロゴの除外は Commons 照会の前に効く（既存の usableLeadPhoto）。
	if usableLeadPhoto("https://upload.wikimedia.org/wikipedia/commons/thumb/b/bc/Beijing_montage_2019.png/330px-Beijing_montage_2019.png") {
		t.Fatal("montage should still be rejected")
	}
}

// T5：フォールバックの中で、不適合のページで止まらず次のページ・都市名へ進む。
func TestWikiCityLeadMovesPastUnlicensedPage(t *testing.T) {
	stubWiki(t, map[string]string{
		"File:NC_City.jpg":   commonsFileBody("File:NC City.jpg", "CC BY-NC 4.0", "true", "Hanako"),
		"File:Good_City.jpg": commonsFileBody("File:Good City.jpg", "CC BY 4.0", "true", "Hanako"),
	})
	old := getBodyClient
	getBodyClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "ja.wikipedia.org" {
			thumb := map[string]string{
				"/api/rest_v1/page/summary/都市A": "https://upload.wikimedia.org/wikipedia/commons/thumb/a/ab/NC_City.jpg/330px-NC_City.jpg",
				"/api/rest_v1/page/summary/大会B": "https://upload.wikimedia.org/wikipedia/ja/thumb/a/ab/Local.jpg/330px-Local.jpg",
				"/api/rest_v1/page/summary/都市名": "https://upload.wikimedia.org/wikipedia/commons/a/ab/Good_City.jpg",
			}[r.URL.Path]
			body := `{"type":"standard","thumbnail":{"source":` + jsonString(thumb) + `}}`
			return &http.Response{StatusCode: 200, Status: "OK", Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
		}
		return old.Transport.RoundTrip(r)
	})}
	t.Cleanup(func() { getBodyClient = old })
	host := MajorHost{City: "都市名", CityPageURL: "https://ja.wikipedia.org/wiki/都市A", PageURL: "https://ja.wikipedia.org/wiki/大会B"}
	photo, ok := wikiCityLead(context.Background(), host)
	if !ok || photo.URL != "https://upload.wikimedia.org/wikipedia/commons/a/ab/Good_City.jpg" || photo.License != "CC BY 4.0" {
		t.Fatalf("lead: %+v %v", photo, ok)
	}
	host.City = ""
	if _, ok := wikiCityLead(context.Background(), host); ok {
		t.Fatal("no licensed lead photo should mean no photo")
	}
}

// attachThumbnails は、写真が取れなければ URL と表示情報を組ごと空にする。
func TestSetPhotoKeepsPairTogether(t *testing.T) {
	host := MajorHost{ImageURL: "old", ImageAuthor: "a", ImageLicense: "CC0", ImageSourceURL: "s", ImageTitle: "t", ImageLicenseURL: "l"}
	host.setPhoto(CityPhoto{})
	if host.ImageURL != "" || host.ImageAuthor != "" || host.ImageLicense != "" || host.ImageSourceURL != "" || host.ImageTitle != "" || host.ImageLicenseURL != "" {
		t.Fatalf("pair not cleared: %+v", host)
	}
}
