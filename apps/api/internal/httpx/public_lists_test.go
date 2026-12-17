package httpx_test

import (
	"net/url"
	"strings"
	"testing"
)

func TestPublicListHeadersAndSearch(t *testing.T) {
	h := setup(t)
	for _, path := range []string{"competitions?prefecture=00", "major-hosts", "domestic-majors", "prefectures/39", "products", "products/ranking?event=100m"} {
		r := doJSON(t, h, "GET", "/v1/"+path, "", nil)
		if r.Code != 200 || r.Header().Get("Cache-Control") != "public, max-age=60, s-maxage=300, stale-while-revalidate=60" {
			t.Errorf("%s %d %v", path, r.Code, r.Header())
		}
	}
	for _, k := range []string{"q", "keyword", "pagination=cursor&q"} {
		for n, want := range map[int]int{100: 200, 101: 400} {
			r := doJSON(t, h, "GET", "/v1/posts?"+k+"="+url.QueryEscape(strings.Repeat("語", n)), "", nil)
			if r.Code != want {
				t.Errorf("%s %d got %d", k, n, r.Code)
			}
		}
	}
}
