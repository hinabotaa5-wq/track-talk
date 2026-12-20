package httpx

import (
	"errors"
	"testing"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/jst"
)

// 本体 #2090：海外コーチは18歳以上であることが確認できる人だけ。
// 未成年×国内コーチは従来どおり可、13歳未満は理由を取り違えず errUnder13。
func TestRequireCoachAgeEligible(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, jst.Zone)
	year := func(y int32) *int32 { return &y }
	minor := db.Profile{BirthYear: year(2010)}   // 16歳
	adult := db.Profile{BirthYear: year(2000)}   // 26歳
	under13 := db.Profile{BirthYear: year(2015)} // 11歳
	unknown := db.Profile{}                      // 年齢未確認は安全側で未成年扱い

	cases := []struct {
		name    string
		p       db.Profile
		country string
		want    error
	}{
		{"minor_foreign_gb", minor, "GB", errMinorForeignCoach},
		{"minor_foreign_us", minor, "US", errMinorForeignCoach},
		{"minor_domestic", minor, "JP", nil},
		{"adult_foreign", adult, "GB", nil},
		{"adult_domestic", adult, "JP", nil},
		{"under13_foreign", under13, "GB", errUnder13},
		{"under13_domestic", under13, "JP", errUnder13},
		{"unknown_foreign", unknown, "GB", errMinorForeignCoach},
		{"unknown_domestic", unknown, "JP", nil},
	}
	for _, c := range cases {
		err := requireCoachAgeEligible(c.p, c.country, now)
		if c.want == nil && err != nil {
			t.Errorf("%s: err=%v want nil", c.name, err)
		}
		if c.want != nil && !errors.Is(err, c.want) {
			t.Errorf("%s: err=%v want %v", c.name, err, c.want)
		}
	}
}
