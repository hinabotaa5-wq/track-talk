package pricingrates

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"golang.org/x/net/html"
)

const usdURL = "https://www.stat-search.boj.or.jp/ssi/mtshtml/csv/fm08_d_1.csv"
const gbpBase = "https://www.boj.or.jp/about/services/tame/tame_rate/kijun/"

type Source interface {
	Fetch(context.Context, Pair, time.Time) Observation
}

type BOJ struct{ Client *http.Client }

func (b BOJ) Fetch(ctx context.Context, pair Pair, now time.Time) Observation {
	o := Observation{Pair: pair, FetchedAt: now.UTC()}
	if pair == USDJPY {
		o.Source, o.URL = USDSource, usdURL
	} else if pair == GBPJPY {
		// 運営者決定（2026-12-13）: 日銀の別公表でGBP/JPYを取得できるため、
		// 「基準外国為替相場及び裁定外国為替相場」の当月適用GBP値を採用する。
		// 東京スポット仲値とは異なる月次裁定相場。英国向け販売開放は行わない。
		// 取得可能なので210固定の代替扱いは使わず、取得失敗は前月継続＋警告。
		o.Source, o.URL = GBPSource, gbpBase+"kiju"+now.In(tokyo).Format("0601")+".htm"
	} else {
		o.Failure = "unsupported_pair"
		return o
	}
	requestCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, o.URL, nil)
	if err != nil {
		o.Failure = "fetch_failed"
		return o
	}
	client := b.Client
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	// Copy so callers can share their client safely. Never follow a redirect
	// away from the fixed official sources (including HTTPS downgrades).
	c := *client
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || req.URL.Scheme != "https" || (req.URL.Host != "www.boj.or.jp" && req.URL.Host != "www.stat-search.boj.or.jp") {
			return errors.New("unexpected source redirect")
		}
		return nil
	}
	resp, err := c.Do(req)
	if err != nil {
		o.Failure = "fetch_failed"
		return o
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		o.Failure = "http_status"
		return o
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024+1))
	if err != nil || len(data) > 4*1024*1024 {
		o.Failure = "invalid_response"
		return o
	}
	if pair == USDJPY {
		err = parseUSD(string(data), now, &o)
	} else {
		err = parseGBP(string(data), now, &o)
	}
	if err != nil {
		o.Failure = "invalid_publication"
	}
	return o
}

func parseUSD(body string, now time.Time, o *Observation) error {
	// The official CSV is Shift-JIS. Series identifiers, dates, decimal values
	// and missing markers are ASCII, so no lossy Japanese decoding is required.
	r := csv.NewReader(strings.NewReader(body))
	r.FieldsPerRecord = -1
	column := -1
	var latest time.Time
	dataStarted := false
	seen := map[string]bool{}
	for {
		row, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		for i, cell := range row {
			if cell == "FM08'FXERD04" {
				if column != -1 {
					return errors.New("duplicate series")
				}
				column = i
			}
		}
		if len(row) == 0 {
			continue
		}
		date, err := time.ParseInLocation("2006/01/02", row[0], tokyo)
		if err != nil {
			if dataStarted {
				return errors.New("unknown observation date")
			}
			continue
		}
		dataStarted = true
		if column < 1 || len(row) <= column || seen[row[0]] {
			return errors.New("invalid series row")
		}
		seen[row[0]] = true
		if date.After(now.In(tokyo)) {
			return errors.New("future observation")
		}
		value := strings.TrimSpace(row[column])
		if value == "NA" || value == "ND" || value == "" {
			continue
		}
		if latest.IsZero() || date.After(latest) {
			latest, o.Value, o.ReferenceDate = date, value, date.Format("2006-01-02")
		}
	}
	if column < 1 || latest.IsZero() {
		return errors.New("missing series or reference date")
	}
	return nil
}

var japaneseDate = regexp.MustCompile(`([0-9]{4})年([0-9]{1,2})月([0-9]{1,2})日`)
var reiwaMonth = regexp.MustCompile(`令和([0-9]{1,2})年([0-9]{1,2})月中において適用`)

func parseGBP(body string, now time.Time, o *Observation) error {
	root, err := html.Parse(strings.NewReader(body))
	if err != nil {
		return err
	}
	headings, dates, rates := 0, 0, 0
	walk(root, func(n *html.Node) {
		if n.Data != "h1" && n.Data != "p" && n.Data != "tr" {
			return
		}
		text := nodeText(n)
		if n.Data == "h1" && strings.Contains(text, "基準外国為替相場及び裁定外国為替相場") {
			m := reiwaMonth.FindStringSubmatch(text)
			if m != nil {
				var era, month int
				_, _ = fmt.Sscan(m[1], &era)
				_, _ = fmt.Sscan(m[2], &month)
				o.ApplicableMonth = fmt.Sprintf("%04d-%02d", era+2018, month)
				headings++
			}
		}
		if n.Data == "p" && strings.Contains(text, "日本銀行国際局") {
			m := japaneseDate.FindStringSubmatch(text)
			if m != nil {
				var y, month, d int
				_, _ = fmt.Sscan(m[1], &y)
				_, _ = fmt.Sscan(m[2], &month)
				_, _ = fmt.Sscan(m[3], &d)
				o.ReferenceDate = fmt.Sprintf("%04d-%02d-%02d", y, month, d)
				dates++
			}
		}
		if n.Data == "tr" {
			cells := []string{}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				if c.Data == "th" || c.Data == "td" {
					cells = append(cells, strings.TrimSpace(nodeText(c)))
				}
			}
			if len(cells) == 2 && strings.Contains(cells[0], "1スターリング・ポンドにつき本邦通貨") {
				o.Value = strings.TrimSuffix(cells[1], "円")
				rates++
			}
		}
	})
	if headings != 1 || dates != 1 || rates != 1 || o.ApplicableMonth != Month(now) {
		return errors.New("missing or ambiguous GBP publication")
	}
	return nil
}

func walk(n *html.Node, f func(*html.Node)) {
	if n.Type == html.ElementNode {
		f(n)
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		walk(c, f)
	}
}

func nodeText(n *html.Node) string {
	var b strings.Builder
	var visit func(*html.Node)
	visit = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			visit(c)
		}
	}
	visit(n)
	return b.String()
}
