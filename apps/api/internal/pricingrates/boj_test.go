package pricingrates

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestBOJParsesOfficialColumnsAndPublication(t *testing.T) {
	var usd, gbp Observation
	if err := parseUSD(fixture(t, "usd.csv"), testNow, &usd); err != nil {
		t.Fatal(err)
	}
	if usd.Value != "161.22" || usd.ReferenceDate != "2026-12-09" {
		t.Fatal(usd)
	}
	if err := parseGBP(fixture(t, "gbp.html"), testNow, &gbp); err != nil {
		t.Fatal(err)
	}
	if gbp.Value != "210" || gbp.ReferenceDate != "2026-11-20" || gbp.ApplicableMonth != "2026-12" {
		t.Fatal(gbp)
	}
	// Reordered columns must follow the identity, never the central-rate column.
	var reordered Observation
	if err := parseUSD("x,FM08'FXERD05,FM08'FXERD04\n2026/12/11,999,161.5\n", testNow, &reordered); err != nil || reordered.Value != "161.5" {
		t.Fatal(reordered, err)
	}
}

func TestBOJRejectsUnknownOrAmbiguousPublication(t *testing.T) {
	for _, body := range []string{
		"x,FM08'FXERD05\n2026/12/11,161\n",
		"x,FM08'FXERD04\nunknown,161\n",
		"x,FM08'FXERD04\n2026/12/11,161\nunknown,168\n",
		"x,FM08'FXERD04\n2026/12/11,NA\n",
		"x,FM08'FXERD04\n2026/12/14,161\n",
		"x,FM08'FXERD04\n2026/12/11\n",
		"x,FM08'FXERD04\n2026/12/11,161\n2026/12/11,162\n",
		"x,FM08'FXERD04,FM08'FXERD04\n2026/12/11,161,162\n",
		"\"unterminated",
	} {
		var o Observation
		if err := parseUSD(body, testNow, &o); err == nil {
			t.Fatalf("accepted %q", body)
		}
	}
	base := fixture(t, "gbp.html")
	for name, body := range map[string]string{
		"month":     strings.ReplaceAll(base, "令和8年12月", "令和8年11月"),
		"date":      strings.ReplaceAll(base, "2026年11月20日", "日付不明"),
		"unit":      strings.ReplaceAll(base, "1スターリング・ポンド", "100スターリング・ポンド"),
		"duplicate": strings.ReplaceAll(base, "</table>", "<tr><th>1スターリング・ポンドにつき本邦通貨</th><td>220円</td></tr></table>"),
	} {
		t.Run(name, func(t *testing.T) {
			var o Observation
			if err := parseGBP(body, testNow, &o); err == nil {
				t.Fatal("accepted unknown publication")
			}
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestBOJHTTPAndFailures(t *testing.T) {
	usd, gbp := fixture(t, "usd.csv"), fixture(t, "gbp.html")
	for _, pair := range []Pair{USDJPY, GBPJPY} {
		b := BOJ{Client: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if _, ok := r.Context().Deadline(); !ok {
				t.Error("no bounded request deadline")
			}
			body := usd
			if pair == USDJPY && r.URL.String() != usdURL {
				t.Error(r.URL)
			}
			if pair == GBPJPY {
				body = gbp
				if r.URL.String() != gbpBase+"kiju2612.htm" {
					t.Error(r.URL)
				}
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
		})}}
		o := b.Fetch(context.Background(), pair, testNow)
		if o.Failure != "" || o.FetchedAt != testNow.UTC() || o.Pair != pair || o.URL == "" || o.Source == "" {
			t.Fatal(o)
		}
		if d := Decide(Initial().USDJPY, o, testNow); pair == USDJPY && d.Warning != "" {
			t.Fatal(d)
		}
	}
	for name, transport := range map[string]roundTripFunc{
		"network": func(*http.Request) (*http.Response, error) { return nil, errors.New("private network detail") },
		"status": func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader(""))}, nil
		},
		"invalid": func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("no publication"))}, nil
		},
		"oversize": func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(strings.Repeat("x", 4*1024*1024+1)))}, nil
		},
		"redirect": func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 302, Header: http.Header{"Location": []string{"https://example.com/"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := BOJ{Client: &http.Client{Transport: transport, Timeout: time.Second}}
			o := b.Fetch(context.Background(), USDJPY, testNow)
			if o.Failure == "" || strings.Contains(o.Failure, "private") {
				t.Fatal(o)
			}
			if d := Decide(Initial().USDJPY, o, testNow); d.Warning == "" || d.Accepted {
				t.Fatal(d)
			}
		})
	}
}
