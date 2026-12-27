package competitions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/jst"
	"golang.org/x/net/html"
)

func usTitle(pattern string) *regexp.Regexp {
	return regexp.MustCompile("(?i)^(?:USA Track (?:&|and) Field|USATF) " + pattern + " Championships$")
}

var skipDivisions = regexp.MustCompile("(?i)U20|Junior Olympic|Masters|Para")
var usChampionships = []DomesticMeet{
	{Slug: "us-usa-indoor", Category: DomesticOpen, Title: usTitle("Indoor"), Skip: skipDivisions},
	{Slug: "us-usa-outdoor", Category: DomesticOpen, Title: usTitle("Outdoor"), Skip: skipDivisions},
	{Slug: "us-usatf-u20", Category: DomesticYouth, Title: usTitle("U20(?: Outdoor)?")},
	{Slug: "us-usatf-junior-olympic", Category: DomesticYouth, Title: usTitle("(?:National )?Junior Olympic Track (?:&|and) Field")},
	{Slug: "us-usatf-masters-indoor", Category: DomesticOpen, Title: usTitle("Masters Indoor")},
	{Slug: "us-usatf-masters-outdoor", Category: DomesticOpen, Title: usTitle("Masters Outdoor")},
	{Slug: "us-usatf-cross-country", Category: DomesticDistance, Title: usTitle("(?:Cross Country|Club Cross Country (?:&|and) National)")},
	{Slug: "us-usatf-marathon", Category: DomesticDistance, Title: usTitle("Marathon"), Skip: skipDivisions},
}
var usAffixes = regexp.MustCompile("(?i)^20[0-9]{2} +| +(?:[-–,] +)?presented by .*$")

type usEdition struct {
	slug, name, category    string
	year                    int
	start, end, venue, site string
}

// 年1回、各 site の主催者発表を確認して翌年分を追記する。未発表なら日付を推測せず、
// Web の US_MEETS で日程未定として残す。新規大会はそちらにも追加する。
var usEditions = []usEdition{
	{slug: "us-ncaa-indoor", name: "NCAA Division I Indoor Track and Field Championships", category: DomesticStudent, year: 2027, start: "03-12", end: "03-13", venue: "Randal Tyson Center, Fayetteville, AR", site: "https://www.ncaa.org/championship/division-i/indoor-track-and-field/"},
	{slug: "us-ncaa-outdoor", name: "NCAA Division I Outdoor Track and Field Championships", category: DomesticStudent, year: 2027, start: "06-09", end: "06-12", venue: "Hayward Field, Eugene, OR", site: "https://www.ncaa.org/championship/division-i/outdoor-track-and-field/"},
	{slug: "us-ncaa-cross-country", name: "NCAA Division I Cross Country Championships", category: DomesticStudent, year: 2027, start: "11-20", end: "11-20", venue: "Stillwater, OK", site: "https://www.ncaa.org/championship/division-i/cross-country/"},
	{slug: "us-penn-relays", name: "Penn Relays", category: DomesticStudent, year: 2027, start: "04-22", end: "04-24", venue: "Franklin Field, Philadelphia, PA", site: "https://pennrelays.com/"},
	{slug: "us-drake-relays", name: "Drake Relays", category: DomesticStudent, year: 2027, start: "04-21", end: "04-24", venue: "Drake Stadium, Des Moines, IA", site: "https://godrakebulldogs.com/"},
	{slug: "us-texas-relays", name: "Clyde Littlefield Texas Relays", category: DomesticStudent, year: 2027, start: "03-31", end: "04-03", venue: "Mike A. Myers Stadium, Austin, TX", site: "https://texaslonghorns.com/"},
	{slug: "us-millrose-games", name: "Millrose Games", category: DomesticOpen, year: 2027, start: "02-13", end: "02-13", venue: "Nike Track & Field Center at The Armory, New York, NY", site: "https://www.millrosegames.org/"},
	{slug: "us-prefontaine-classic", name: "Prefontaine Classic", category: DomesticOpen, year: 2027, start: "07-02", end: "07-03", venue: "Hayward Field, Eugene, OR", site: "https://www.preclassic.com/"},
	{slug: "us-boston-marathon", name: "Boston Marathon", category: DomesticDistance, year: 2027, start: "04-19", end: "04-19", venue: "Boston, MA", site: "https://www.baa.org/"},
	{slug: "us-chicago-marathon", name: "Chicago Marathon", category: DomesticDistance, year: 2027, start: "10-10", end: "10-10", venue: "Chicago, IL", site: "https://www.chicagomarathon.com/"},
	{slug: "us-nyc-marathon", name: "New York City Marathon", category: DomesticDistance, year: 2027, start: "11-07", end: "11-07", venue: "New York, NY", site: "https://www.nyrr.org/"},
	{slug: "us-nike-outdoor-nationals", name: "Nike Outdoor Nationals", category: DomesticYouth, year: 2027, start: "06-17", end: "06-21", venue: "Hayward Field, Eugene, OR", site: "https://www.nsaf.org/"},
	{slug: "us-new-balance-nationals-indoor", name: "New Balance Nationals Indoor", category: DomesticYouth, year: 2027, start: "03-11", end: "03-14", venue: "The TRACK at New Balance, Boston, MA", site: "https://nbnationalsin.com/"},
}

func usMajor(slug, name, category, venue, site string, start, end time.Time) DomesticMajor {
	label := start.Format("Jan 2")
	if !start.Equal(end) {
		layout := "2"
		if start.Month() != end.Month() {
			layout = "Jan 2"
		}
		label += "–" + end.Format(layout)
	}
	return DomesticMajor{Slug: slug, Name: name, Year: start.Year(), Category: category, Venue: venue, SiteURL: site, StartsOn: start, EndsOn: end, ScheduleLabel: label + end.Format(", 2006")}
}

func (e usEdition) major() (DomesticMajor, error) {
	parse := func(md string) (time.Time, error) { return time.Parse(time.DateOnly, fmt.Sprintf("%d-%s", e.year, md)) }
	start, err := parse(e.start)
	if err != nil {
		return DomesticMajor{}, err
	}
	end, err := parse(e.end)
	if err != nil || end.Before(start) {
		return DomesticMajor{}, fmt.Errorf("invalid end date: %s", e.slug)
	}
	return usMajor(e.slug, e.name, e.category, e.venue, e.site, start, end), nil
}

const usatfURL = "https://www.usatf.org/events"

type usEntry struct{ slug, name, category, site string }

func parseUSList(body []byte, page int) ([]usEntry, bool, error) {
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return nil, false, err
	}
	list := findElement(doc, func(n *html.Node) bool { return hasClass(n, "event-list") })
	if list == nil {
		return nil, false, errors.New("USATF: event list missing")
	}
	var entries []usEntry
	cards := 0
	for card := firstElement(list, "div"); card != nil; card = nextElement(card, list, "div") {
		if !hasClass(card, "event-card-snippet") {
			continue
		}
		cards++
		h := firstElement(card, "h3")
		if h == nil {
			continue
		}
		name := strings.TrimSpace(usAffixes.ReplaceAllString(joinedText(h), ""))
		meet, ok := matchMeet(name, usChampionships)
		if !ok {
			continue
		}
		link := findElement(card, func(n *html.Node) bool {
			if n.Data != "a" {
				return false
			}
			u, err := url.Parse(attr(n, "href"))
			return err == nil && u.User == nil && (u.Scheme == "" || u.Scheme == "https") && (u.Host == "" || u.Host == "usatf.org" || u.Host == "www.usatf.org") && strings.HasPrefix(u.Path, "/events/")
		})
		if link == nil {
			log.Printf("USATF: missing link for %s", name)
			continue
		}
		u, _ := url.Parse(attr(link, "href"))
		entries = append(entries, usEntry{meet.Slug, name, meet.Category, "https://www.usatf.org" + u.EscapedPath()})
	}
	if cards == 0 {
		return nil, true, nil
	}
	// 範囲外のページ番号を送ると先頭に戻るため、最終ページでも止める。
	pager := findElement(doc, func(n *html.Node) bool { return hasClass(n, "simple-pagination-text") })
	if pager != nil {
		var current, total int
		if _, err := fmt.Sscanf(joinedText(pager), "Page %d of %d", &current, &total); err != nil || current != page || total < page {
			return nil, false, errors.New("USATF: invalid pagination")
		}
		return entries, current == total, nil
	}
	return entries, false, nil
}

func parseUSDetail(body []byte, e usEntry) (DomesticMajor, error) {
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return DomesticMajor{}, err
	}
	calendar := findElement(doc, func(n *html.Node) bool { return hasClass(n, "atcb") })
	var dates struct{ StartDate, EndDate string }
	if calendar == nil || json.Unmarshal([]byte(joinedText(calendar)), &dates) != nil {
		return DomesticMajor{}, errors.New("USATF: calendar missing")
	}
	start, err := time.Parse("01-02-2006", dates.StartDate)
	if err != nil {
		return DomesticMajor{}, err
	}
	end, err := time.Parse("01-02-2006", dates.EndDate)
	if err != nil || end.Before(start) {
		return DomesticMajor{}, errors.New("USATF: invalid dates")
	}
	pin := findElement(doc, func(n *html.Node) bool {
		return n.Data == "a" && strings.HasPrefix(attr(n, "href"), "https://maps.google.com/")
	})
	if pin == nil {
		return DomesticMajor{}, errors.New("USATF: location missing")
	}
	var parts []string
	for n := pin.Parent.FirstChild; n != nil; n = n.NextSibling {
		if n.Data != "span" {
			continue
		}
		for _, s := range strings.Split(joinedText(n), ",") {
			if s = strings.TrimSpace(s); s != "" {
				parts = append(parts, s)
			}
		}
	}
	if len(parts) < 2 {
		return DomesticMajor{}, errors.New("USATF: incomplete location")
	}
	return usMajor(e.slug, e.name, e.category, strings.Join(parts, ", "), e.site, start, end), nil
}

func FetchUSMajors(ctx context.Context, now time.Time) ([]DomesticMajor, error) {
	return fetchUSMajors(ctx, now, getBody)
}

func fetchUSMajors(ctx context.Context, now time.Time, get func(context.Context, string) ([]byte, error)) ([]DomesticMajor, error) {
	year := now.In(jst.Zone).Year()
	var majors []DomesticMajor
	for _, e := range usEditions {
		if e.year < year || e.year > year+1 {
			continue
		}
		m, err := e.major()
		if err != nil {
			return nil, err
		}
		majors = append(majors, m)
	}
	const limit = 20
	seenURL := map[string]bool{}
	seen := map[string]bool{}
	for page := 1; page <= limit; page++ {
		site := usatfURL
		if page > 1 {
			site += fmt.Sprintf("?page=%d", page)
		}
		body, err := get(ctx, site)
		if err != nil {
			return majors, err
		}
		entries, last, err := parseUSList(body, page)
		if err != nil {
			return majors, err
		}
		for _, e := range entries {
			if seenURL[e.site] {
				continue
			}
			seenURL[e.site] = true
			detail, err := get(ctx, e.site)
			if err != nil {
				log.Printf("USATF %s: %v", e.site, err)
				continue
			}
			m, err := parseUSDetail(detail, e)
			if err != nil {
				log.Printf("USATF %s: %v", e.site, err)
				continue
			}
			key := fmt.Sprintf("%s:%d", m.Slug, m.Year)
			if !seen[key] {
				majors = append(majors, m)
				seen[key] = true
			}
		}
		if last {
			if len(seen) == 0 {
				return majors, errors.New("USATF: no usable championships")
			}
			return majors, nil
		}
	}
	return majors, errors.New("USATF: pagination limit exceeded")
}

// DueUSMajors は各大会の最新回から8か月後に主催者発表の確認を促す。
func DueUSMajors(now time.Time) ([]DomesticMajor, error) {
	return dueUSMajors(now, usEditions)
}

func dueUSMajors(now time.Time, editions []usEdition) ([]DomesticMajor, error) {
	latest := map[string]DomesticMajor{}
	for _, e := range editions {
		m, err := e.major()
		if err != nil {
			return nil, err
		}
		if m.EndsOn.After(latest[m.Slug].EndsOn) {
			latest[m.Slug] = m
		}
	}
	var due []DomesticMajor
	for _, m := range latest {
		if !now.Before(m.EndsOn.AddDate(0, 8, 0)) {
			due = append(due, m)
		}
	}
	return due, nil
}
