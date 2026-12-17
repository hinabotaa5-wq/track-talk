package httpx

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/jst"
)

// 13歳未満ブロックと生年月上書きによる成人化防止（本体 #1959）。
func TestAgeGateBoundaries(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, jst.Zone)
	// 生年: 今年−12は確実に13歳未満で拒否、今年−13（13歳になる年）は受理。
	for _, c := range []struct {
		year string
		ok   bool
	}{
		{"2014", false}, // 差12
		{"2013", true},  // 差13
		{"2009", true},  // 差17
		{"2008", true},  // 差18
		{"2026", false},
	} {
		_, msg := parseBirthYear(json.RawMessage(c.year), now)
		if (msg == "") != c.ok {
			t.Errorf("parseBirthYear(%s) msg=%q, want ok=%v", c.year, msg, c.ok)
		}
	}
	// 生年月: 13年前の月は受理、その翌月は拒否。
	if _, msg := parseBirthMonth("2013-12", now); msg != "" {
		t.Errorf("2013-12 should be accepted: %q", msg)
	}
	if _, msg := parseBirthMonth("2014-01", now); msg == "" {
		t.Error("2014-01 (under 13) should be rejected")
	}
}

func TestAgeGateContradictoryBirthDataStaysMinor(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, jst.Zone)
	year := func(y int32) *int32 { return &y }
	month := func(y int, m time.Month) *time.Time {
		v := time.Date(y, m, 1, 0, 0, 0, 0, time.UTC)
		return &v
	}
	cases := []struct {
		name    string
		p       db.Profile
		minor   bool
		under16 bool
		under13 bool
	}{
		// 未成年生年＋成人birth_month（上書きで成人化した矛盾データ）は未成年側。
		{"minor_year_adult_month", db.Profile{BirthYear: year(2011), BirthMonth: month(1990, 1)}, true, true, false},
		// 成人生年＋未成年birth_monthも未成年側。
		{"adult_year_minor_month", db.Profile{BirthYear: year(1990), BirthMonth: month(2011, 1)}, true, true, false},
		// 一致する18歳（月精度で成人）は成人。
		{"consistent_adult_18", db.Profile{BirthYear: year(2008), BirthMonth: month(2008, 1)}, false, false, false},
		// 一致する17歳は未成年。
		{"consistent_minor_17", db.Profile{BirthYear: year(2009), BirthMonth: month(2009, 6)}, true, false, false},
		// 確実に13歳未満の既存データ。
		{"under13_year", db.Profile{BirthYear: year(2015)}, true, true, true},
		{"under13_month", db.Profile{BirthMonth: month(2015, 6)}, true, true, true},
		{"adult", db.Profile{BirthYear: year(1990), BirthMonth: month(1990, 1)}, false, false, false},
	}
	for _, c := range cases {
		if got := purchaseNoticeRequired(c.p, now); got != c.minor {
			t.Errorf("%s purchaseNoticeRequired=%v want %v", c.name, got, c.minor)
		}
		if got := minorUnder16Required(c.p, now); got != c.under16 {
			t.Errorf("%s minorUnder16Required=%v want %v", c.name, got, c.under16)
		}
		if got := under13Certain(c.p, now); got != c.under13 {
			t.Errorf("%s under13Certain=%v want %v", c.name, got, c.under13)
		}
	}
	// 既存の13歳未満は金額によらず購入を遮断し、13歳以上の未成年は上限内なら通る。
	under13 := db.Profile{BirthYear: year(2015)}
	if err := requireMinorPurchaseAmount(under13, 500, now); err == nil {
		t.Error("under-13 purchase must be blocked")
	}
	minor := db.Profile{BirthYear: year(2011)}
	if err := requireMinorPurchaseAmount(minor, 10000, now); err != nil {
		t.Errorf("minor within limit must pass: %v", err)
	}
	if err := requireMinorPurchaseAmount(minor, 10001, now); err == nil {
		t.Error("minor over limit must be blocked")
	}
	// 保護者同意判定でも13歳未満は遮断される（DB照会前に返る）。
	s := &Server{}
	if err := s.guardianConsentEligibility(t.Context(), nil, under13); err == nil {
		t.Error("under-13 guardian eligibility must be blocked")
	}
}
