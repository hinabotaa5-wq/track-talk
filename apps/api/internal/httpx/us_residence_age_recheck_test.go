package httpx_test

// #2149: 米国への居住変更の年齢確認を登録時と同じ強さにし、保存済みの生年が未成年を示す
// 米国居住者は USD の支払い画面作成と完了のどちらでも止める。

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/internal/jst"
)

func TestResidenceConsentUSUnderageLock(t *testing.T) {
	h := setupConfig(t, func(cfg *config.Config) { cfg.SignupProofSecret = "test-age-secret" })
	id := uuid.New()
	tok := token(t, id)
	versions := documentVersions()
	consent := func(state, dob string) (int, string) {
		rec := doJSON(t, h, "POST", "/v1/me/consents/residence", tok, map[string]any{
			"country": "US", "state": state, "date_of_birth": dob, "language": "en",
			"versions":    map[string]string{"terms": versions["terms"], "privacy": versions["privacy"]},
			"us_versions": usConsentVersionsBody(),
		})
		return rec.Code, rec.Body.String()
	}
	adultCount := func() int {
		return scalar(t, `SELECT count(*) FROM age_assessments WHERE user_id=$1 AND result='adult'`, id)
	}
	usAdult := func() bool {
		var v bool
		queryRowArgs(t, `SELECT COALESCE((SELECT us_adult_assessed FROM profiles WHERE id=$1), false)`, []any{id}, &v)
		return v
	}

	// 未成年判定の直後は、別の生年月日でも24時間は再判定しない。成人判定は記録されない。
	if code, body := consent("CA", time.Now().AddDate(-15, 0, 0).Format("2006-01-02")); code != 422 || !strings.Contains(body, "age_below_threshold") {
		t.Fatalf("underage %d %s", code, body)
	}
	if code, body := consent("CA", "1990-01-01"); code != http.StatusTooManyRequests || !strings.Contains(body, "age_assessment_locked") {
		t.Fatalf("retry within 24h %d %s", code, body)
	}
	if adultCount() != 0 || usAdult() {
		t.Fatal("adult assessment recorded while locked")
	}

	// 24時間を過ぎれば再判定できる（登録と同じ）。
	execSQLArgs(t, `UPDATE age_assessments SET assessed_at=now()-interval '25 hours' WHERE user_id=$1`, id)
	if code, body := consent("CA", "1990-01-01"); code != 200 {
		t.Fatalf("retry after 24h %d %s", code, body)
	}
	if adultCount() != 1 || !usAdult() {
		t.Fatal("adult assessment not recorded after lock expiry")
	}
}

// usdCheckoutForBirthYear は、保存済みの生年 birthYear の米国（state）成人判定済み居住者で USD の申込みを送る。
func usdCheckoutForBirthYear(t *testing.T, state string, birthYear *int) (int, string) {
	t.Helper()
	fakeCoachingCloudinary(t)
	h, _ := setupStripeConfigWithSalesTax(t, func(cfg *config.Config) { cfg.USPurchaseEnabled = true }, syntheticUSRates{})
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	seedUSDCheckoutPrices(t, coach)
	uid, tok := demoRequester(t, h, admin)
	setTestResidence(t, uid, "US", state)
	setTestAdultAssessment(t, uid, state)
	seedUSConsents(t, uid)
	body := addUSConsentBody(reviewBodyFor(t, h, tok))
	body["body_condition"] = "synthetic condition"
	body["method"] = "card"
	attachUSDQuote(t, h, tok, body, coach, "standard", state, false)
	execSQLArgs(t, `UPDATE profiles SET birth_year=$2, birth_month=NULL WHERE id=$1`, uid, birthYear)
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tok, body)
	var res map[string]any
	_ = json.Unmarshal(doJSON(t, h, http.MethodGet, "/v1/me/residence", tok, nil).Body.Bytes(), &res)
	return rec.Code, rec.Body.String() + fmt.Sprintf(" residence_reason=%v", res["purchase_reason"])
}

func TestUSDCheckoutRejectsStoredUnderageBirthYear(t *testing.T) {
	year := time.Now().In(jst.Zone).Year()
	yr := func(age int) *int { v := year - age; return &v }
	for _, tc := range []struct {
		state string
		birth *int
		block bool
	}{
		{"PA", yr(17), true},  // 18歳基準: 今年17歳になる人は未成年
		{"PA", yr(18), false}, // 生年だけでは18歳未満と言えない
		{"AL", yr(18), true},  // 19歳基準
		{"NE", yr(18), true},  // 19歳基準
		{"MS", yr(20), true},  // 21歳基準
		{"MS", yr(21), false},
		{"PA", nil, false}, // 生年なし（米国成人判定済み、#2145）
	} {
		name := tc.state + "-none"
		if tc.birth != nil {
			name = fmt.Sprintf("%s-%d", tc.state, year-*tc.birth)
		}
		t.Run(name, func(t *testing.T) {
			code, body := usdCheckoutForBirthYear(t, tc.state, tc.birth)
			if tc.block {
				if code != http.StatusUnprocessableEntity || !strings.Contains(body, "us_birth_data_underage") ||
					!strings.Contains(body, "residence_reason=us_birth_data_underage") {
					t.Fatalf("want block: %d %s", code, body)
				}
			} else if code != http.StatusCreated || !strings.Contains(body, "residence_reason=us_residence") {
				t.Fatalf("want checkout: %d %s", code, body)
			}
		})
	}
}

// 支払い画面作成後にプロフィールが未成年を示す状態になった注文は、完了で履行されず既存のブロック経路に入る。
func TestUSDFulfillmentBlockedByStoredUnderageBirthYear(t *testing.T) {
	x := newUSDBlockFixture(t)
	execSQLArgs(t, `UPDATE profiles SET birth_year=$2 WHERE id=$1`, x.uid, time.Now().In(jst.Zone).Year()-16)
	x.complete(t, map[string]any{"country": "US", "state": "KY"})
	x.expectRefunded(t, "eligibility_changed", eligibilityBody)
}
