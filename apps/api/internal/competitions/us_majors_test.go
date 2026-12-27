package competitions

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func usFixture(t *testing.T, name string) []byte {
	t.Helper()
	body, err := os.ReadFile("testdata/usatf-" + name + ".html")
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestUSChampionships(t *testing.T) {
	for title, want := range map[string]string{
		"2027 USA Track & Field Indoor Championships presented by Sponsor": "us-usa-indoor",
		"USATF Outdoor Championships":                                      "us-usa-outdoor",
		"USATF Masters Outdoor Championships":                              "us-usatf-masters-outdoor",
		"USATF Masters Indoor Championships":                               "us-usatf-masters-indoor",
		"USATF Marathon Championships":                                     "us-usatf-marathon",
		"USATF Half Marathon Championships":                                "",
		"USATF Masters Marathon Championships":                             "",
		"USA Track & Field Para Outdoor Championships":                     "",
		"USATF U20 Outdoor Championships":                                  "us-usatf-u20",
		"2027 USATF U20 Championships":                                     "us-usatf-u20",
		"USATF National Junior Olympic Track & Field Championships":        "us-usatf-junior-olympic",
		"USATF Junior Olympic Track & Field Championships":                 "us-usatf-junior-olympic",
		"USATF Club Cross Country & National Championships":                "us-usatf-cross-country",
		"USATF Cross Country Championships":                                "us-usatf-cross-country",
	} {
		m, _ := matchMeet(usAffixes.ReplaceAllString(title, ""), usChampionships)
		if m.Slug != want {
			t.Errorf("%s -> %s, want %s", title, m.Slug, want)
		}
	}
}

func TestUSListAndDetails(t *testing.T) {
	rows, last, err := parseUSList(usFixture(t, "list"), 1)
	if err != nil || last || len(rows) != 3 {
		t.Fatal(rows, last, err)
	}
	for _, tc := range []struct{ file, venue, label string }{
		{"indoor", "Indiana State Fairground - Fall Creek Pavilion, Indianapolis, IN", "Feb 19–21, 2027"},
		{"masters-indoor", "Alachua County Sports & Event Center, Gainesville, FL", "Feb 18–21, 2027"},
		{"marathon", "Chicago, IL", "Oct 10, 2027"},
	} {
		m, err := parseUSDetail(usFixture(t, tc.file), rows[0])
		if err != nil || m.Venue != tc.venue || m.ScheduleLabel != tc.label || m.Year != 2027 {
			t.Fatal(m, err)
		}
	}
	if _, err := parseUSDetail([]byte("<html></html>"), rows[0]); err == nil {
		t.Fatal("accepted missing date")
	}
}

func TestUSStaticEditions(t *testing.T) {
	seen := map[string]bool{}
	for _, e := range usEditions {
		m, err := e.major()
		if err != nil || seen[e.slug+strconv.Itoa(e.year)] || !strings.HasPrefix(m.Slug, "us-") || m.EndsOn.Before(m.StartsOn) || !strings.HasPrefix(m.SiteURL, "https://") || m.Name == "" || m.Venue == "" {
			t.Fatal(e, err)
		}
		switch m.Category {
		case DomesticOpen, DomesticYouth, DomesticStudent, DomesticDistance:
		default:
			t.Fatal(m)
		}
		seen[e.slug+strconv.Itoa(e.year)] = true
	}
}

func TestUSFetchPages(t *testing.T) {
	list := string(usFixture(t, "list"))
	get := func(_ context.Context, site string) ([]byte, error) {
		switch site {
		case usatfURL:
			return []byte(list), nil
		case usatfURL + "?page=2":
			return []byte(strings.ReplaceAll(list, "2027", "2026")), nil
		case usatfURL + "?page=3":
			return []byte(`<ul class="event-list"></ul>`), nil
		}
		if strings.Contains(site, "masters") {
			return nil, errors.New("detail unavailable")
		}
		if !strings.Contains(site, "/events/20") {
			t.Fatal(site)
		}
		body := string(usFixture(t, "indoor"))
		if strings.Contains(site, "2026") {
			body = strings.ReplaceAll(body, "2027", "2026")
		}
		return []byte(body), nil
	}
	rows, err := fetchUSMajors(t.Context(), time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC), get)
	if err != nil || len(rows) != 17 || rows[13].Year != 2027 || rows[15].Year != 2026 {
		t.Fatal(len(rows), err)
	}
}

func TestUSFetchStaticFallback(t *testing.T) {
	for _, body := range []string{"", `<ul class="event-list"></ul>`, "<html>maintenance</html>"} {
		for year, count := range map[int]int{2025: 0, 2026: 13, 2027: 13, 2028: 0} {
			rows, err := fetchUSMajors(t.Context(), time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC), func(context.Context, string) ([]byte, error) {
				if body == "" {
					return nil, errors.New("offline")
				}
				return []byte(body), nil
			})
			if err == nil || len(rows) != count {
				t.Fatal(year, len(rows), err)
			}
		}
	}
}

func TestUSLastPageAndRepeatedEditions(t *testing.T) {
	list := string(usFixture(t, "list"))
	duplicate := strings.ReplaceAll(list, "/events/2027/", "/events/2027/alternate-")
	page := strings.TrimSuffix(strings.TrimSpace(list), "</ul>") + strings.TrimPrefix(duplicate, `<ul class="event-list">`) + `<span class="simple-pagination-text">Page 1 of 1</span>`
	calls := 0
	rows, err := fetchUSMajors(t.Context(), time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), func(_ context.Context, site string) ([]byte, error) {
		if site == usatfURL {
			return []byte(page), nil
		}
		if strings.Contains(site, "?page") || strings.Contains(site, "half-marathon") {
			t.Fatal(site)
		}
		calls++
		return usFixture(t, "indoor"), nil
	})
	if err != nil || calls != 6 || len(rows) != 16 {
		t.Fatal(calls, len(rows), err)
	}
}

func TestDueUSMajors(t *testing.T) {
	a := usEdition{slug: "a", year: 2027, start: "03-12", end: "03-13"}
	b := a
	b.slug = "b"
	next := b
	next.year++
	for _, day := range []int{12, 13} {
		got, err := dueUSMajors(time.Date(2027, 11, day, 0, 0, 0, 0, time.UTC), []usEdition{next, a, b})
		if err != nil || len(got) != day-12 || len(got) > 0 && got[0].Slug != "a" {
			t.Fatalf("day %d: %v %v", day, got, err)
		}
	}
}
