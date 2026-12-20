package httpx_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// 米国で成人判定済みの人は、生まれた年なしで初期設定を保存でき、
// 未成年向けの保護者チェックも出ない。
func TestUsAdultAssessedSkipsBirthYear(t *testing.T) {
	h := setup(t)
	id := uuid.New()
	tok := token(t, id)
	readBirthYearMe(t, h, tok)
	execSQLArgs(t, `UPDATE profiles SET us_adult_assessed = true WHERE id = $1`, id)
	if me := readBirthYearMe(t, h, tok); me.BirthYear != nil || !*me.BirthYearKnown {
		t.Fatalf("us adult: %+v", me)
	}
	rec := doJSON(t, h, http.MethodPatch, "/v1/me", tok, map[string]any{"event": "100m"})
	if rec.Code != http.StatusOK {
		t.Fatalf("save without birth_year: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `"purchase_notice_required":true`) {
		t.Fatalf("purchase notice for us adult: %s", rec.Body.String())
	}
	// 生年が未成年を示す矛盾データでは安全側に戻る。
	thisYear := time.Now().In(time.FixedZone("JST", 9*60*60)).Year()
	execSQLArgs(t, `UPDATE profiles SET birth_year = $2 WHERE id = $1`, id, thisYear-15)
	rec = doJSON(t, h, http.MethodGet, "/v1/me", tok, nil)
	if !strings.Contains(rec.Body.String(), `"purchase_notice_required":true`) {
		t.Fatalf("contradictory birth_year must stay minor-side: %s", rec.Body.String())
	}
}

// 居住変更で米国成人判定が済めば生まれた年は不要になり、
// 日本へ戻すと従来どおり生まれた年が必要になる。
func TestUsAdultAssessedResidenceChange(t *testing.T) {
	h := setup(t)
	id := uuid.New()
	tok := token(t, id)
	readBirthYearMe(t, h, tok)
	versions := documentVersions()
	consent := func(country, state, dob string) int {
		rec := doJSON(t, h, http.MethodPost, "/v1/me/consents/residence", tok, map[string]any{
			"country": country, "state": state, "date_of_birth": dob, "language": "en",
			"versions":    map[string]string{"terms": versions["terms"], "privacy": versions["privacy"]},
			"us_versions": usConsentVersionsBody(),
		})
		return rec.Code
	}
	if code := consent("US", "TN", "2000-01-01"); code != http.StatusOK {
		t.Fatalf("us consent: %d", code)
	}
	if me := readBirthYearMe(t, h, tok); !*me.BirthYearKnown {
		t.Fatalf("after us consent: %+v", me)
	}
	if code := consent("JP", "", ""); code != http.StatusOK {
		t.Fatalf("jp consent: %d", code)
	}
	if me := readBirthYearMe(t, h, tok); *me.BirthYearKnown {
		t.Fatalf("after jp consent birth year must be required again: %+v", me)
	}
}
