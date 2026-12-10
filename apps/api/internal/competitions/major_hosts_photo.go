package competitions

import (
	"context"
	"encoding/json"
	"net/url"
	"path"
	"regexp"
	"strings"
)

const (
	commonsAPI  = "https://commons.wikimedia.org/w/api.php"
	englishWiki = "https://en.wikipedia.org/w/api.php"
	// 960 is a Wikimedia thumbnail step. A 1200px request is served as a 1280px file.
	thumbWidth = "960"
)

// cityLandscape は、英語版 Wikipedia の都市の記事で、編集者がいちばん上に置いている風景写真。
// その画像は Wikimedia Commons にある。なければ風景のカテゴリから選ぶ。
// どちらも、作者・ライセンス・出典を確かめられた写真だけを使う（#1553）。
func cityLandscape(ctx context.Context, host MajorHost) (CityPhoto, bool) {
	english := englishCityName(ctx, host)
	if english == "" {
		return CityPhoto{}, false
	}
	if photo, ok := englishSkyline(ctx, english); ok {
		return photo, true
	}
	return commonsSkyline(ctx, english)
}

func englishCityName(ctx context.Context, host MajorHost) string {
	title := strings.TrimSpace(host.City)
	if page, ok := wikiTitle(host.CityPageURL); ok {
		title = page
	}
	if title == "" {
		return ""
	}
	query := url.Values{}
	query.Set("action", "query")
	query.Set("format", "json")
	query.Set("formatversion", "2")
	query.Set("prop", "langlinks")
	query.Set("lllang", "en")
	query.Set("redirects", "1")
	query.Set("titles", title)
	body, err := getBody(ctx, wikiAPI+"?"+query.Encode())
	if err != nil {
		return ""
	}
	return englishLangTitle(body)
}

func englishLangTitle(body []byte) string {
	var parsed struct {
		Query struct {
			Pages []struct {
				LangLinks []struct {
					Title string `json:"title"`
				} `json:"langlinks"`
			} `json:"pages"`
		} `json:"query"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return ""
	}
	for _, page := range parsed.Query.Pages {
		if len(page.LangLinks) == 0 {
			continue
		}
		title := strings.TrimSpace(page.LangLinks[0].Title)
		if cut := strings.Index(title, " ("); cut > 0 {
			title = strings.TrimSpace(title[:cut])
		}
		return title
	}
	return ""
}

func englishSkyline(ctx context.Context, english string) (CityPhoto, bool) {
	query := url.Values{}
	query.Set("action", "parse")
	query.Set("page", english)
	query.Set("prop", "wikitext")
	query.Set("section", "0")
	query.Set("redirects", "1")
	query.Set("format", "json")
	query.Set("formatversion", "2")
	body, err := getBody(ctx, englishWiki+"?"+query.Encode())
	if err != nil {
		return CityPhoto{}, false
	}
	file, ok := leadCityFile(leadWikitext(body))
	if !ok {
		return CityPhoto{}, false
	}
	return commonsThumbnail(ctx, file)
}

func leadWikitext(body []byte) string {
	var parsed struct {
		Parse struct {
			Wikitext json.RawMessage `json:"wikitext"`
		} `json:"parse"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return ""
	}
	raw := strings.TrimSpace(string(parsed.Parse.Wikitext))
	if raw == "" {
		return ""
	}
	if raw[0] == '"' {
		var text string
		if err := json.Unmarshal(parsed.Parse.Wikitext, &text); err != nil {
			return ""
		}
		return text
	}
	var boxed struct {
		Star string `json:"*"`
	}
	if err := json.Unmarshal(parsed.Parse.Wikitext, &boxed); err != nil {
		return ""
	}
	return boxed.Star
}

func leadCityFile(wikitext string) (string, bool) {
	for _, name := range []string{"image_skyline", "image1", "image"} {
		file, ok := photoFileName(wikiParam(wikitext, name))
		if ok {
			return file, true
		}
	}
	return "", false
}

func wikiParam(text, name string) string {
	pattern := regexp.MustCompile(`(?m)^[ \t]*\|[ \t]*` + regexp.QuoteMeta(name) + `[ \t]*=[ \t]*(.*)$`)
	match := pattern.FindStringSubmatch(text)
	if match == nil {
		return ""
	}
	return strings.TrimSpace(match[1])
}

func photoFileName(raw string) (string, bool) {
	name := strings.TrimSpace(raw)
	name = strings.TrimPrefix(name, "[[")
	if cut := strings.Index(name, "]]"); cut >= 0 {
		name = name[:cut]
	}
	if cut := strings.Index(name, "|"); cut >= 0 {
		name = name[:cut]
	}
	name = strings.TrimSpace(name)
	lower := strings.ToLower(name)
	for _, prefix := range []string{"file:", "image:"} {
		if strings.HasPrefix(lower, prefix) {
			name = strings.TrimSpace(name[len(prefix):])
			lower = strings.ToLower(name)
			break
		}
	}
	if name == "" || strings.Contains(name, "{{") || strings.Contains(name, "}}") {
		return "", false
	}
	if !strings.HasSuffix(lower, ".jpg") && !strings.HasSuffix(lower, ".jpeg") && !strings.HasSuffix(lower, ".png") && !strings.HasSuffix(lower, ".webp") {
		return "", false
	}
	if rejectedPhotoName(name) {
		return "", false
	}
	return name, true
}

func rejectedPhotoName(name string) bool {
	bad := map[string]bool{
		"montage": true, "collage": true, "logo": true, "flag": true,
		"map": true, "maps": true, "locator": true, "emblem": true,
		"seal": true, "diagram": true, "icon": true, "icons": true,
		"symbol": true, "symbols": true, "svg": true, "banner": true,
		"pictogram": true, "coat": true,
	}
	for _, token := range photoTokens(name) {
		if bad[token] {
			return true
		}
	}
	return false
}

func photoTokens(name string) []string {
	var tokens []string
	var current []rune
	for _, r := range strings.ToLower(name) {
		if r >= 'a' && r <= 'z' {
			current = append(current, r)
			continue
		}
		if len(current) > 0 {
			tokens = append(tokens, string(current))
			current = nil
		}
	}
	if len(current) > 0 {
		tokens = append(tokens, string(current))
	}
	return tokens
}

func commonsSkyline(ctx context.Context, english string) (CityPhoto, bool) {
	for _, category := range []string{
		"Category:Skylines of " + english,
		"Category:Views of " + english,
		"Category:Panoramics of " + english,
		"Category:Skylines in " + english,
		"Category:Views in " + english,
	} {
		if photo, ok := chooseCityPhoto(commonsCategory(ctx, category)); ok {
			return photo, true
		}
	}
	return chooseCityPhoto(commonsSearch(ctx, `"`+english+`" skyline`))
}

func commonsCategory(ctx context.Context, category string) []commonsImage {
	return commonsImages(ctx, url.Values{
		"generator":  {"categorymembers"},
		"gcmtitle":   {category},
		"gcmtype":    {"file"},
		"gcmlimit":   {"40"},
		"prop":       {"imageinfo"},
		"iiprop":     {commonsInfoProps},
		"iiurlwidth": {thumbWidth},
	})
}

func commonsSearch(ctx context.Context, search string) []commonsImage {
	return commonsImages(ctx, url.Values{
		"generator":    {"search"},
		"gsrsearch":    {search},
		"gsrnamespace": {"6"},
		"gsrlimit":     {"20"},
		"prop":         {"imageinfo"},
		"iiprop":       {commonsInfoProps},
		"iiurlwidth":   {thumbWidth},
	})
}

func commonsThumbnail(ctx context.Context, fileName string) (CityPhoto, bool) {
	images := commonsFile(ctx, fileName)
	if len(images) == 0 || !photoMIME(images[0].MIME) || rejectedPhotoName(images[0].Title) {
		return CityPhoto{}, false
	}
	return images[0].photo()
}

func commonsFile(ctx context.Context, fileName string) []commonsImage {
	return commonsImages(ctx, url.Values{
		"titles":     {"File:" + fileName},
		"prop":       {"imageinfo"},
		"iiprop":     {commonsInfoProps},
		"iiurlwidth": {thumbWidth},
	})
}

type commonsImage struct {
	Title  string
	URL    string
	Width  int
	Height int
	MIME   string
	// 以下は Commons のファイルページの表示情報（extmetadata）。整形前の値のまま持つ。
	SourceURL           string
	Artist              string
	Attribution         string
	LicenseShortName    string
	LicenseURL          string
	AttributionRequired string
	ObjectName          string
}

func commonsImages(ctx context.Context, query url.Values) []commonsImage {
	query.Set("iiextmetadatafilter", commonsMetadataFields)
	query.Set("action", "query")
	query.Set("format", "json")
	query.Set("formatversion", "2")
	body, err := getBody(ctx, commonsAPI+"?"+query.Encode())
	if err != nil {
		return nil
	}
	return parseCommonsImages(body)
}

func parseCommonsImages(body []byte) []commonsImage {
	var parsed struct {
		Query struct {
			Pages []struct {
				Title     string `json:"title"`
				Missing   bool   `json:"missing"`
				ImageInfo []struct {
					ThumbURL       string                          `json:"thumburl"`
					URL            string                          `json:"url"`
					DescriptionURL string                          `json:"descriptionurl"`
					Width          int                             `json:"width"`
					Height         int                             `json:"height"`
					MIME           string                          `json:"mime"`
					ExtMetadata    map[string]commonsMetadataEntry `json:"extmetadata"`
				} `json:"imageinfo"`
			} `json:"pages"`
		} `json:"query"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil
	}
	var images []commonsImage
	for _, page := range parsed.Query.Pages {
		if page.Missing || len(page.ImageInfo) == 0 {
			continue
		}
		info := page.ImageInfo[0]
		photoURL := info.ThumbURL
		if photoURL == "" {
			photoURL = info.URL
		}
		meta := func(key string) string { return info.ExtMetadata[key].text() }
		images = append(images, commonsImage{
			Title: page.Title, URL: canonicalPhotoURL(photoURL), Width: info.Width, Height: info.Height, MIME: info.MIME,
			SourceURL:           strings.TrimSpace(info.DescriptionURL),
			Artist:              meta("Artist"),
			Attribution:         meta("Attribution"),
			LicenseShortName:    meta("LicenseShortName"),
			LicenseURL:          meta("LicenseUrl"),
			AttributionRequired: meta("AttributionRequired"),
			ObjectName:          meta("ObjectName"),
		})
	}
	return images
}

// chooseCityPhoto は、作者・ライセンス・出典を確かめられた候補の中から、いちばん点の高い写真を選ぶ。
// 点の高い候補がライセンスで外れても、次点の適合候補に繰り上げる（不適合で写真なしに倒さない）。
func chooseCityPhoto(images []commonsImage) (CityPhoto, bool) {
	bestScore := -1
	var best CityPhoto
	for _, image := range images {
		score := cityPhotoScore(image)
		if score <= bestScore {
			continue
		}
		photo, ok := image.photo()
		if !ok {
			continue
		}
		bestScore = score
		best = photo
	}
	if bestScore < 0 {
		return CityPhoto{}, false
	}
	return best, true
}

func cityPhotoScore(image commonsImage) int {
	if image.URL == "" || image.Width < 800 || image.Height <= 0 || image.Width <= image.Height {
		return -1
	}
	if !photoMIME(image.MIME) || rejectedPhotoName(image.Title) {
		return -1
	}
	ratio := float64(image.Width) / float64(image.Height)
	if ratio > 2.4 {
		return -1
	}
	delta := ratio - 4.0/3.0
	if delta < 0 {
		delta = -delta
	}
	score := image.Width + int((1.2-delta)*10000)
	for _, token := range photoTokens(image.Title) {
		if token == "skyline" {
			score += 8000
			break
		}
	}
	return score
}

func canonicalPhotoURL(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" {
		return strings.TrimSpace(raw)
	}
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String()
}

func photoMIME(mime string) bool {
	switch strings.ToLower(mime) {
	case "image/jpeg", "image/jpg", "image/png", "image/webp":
		return true
	default:
		return false
	}
}

// wikiCityLead は日本語版 Wikipedia の代表画像。Commons のファイルで、作者・ライセンス・出典を
// 確かめられたときだけ使う。合わなければ次のページ、最後に都市名で引き直す。
func wikiCityLead(ctx context.Context, host MajorHost) (CityPhoto, bool) {
	try := func(image string, err error) (CityPhoto, bool) {
		if err != nil || !usableLeadPhoto(image) {
			return CityPhoto{}, false
		}
		return leadPhotoFromCommons(ctx, image)
	}
	for _, page := range photoPages(host) {
		if photo, ok := try(wikiThumbnail(ctx, page)); ok {
			return photo, true
		}
	}
	if host.City == "" {
		return CityPhoto{}, false
	}
	return try(wikiSummaryThumbnail(ctx, host.City))
}

// leadPhotoFromCommons は、代表画像の URL のファイルを Commons で引き、表示情報が揃えば採用する。
// URL は代表画像のもの（同じファイルのサムネイル）をそのまま使う。
func leadPhotoFromCommons(ctx context.Context, image string) (CityPhoto, bool) {
	name, ok := commonsFileFromURL(image)
	if !ok {
		return CityPhoto{}, false
	}
	images := commonsFile(ctx, name)
	if len(images) == 0 {
		return CityPhoto{}, false
	}
	photo, ok := images[0].photo()
	if !ok {
		return CityPhoto{}, false
	}
	photo.URL = canonicalPhotoURL(image)
	return photo, true
}

// commonsFileFromURL は upload.wikimedia.org の Commons の画像 URL からファイル名を取り出す。
// サムネイル形 /wikipedia/commons/thumb/a/ab/<名前>/<幅>px-<名前> と直接形 /wikipedia/commons/a/ab/<名前> の両方。
// 日本語版ローカルのファイル（/wikipedia/ja/...）は Commons に同名の別ファイルがあり得るので引かない。
func commonsFileFromURL(raw string) (string, bool) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host != "upload.wikimedia.org" {
		return "", false
	}
	parts := strings.Split(strings.TrimPrefix(parsed.EscapedPath(), "/"), "/")
	if len(parts) < 5 || parts[0] != "wikipedia" || parts[1] != "commons" {
		return "", false
	}
	var escaped string
	switch {
	case parts[2] == "thumb" && len(parts) == 7:
		escaped = parts[5]
	case parts[2] != "thumb" && len(parts) == 5:
		escaped = parts[4]
	default:
		return "", false
	}
	name, err := url.PathUnescape(escaped)
	if err != nil || strings.TrimSpace(name) == "" {
		return "", false
	}
	return name, true
}

func usableLeadPhoto(raw string) bool {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Path == "" {
		return false
	}
	name, err := url.PathUnescape(path.Base(parsed.Path))
	if err != nil {
		name = path.Base(parsed.Path)
	}
	_, ok := photoFileName(name)
	return ok
}
