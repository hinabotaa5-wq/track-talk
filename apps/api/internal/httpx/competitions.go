package httpx

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/jst"
)

func tokyoToday() time.Time {
	now := time.Now().In(jst.Zone)
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
}

func (s *Server) listMajorHosts(w http.ResponseWriter, r *http.Request) {
	rows, err := s.q.ListUpcomingMajorHosts(r.Context(), tokyoToday())
	if err != nil {
		MapDBError(w, err)
		return
	}
	if rows == nil {
		rows = []db.ListUpcomingMajorHostsRow{}
	}
	w.Header().Set("Cache-Control", publicListCache)
	JSON(w, http.StatusOK, map[string]any{"hosts": rows})
}

func (s *Server) listDomesticMajors(w http.ResponseWriter, r *http.Request) {
	country := "jp"
	if values, ok := r.URL.Query()["country"]; ok {
		if len(values) != 1 || (values[0] != "jp" && values[0] != "us") {
			JSON(w, http.StatusBadRequest, errorBody{Error: errDetail{Code: "validation_error", Message: "入力内容を確認してください", Fields: map[string]string{"country": "国を選んでください"}}})
			return
		}
		country = values[0]
	}
	now := s.now()
	start, end := seasonRange(currentSeasonYear(now))
	if country == "us" {
		start = time.Date(now.In(jst.Zone).Year(), 1, 1, 0, 0, 0, 0, time.UTC)
		end = start.AddDate(2, 0, 0)
	}
	rows, err := s.q.ListDomesticMajors(r.Context(), db.ListDomesticMajorsParams{
		Country:     country,
		SeasonStart: start,
		SeasonEnd:   end,
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	if rows == nil {
		rows = []db.ListDomesticMajorsRow{}
	}
	w.Header().Set("Cache-Control", publicListCache)
	JSON(w, http.StatusOK, map[string]any{"majors": rows})
}

// listCompetitions は国際大会（00）だけを返す。県別（01〜47）の取り込み・表示は
// #549 で廃止したため、県の指定は受け付けない。
func (s *Server) listCompetitions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	fields := map[string]string{}
	prefecture, ok := parsePrefectureCode(q.Get("prefecture"))
	if !ok || prefecture != "00" {
		fields["prefecture"] = "地域を選んでください"
	}
	// month がなければシーズン全体を返す。メインタブの、月ごとに分けた一覧に使う。
	month := 0
	if raw := q.Get("month"); raw != "" {
		month, ok = parseMonth(raw)
		if !ok {
			fields["month"] = "月を選んでください"
		}
	}
	if len(fields) > 0 {
		FieldError(w, fields)
		return
	}

	season := currentSeasonYear(time.Now())
	start, end := seasonRange(season)
	if month != 0 {
		start, end = seasonMonthRange(season, month)
	}
	rows, err := s.q.ListCompetitions(r.Context(), db.ListCompetitionsParams{
		Prefecture: prefecture,
		MonthStart: start,
		MonthEnd:   end,
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	if rows == nil {
		rows = []db.Competition{}
	}
	w.Header().Set("Cache-Control", publicListCache)
	JSON(w, http.StatusOK, map[string]any{
		"competitions": rows,
		"season_year":  season,
		"month":        month,
	})
}

func parsePrefectureCode(raw string) (string, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n < 0 || n > 47 {
		return "", false
	}
	return fmt.Sprintf("%02d", n), true
}

func parseMonth(raw string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n < 1 || n > 12 {
		return 0, false
	}
	return n, true
}

// currentSeasonYear は、now を含む陸上のシーズン。
// シーズンは4月に始まり、次の年の3月まで続く。
func currentSeasonYear(now time.Time) int {
	t := now.In(jst.Zone)
	if t.Month() >= time.April {
		return t.Year()
	}
	return t.Year() - 1
}

// seasonRange は、4月から3月までの陸上のシーズン全体の日付の範囲 [start, end) を返す。
func seasonRange(seasonYear int) (start, end time.Time) {
	start = time.Date(seasonYear, time.April, 1, 0, 0, 0, 0, time.UTC)
	return start, start.AddDate(1, 0, 0)
}

// seasonMonthRange は、陸上のシーズンの中の1か月の日付の範囲 [start, end) を返す。
// 1月から3月は次の年になる。
func seasonMonthRange(seasonYear, month int) (start, end time.Time) {
	year := seasonYear
	if month < 4 {
		year++
	}
	start = time.Date(year, time.Month(month), 1, 0, 0, 0, 0, time.UTC)
	end = start.AddDate(0, 1, 0)
	return start, end
}
