package httpx_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/internal/db"
)

func TestDomesticMajorCountry(t *testing.T) {
	h := setupConfig(t, func(c *config.Config) {
		c.Clock = func() time.Time { return time.Date(2026, 10, 12, 1, 0, 0, 0, time.UTC) }
	})
	execSQLArgs(t, `INSERT INTO domestic_majors(country,slug,year,name,category,starts_on,ends_on,schedule_label)
 VALUES ('jp','country-test',2026,'日本','open','2026-10-12','2026-10-12',''),
 ('jp','country-test',2027,'来季','open','2027-04-01','2027-04-01',''),
 ('us','us-country-test',2025,'past','open','2025-12-31','2025-12-31',''),
 ('us','us-country-test',2026,'Indoor','open','2026-02-10','2026-02-10',''),
 ('us','us-country-test',2027,'Next','open','2027-12-31','2027-12-31',''),
 ('us','us-country-test',2028,'future','open','2028-01-01','2028-01-01','')`)
	t.Cleanup(func() { execSQLArgs(t, `DELETE FROM domestic_majors WHERE slug IN ('country-test','us-country-test')`) })
	for query, want := range map[string]string{"": "日本", "?country=jp": "日本", "?country=us": "Indoor,Next", "?country=ca": "", "?country=": "", "?country=jp&country=us": ""} {
		w := doJSON(t, h, http.MethodGet, "/v1/domestic-majors"+query, "", nil)
		if want == "" {
			if w.Code != 400 || !strings.Contains(w.Body.String(), `"country"`) {
				t.Fatalf("%s: %d %s", query, w.Code, w.Body)
			}
			continue
		}
		var body struct{ Majors []db.ListDomesticMajorsRow }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &body) != nil {
			t.Fatal(w.Code, w.Body)
		}
		var names []string
		for _, m := range body.Majors {
			if (query == "?country=us" && m.Country != "us") || (query != "?country=us" && m.Country != "jp") {
				t.Fatalf("%s: %+v", query, m)
			}
			if strings.HasSuffix(m.Slug, "country-test") {
				names = append(names, m.Name)
			}
		}
		if strings.Join(names, ",") != want {
			t.Errorf("%s: %v", query, names)
		}
	}
}
