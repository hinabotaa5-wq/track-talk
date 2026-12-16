package competitions

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/jst"
)

func TestBuildInternationalMeetsUsesDiamondLeagueSiteAndKeepsSeries(t *testing.T) {
	timetable := "/competitions/diamond-league/xiamen/timetable"
	calendar := "/competitions/world-athletics-relays/gaborone-2026/timetable"
	from := time.Date(2026, time.April, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2028, time.March, 31, 0, 0, 0, 0, time.UTC)
	meets, err := BuildInternationalMeets([]waEvent{
		{
			ID: 1, Name: "Wanda Diamond League", RankingCategory: "GW",
			CompetitionGroup: "Wanda Diamond League Meeting",
			StartDate:        "2026-05-16", EndDate: "2026-05-16",
			Venue: "China Textile City Sports Centre, Shaoxing/Keqiao (CHN)",
		},
		{
			ID: 2, Name: "Wanda Diamond League Xiamen", RankingCategory: "GW",
			CompetitionGroup: "Wanda Diamond League Meeting",
			StartDate:        "2026-05-23", EndDate: "2026-05-23",
			Venue:  "Egret Stadium, Xiamen (CHN)",
			WasURL: &timetable,
		},
		{
			ID: 3, Name: "World Athletics Relays", RankingCategory: "F",
			CompetitionGroup: "World Athletics Relays, World Athletics Series",
			StartDate:        "2026-05-02", EndDate: "2026-05-03",
			Venue:  "National Stadium, Gaborone (BOT)",
			WasURL: &calendar,
		},
		{
			ID: 4, Name: "Bank of America Chicago Marathon", RankingCategory: "GW",
			CompetitionGroup: "World Athletics Label Road Races – Platinum",
			StartDate:        "2026-10-11", Venue: "Chicago, IL (USA)",
		},
		{
			ID: 7, Name: "Prefontaine Classic", RankingCategory: "GW",
			CompetitionGroup: "Wanda Diamond League Meeting",
			StartDate:        "2026-07-03", Venue: "Hayward Field, Eugene, OR (USA)",
		},
		{
			ID: 8, Name: "Weltklasse Zürich", RankingCategory: "GW",
			CompetitionGroup: "Wanda Diamond League Meeting",
			StartDate:        "2026-08-26", Venue: "Letzigrund, Zürich (SUI)",
		},
		{
			ID: 5, Name: "National Championships Window", RankingCategory: "F",
			CompetitionGroup: "National Championships Window",
			StartDate:        "2026-06-01", Venue: "Various",
		},
		{
			ID: 6, Name: "Local Meeting", RankingCategory: "F",
			StartDate: "2026-06-02", Venue: "Somewhere",
		},
	}, []diamondMeeting{
		{
			StartsOn: time.Date(2026, time.May, 16, 0, 0, 0, 0, time.UTC),
			Location: "Shanghai/Keqiao (CHN)",
			URL:      "https://shanghai.diamondleague.com/",
		},
		{
			StartsOn: time.Date(2026, time.September, 4, 0, 0, 0, 0, time.UTC),
			EndsOn:   ptr(time.Date(2026, time.September, 5, 0, 0, 0, 0, time.UTC)),
			Location: "Brussels (BEL)",
			URL:      "https://brussels.diamondleague.com/",
		},
		{
			StartsOn: time.Date(2026, time.July, 4, 0, 0, 0, 0, time.UTC),
			Location: "Eugene (USA)",
			URL:      "https://eugene.diamondleague.com/",
		},
		{
			StartsOn: time.Date(2026, time.August, 27, 0, 0, 0, 0, time.UTC),
			Location: "Zurich (SUI)",
			URL:      "https://zurich.diamondleague.com/",
		},
	}, from, to)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]Meet{}
	for _, meet := range meets {
		byName[meet.Name] = meet
	}
	if len(byName) != 7 {
		t.Fatalf("len %d %+v", len(meets), meets)
	}
	shanghai := byName["ダイヤモンドリーグ・上海/柯橋"]
	if shanghai.OrganizerURL != "https://shanghai.diamondleague.com/" || shanghai.LinkLabel != "公式サイト" || shanghai.SourceURL != diamondLeagueCalendar || shanghai.Prefecture != "00" || shanghai.SeasonYear != 2026 {
		t.Fatalf("shanghai %+v", shanghai)
	}
	if shanghai.Location != "紹興/柯橋（中国）" {
		t.Fatalf("venue %+v", shanghai)
	}
	xiamen := byName["ダイヤモンドリーグ・アモイ"]
	if xiamen.OrganizerURL != "https://worldathletics.org"+timetable || xiamen.LinkLabel != "大会ページ" || xiamen.Location != "アモイ（中国）" {
		t.Fatalf("xiamen keeps the world athletics page when the diamond league card is missing: %+v", xiamen)
	}
	relays := byName["世界リレー"]
	if relays.EndsOn == nil || relays.EndsOn.Day() != 3 || relays.OrganizerURL != "https://worldathletics.org"+calendar || relays.Location != "ハボローネ（ボツワナ）" {
		t.Fatalf("relays %+v", relays)
	}
	if _, ok := byName["National Championships Window"]; ok {
		t.Fatal("national window should be dropped")
	}
	if _, ok := byName["Local Meeting"]; ok {
		t.Fatal("domestic meeting should be dropped")
	}
	brussels := byName["ダイヤモンドリーグ・ブリュッセル"]
	if brussels.EndsOn == nil || brussels.EndsOn.Day() != 5 || brussels.OrganizerURL != "https://brussels.diamondleague.com/" || brussels.Location != "ブリュッセル（ベルギー）" {
		t.Fatalf("brussels %+v", brussels)
	}
	chicago := byName["シカゴマラソン"]
	if chicago.LinkLabel != "世界陸連のカレンダー" || chicago.OrganizerURL != worldAthleticsCalendar || chicago.StartsOn.Month() != time.October || chicago.Location != "シカゴ（アメリカ）" {
		t.Fatalf("chicago %+v", chicago)
	}
	eugene := byName["プレフォンテーンクラシック"]
	if eugene.OrganizerURL != "https://eugene.diamondleague.com/" || eugene.StartsOn.Format("2006-01-02") != "2026-07-03" || eugene.EndsOn == nil || eugene.EndsOn.Format("2006-01-02") != "2026-07-04" || eugene.Location != "ユージーン（アメリカ）" {
		t.Fatalf("eugene %+v", eugene)
	}
	zurich := byName["ヴェルトクラッセ・チューリッヒ"]
	if zurich.OrganizerURL != "https://zurich.diamondleague.com/" || zurich.StartsOn.Format("2006-01-02") != "2026-08-26" || zurich.EndsOn == nil || zurich.EndsOn.Day() != 27 || zurich.Location != "チューリッヒ（スイス）" {
		t.Fatalf("zurich %+v", zurich)
	}
	if _, ok := byName["ダイヤモンドリーグ・ユージーン"]; ok {
		t.Fatal("eugene should be merged")
	}
}

func TestParseDiamondLeagueReadsMeetingCards(t *testing.T) {
	body := `<!doctype html><html><head><title>Calendar 2026 - Wanda Diamond League</title></head><body>
<a href="https://shanghai.diamondleague.com/" class="text-sm">Shanghai/Keqiao</a>
<a href="https://shanghai.diamondleague.com/" class="group flex gap-4 border">
  <span>16</span><span>May</span><span>16 May</span><span>Shanghai/Keqiao (CHN)</span>
</a>
<a href="http://rome.diamondleague.com/" class="group flex gap-4">
  <span>04 June</span><span>Rome (ITA)</span>
</a>
<a href="https://brussels.diamondleague.com/" class="group flex gap-4">
  <span>04-05 September</span><span>Brussels (BEL)</span>
</a>
</body></html>`
	meetings, err := parseDiamondLeague([]byte(body), diamondLeagueCalendar)
	if err != nil {
		t.Fatal(err)
	}
	if len(meetings) != 3 {
		t.Fatalf("len %d %+v", len(meetings), meetings)
	}
	if meetings[0].URL != "https://shanghai.diamondleague.com/" || meetings[0].StartsOn.Format("2006-01-02") != "2026-05-16" || meetings[0].EndsOn != nil {
		t.Fatalf("shanghai %+v", meetings[0])
	}
	if meetings[1].URL != "http://rome.diamondleague.com/" || meetings[1].StartsOn.Format("2006-01-02") != "2026-06-04" {
		t.Fatalf("rome %+v", meetings[1])
	}
	if meetings[2].EndsOn == nil || meetings[2].EndsOn.Format("2006-01-02") != "2026-09-05" {
		t.Fatalf("brussels %+v", meetings[2])
	}
}

// 公式サイトのリンクは画面にそのまま出すので、http(s) 以外(javascript: など)は取り込まない。
func TestParseDiamondLeagueSkipsNonHTTPLinks(t *testing.T) {
	body := `<!doctype html><html><head><title>Calendar 2026 - Wanda Diamond League</title></head><body>
<a href="javascript:alert(1)" class="group flex gap-4 border">
  <span>16</span><span>May</span><span>16 May</span><span>Shanghai/Keqiao (CHN)</span>
</a>
<a href="https://rome.diamondleague.com/" class="group flex gap-4">
  <span>04 June</span><span>Rome (ITA)</span>
</a>
</body></html>`
	meetings, err := parseDiamondLeague([]byte(body), diamondLeagueCalendar)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range meetings {
		if !strings.HasPrefix(m.URL, "http") {
			t.Fatalf("took a non-http link %+v", m)
		}
	}
}

const waFixture = `{"Id":"123","Name":"World Race","ISOStartDate":"2026-06-10","ISOEndDate":"2026-06-11","Venue":{"DisplayName":"Rome (ITA)"},"RankingCategory":{"Id":5,"Label":"GW"},"CompetitionGroups":[{"Id":42,"Name":"Race"},{"Id":3806,"Name":"World Athletics Series"}],"Url":"/en/competitions/race"}`

func TestWorldAthleticsCalendar(t *testing.T) {
	now := time.Date(2026, 12, 15, 18, 0, 0, 0, time.UTC)
	from, to, _ := InternationalWindow(now)
	calls := map[string]int{}
	got, err := fetchWorldAthletics(t.Context(), now, from, to, func(_ context.Context, raw string) ([]byte, error) {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		q := u.Query()
		if !strings.HasPrefix(raw, waAPI+"?") || q.Get("toggle") != "all" || q.Get("today") != "2026-12-16" || q.Get("from") != "2026-04-01" || q.Get("to") != "2028-03-31" || q.Get("top") != "50" {
			t.Fatal(raw)
		}
		group, rank, skip := q.Get("competitionGroupId"), q.Get("rankingCategoryId"), q.Get("skip")
		calls[group+"/"+rank+"/"+skip]++
		switch {
		case group == "3806":
			return []byte(`{"count":1,"documents":[` + waFixture + `]}`), nil
		case rank == "5":
			var docs []string
			first, last := 123, 173
			if skip == "50" {
				first, last = 173, 177
			}
			for id := first; id < last; id++ {
				docs = append(docs, strings.Replace(waFixture, "123", fmt.Sprint(id), 1))
			}
			return []byte(`{"count":54,"documents":[` + strings.Join(docs, ",") + `]}`), nil
		default:
			return []byte(`{"count":0,"documents":[]}`), nil
		}
	})
	if err != nil || len(got) != 54 {
		t.Fatalf("count=%d err=%v", len(got), err)
	}
	for _, key := range []string{"3806//0", "5//0", "/4/0", "/5/0", "/5/50", "/11/0"} {
		if calls[key] != 1 {
			t.Fatal(calls)
		}
	}
	meets, err := BuildInternationalMeets(got[:1], nil, from, to)
	if err != nil || len(meets) != 1 || meets[0].NameEn != "World Race" || meets[0].LocationEn != "Rome (ITA)" || meets[0].OrganizerURL != "https://www.worldathletics.org/en/competitions/race" || meets[0].EndsOn == nil {
		t.Fatalf("%+v %v", meets, err)
	}
}

func TestWorldAthleticsRejectsIncompleteCalendar(t *testing.T) {
	now := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	from, to, _ := InternationalWindow(now)
	valid := `{"count":1,"documents":[` + waFixture + `]}`
	for name, body := range map[string]string{
		"maintenance": "<html>Work in progress</html>",
		"no count":    `{"documents":[]}`,
		"missing":     `{"count":0,"documents":null}`,
		"empty":       `{"count":0,"documents":[]}`,
		"limit":       `{"count":301,"documents":[]}`,
		"partial":     strings.Replace(valid, `"count":1`, `"count":2`, 1),
		"date":        strings.Replace(valid, "2026-06-10", "2025-06-10", 1),
		"group":       strings.Replace(valid, "3806", "3810", 1),
		"venue":       strings.Replace(valid, "Rome (ITA)", "", 1),
		"duplicate":   `{"count":2,"documents":[` + waFixture + "," + waFixture + `]}`,
	} {
		t.Run(name, func(t *testing.T) {
			get := func(context.Context, string) ([]byte, error) { return []byte(body), nil }
			var got []waEvent
			var err error
			if name == "empty" {
				got, err = fetchWorldAthletics(t.Context(), now, from, to, get)
			} else {
				got, err = fetchWorldAthleticsFilter(t.Context(), now, from, to, url.Values{"competitionGroupId": {"3806"}}, get)
			}
			if err == nil || got != nil {
				t.Fatalf("%+v %v", got, err)
			}
		})
	}
	if _, _, err := parseWorldAthletics([]byte(valid), from, to, url.Values{"rankingCategoryId": {"4"}}); err == nil {
		t.Fatal("wrong rank accepted")
	}
}

func TestInternationalWindowCoversThisSeasonAndTheNext(t *testing.T) {
	october := time.Date(2026, time.October, 12, 5, 0, 0, 0, jst.Zone)
	from, to, seasons := InternationalWindow(october)
	if SeasonYear(october) != 2026 || seasons[0] != 2026 || seasons[1] != 2027 {
		t.Fatalf("season %+v %d", seasons, SeasonYear(october))
	}
	if from.Format("2006-01-02") != "2026-04-01" || to.Format("2006-01-02") != "2028-03-31" {
		t.Fatalf("window %s %s", from, to)
	}
	january := time.Date(2027, time.January, 2, 0, 0, 0, 0, time.UTC)
	if SeasonYear(january) != 2026 {
		t.Fatalf("january season %d", SeasonYear(january))
	}
}

func ptr(day time.Time) *time.Time { return &day }

func TestGetBodyRetriesOnTooManyRequests(t *testing.T) {
	retryBaseWait = time.Millisecond
	t.Cleanup(func() { retryBaseWait = 2 * time.Second })
	calls := 0
	var agent string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		agent = r.Header.Get("User-Agent")
		if calls < 3 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()
	body, err := getBody(context.Background(), server.URL)
	if err != nil || string(body) != "ok" || calls != 3 {
		t.Fatalf("body=%q err=%v calls=%d", body, err, calls)
	}
	if !strings.Contains(agent, "https://") {
		t.Fatalf("User-Agent に連絡先がありません: %q", agent)
	}
}

func TestGetBodyGivesUpAfterMaxAttempts(t *testing.T) {
	retryBaseWait = time.Millisecond
	t.Cleanup(func() { retryBaseWait = 2 * time.Second })
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()
	if _, err := getBody(context.Background(), server.URL); err == nil || calls != maxGetAttempts {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
}

func TestGetBodyDoesNotRetryNotFound(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()
	if _, err := getBody(context.Background(), server.URL); err == nil || calls != 1 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
}

func TestWorldAthleticsSecondPageFailure(t *testing.T) {
	now := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	from, to, _ := InternationalWindow(now)
	var docs []string
	for i := 1; i <= waPageSize; i++ {
		docs = append(docs, strings.Replace(waFixture, "123", fmt.Sprint(i), 1))
	}
	first := []byte(`{"count":51,"documents":[` + strings.Join(docs, ",") + `]}`)
	for name, second := range map[string]string{
		"error":         "",
		"missing":       `{"count":51,"documents":[]}`,
		"duplicate":     `{"count":51,"documents":[` + docs[0] + `]}`,
		"changed count": `{"count":52,"documents":[` + waFixture + `]}`,
	} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			got, err := fetchWorldAthleticsFilter(t.Context(), now, from, to, url.Values{"rankingCategoryId": {"5"}}, func(context.Context, string) ([]byte, error) {
				calls++
				if calls == 1 {
					return first, nil
				}
				if second == "" {
					return nil, context.DeadlineExceeded
				}
				return []byte(second), nil
			})
			if calls != 2 || got != nil || err == nil {
				t.Fatalf("calls=%d events=%d err=%v", calls, len(got), err)
			}
		})
	}
}
