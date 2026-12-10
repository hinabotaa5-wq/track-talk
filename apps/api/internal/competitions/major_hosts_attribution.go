package competitions

import (
	"encoding/json"
	"io"
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

// 開催都市の写真の作者・ライセンス・出典（#1553）。
// Commons の写真は CC BY / CC BY-SA などで、作者の表示・ライセンスへのリンク・改変の明示が要る。
// 取得時に表示情報を一緒に取り、確かめられない写真は使わない（fail closed）。

const (
	// descriptionurl（ファイルページ）は iiprop=url で返る。
	commonsInfoProps      = "url|size|mime|extmetadata"
	commonsMetadataFields = "Artist|Attribution|LicenseShortName|LicenseUrl|AttributionRequired|ObjectName"
	// 作者名・タイトルの表示上限（ルーン数）。超えた分は切って「…」を付ける。
	attributionMaxRunes = 200
	commonsFilePrefix   = "https://commons.wikimedia.org/"
)

// CityPhoto は、表示してよいと確かめた写真1枚と、その表示情報の組。
// URL と表示情報は必ず組で扱う（片方だけ残したり入れ替えたりしない）。
type CityPhoto struct {
	URL        string
	Author     string
	License    string
	LicenseURL string
	SourceURL  string
	Title      string
}

// commonsMetadataEntry は extmetadata の1項目。value は文字列のことが多いが、数値などで来ても落ちないようにする。
type commonsMetadataEntry struct {
	Value json.RawMessage `json:"value"`
}

func (e commonsMetadataEntry) text() string {
	if len(e.Value) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(e.Value, &s); err == nil {
		return s
	}
	return ""
}

// 許可するライセンス名。版数付き（CC BY 4.0 など）は可。NC・ND・GFDL・国別版（CC BY-SA 2.0 de など）・
// 複数ライセンスの併記は、ここにきれいに一致しないので使わない。
var allowedLicense = regexp.MustCompile(`^(?:(?i:public domain)|CC0(?: 1\.0)?|CC BY(?:-SA)?(?: [1-4]\.[0-9])?)$`)

func allowedPhotoLicense(name string) bool {
	return allowedLicense.MatchString(name)
}

// photo は、Commons の1ファイルを表示してよいか確かめ、表示情報を整えて返す。
// 満たさなければ false（呼び出し側は次の候補・次の経路へ進む）。
func (image commonsImage) photo() (CityPhoto, bool) {
	if image.URL == "" {
		return CityPhoto{}, false
	}
	license := attributionText(image.LicenseShortName)
	if !allowedPhotoLicense(license) {
		return CityPhoto{}, false
	}
	source := strings.TrimSpace(image.SourceURL)
	if !strings.HasPrefix(source, commonsFilePrefix) {
		return CityPhoto{}, false
	}
	licenseURL := strings.TrimSpace(attributionText(image.LicenseURL))
	if licenseURL != "" && !strings.HasPrefix(licenseURL, "https://") {
		return CityPhoto{}, false
	}
	author := attributionText(image.Attribution)
	if author == "" {
		author = attributionText(image.Artist)
	}
	if strings.TrimSpace(image.AttributionRequired) == "true" && author == "" {
		return CityPhoto{}, false
	}
	return CityPhoto{
		URL:        image.URL,
		Author:     author,
		License:    license,
		LicenseURL: licenseURL,
		SourceURL:  source,
		Title:      attributionText(image.ObjectName),
	}, true
}

// attributionText は、HTML を含み得る表示情報を表示用の平文にする。
// タグを除き（script・style は中身ごと捨てる）、エンティティを復号し、空白をまとめ、上限で切る。
func attributionText(raw string) string {
	var b strings.Builder
	z := html.NewTokenizer(strings.NewReader(raw))
	skip := 0
loop:
	for {
		switch z.Next() {
		case html.ErrorToken:
			if z.Err() != io.EOF {
				return ""
			}
			break loop
		case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
			token := z.Token()
			if dropsContent(token.Data) {
				if token.Type == html.StartTagToken {
					skip++
				} else if token.Type == html.EndTagToken && skip > 0 {
					skip--
				}
			}
			// 段落や改行のタグは語の区切りにする（インラインのリンクなどは前後をつなげたまま）。
			if breaksWords(token.Data) {
				b.WriteByte(' ')
			}
		case html.TextToken:
			if skip == 0 {
				b.Write(z.Text())
			}
		}
	}
	text := strings.Join(strings.Fields(b.String()), " ")
	runes := []rune(text)
	if len(runes) > attributionMaxRunes {
		return strings.TrimSpace(string(runes[:attributionMaxRunes])) + "…"
	}
	return text
}

func breaksWords(tag string) bool {
	switch tag {
	case "br", "p", "div", "li", "ul", "ol", "tr", "td", "th", "table", "hr":
		return true
	default:
		return false
	}
}

func dropsContent(tag string) bool {
	switch tag {
	case "script", "style", "noscript", "template", "iframe", "object":
		return true
	default:
		return false
	}
}
