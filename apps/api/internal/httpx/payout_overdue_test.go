package httpx_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/config"
)

// 穴調査 4-6：支払期日を過ぎた未送金の報酬を、見回りが集計して返す（国内は確定月の翌々月15日、海外は確定月の翌月15日と確定から30日の早い方）。
func TestSecurityCheckReportsOverduePayouts(t *testing.T) {
	now := time.Date(2027, 3, 16, 3, 0, 0, 0, time.UTC) // 日本時間 3/16 12:00
	h := setupConfig(t, func(c *config.Config) {
		c.SecurityCheckSecret = "overdue-check"
		c.Clock = func() time.Time { return now }
	})
	execSQLArgs(t, `DELETE FROM coach_earnings`)
	jp, _ := settlementCoach(t, h, "approved", "JP")
	us, _ := settlementCoach(t, h, "approved", "US")
	testCoach, _ := settlementCoach(t, h, "approved", "JP")
	execSQLArgs(t, `UPDATE coach_profiles SET is_test=true WHERE profile_id=$1`, testCoach)
	// 国内：1月確定は 3/15 が期日→過ぎている。2月確定は 4/15 が期日→まだ。
	execSQLArgs(t, `UPDATE coach_earnings SET confirmed_at=$2 WHERE id=$1`, settlementEarning(t, jp, 1000), time.Date(2027, 1, 20, 0, 0, 0, 0, time.UTC))
	execSQLArgs(t, `UPDATE coach_earnings SET confirmed_at=$2 WHERE id=$1`, settlementEarning(t, jp, 700), time.Date(2027, 2, 10, 0, 0, 0, 0, time.UTC))
	// 海外：確定から31日は過ぎている、15日（3/1 確定、期日 3/31）はまだ。
	execSQLArgs(t, `UPDATE coach_earnings SET confirmed_at=$2 WHERE id=$1`, settlementEarning(t, us, 3000), now.AddDate(0, 0, -31))
	execSQLArgs(t, `UPDATE coach_earnings SET confirmed_at=$2 WHERE id=$1`, settlementEarning(t, us, 500), now.AddDate(0, 0, -15))
	// テスト用コーチは数えない。
	execSQLArgs(t, `UPDATE coach_earnings SET confirmed_at=$2 WHERE id=$1`, settlementEarning(t, testCoach, 9999), time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))

	req := httptest.NewRequest(http.MethodPost, "/internal/security/check", nil)
	req.Header.Set("X-Security-Check-Secret", "overdue-check")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out struct {
		Overdue []struct {
			Domestic  bool  `json:"domestic"`
			Coaches   int64 `json:"coaches"`
			Earnings  int64 `json:"earnings"`
			AmountYen int64 `json:"amount_yen"`
		} `json:"overdue_payouts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("check %d %s %v", rec.Code, rec.Body.String(), err)
	}
	if len(out.Overdue) != 2 {
		t.Fatalf("overdue groups %+v", out.Overdue)
	}
	for _, g := range out.Overdue {
		if g.Domestic && (g.Earnings != 1 || g.AmountYen != 1000 || g.Coaches != 1) {
			t.Fatalf("domestic %+v", g)
		}
		if !g.Domestic && (g.Earnings != 1 || g.AmountYen != 3000 || g.Coaches != 1) {
			t.Fatalf("overseas %+v", g)
		}
	}
}

// overdueGroups は見回りを呼び、期限超過の集計を返す。
func overdueGroups(t *testing.T, h http.Handler) []overdueGroup {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/internal/security/check", nil)
	req.Header.Set("X-Security-Check-Secret", "overdue-check")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out struct {
		Overdue []overdueGroup `json:"overdue_payouts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("check %d %s %v", rec.Code, rec.Body.String(), err)
	}
	return out.Overdue
}

type overdueGroup struct {
	Domestic  bool  `json:"domestic"`
	Withdrawn bool  `json:"withdrawn"`
	Coaches   int64 `json:"coaches"`
	Earnings  int64 `json:"earnings"`
	AmountYen int64 `json:"amount_yen"`
}

// #2486：海外の期日は「確定月の翌月15日」と「確定から30日目」の早い方。16日以降に確定した分は、
// 30日たつ前でも翌月16日 0:00（日本時間）から期限超過として数える。国内の期日は変わらない。
func TestOverduePayoutsOverseasNextMonth15(t *testing.T) {
	now := time.Date(2027, 3, 15, 14, 59, 0, 0, time.UTC) // 日本時間 3/15 23:59（翌月15日の当日）
	h := setupConfig(t, func(c *config.Config) {
		c.SecurityCheckSecret = "overdue-check"
		c.Clock = func() time.Time { return now }
	})
	execSQLArgs(t, `DELETE FROM coach_earnings`)
	jp, _ := settlementCoach(t, h, "approved", "JP")
	us, _ := settlementCoach(t, h, "approved", "US")
	// 海外：2/20 12:00（日本時間）確定。30日目は 3/22、翌月15日は 3/15 → 期日 3/15。
	execSQLArgs(t, `UPDATE coach_earnings SET confirmed_at=$2 WHERE id=$1`, settlementEarning(t, us, 800), time.Date(2027, 2, 20, 3, 0, 0, 0, time.UTC))
	// 海外：2/10 確定。30日目（3/12）が翌月15日より早い → 30日で超過（従来どおり）。
	execSQLArgs(t, `UPDATE coach_earnings SET confirmed_at=$2 WHERE id=$1`, settlementEarning(t, us, 300), time.Date(2027, 2, 10, 3, 0, 0, 0, time.UTC))
	// 国内：1/20 確定は 3/15 が期日。当日はまだ超過ではない（従来どおり）。
	execSQLArgs(t, `UPDATE coach_earnings SET confirmed_at=$2 WHERE id=$1`, settlementEarning(t, jp, 1000), time.Date(2027, 1, 20, 3, 0, 0, 0, time.UTC))

	// 期日の当日：2/20 確定分はまだ数えない。2/10 確定分（30日経過）だけ。
	groups := overdueGroups(t, h)
	if len(groups) != 1 || groups[0].Domestic || groups[0].Earnings != 1 || groups[0].AmountYen != 300 {
		t.Fatalf("on the 15th: %+v", groups)
	}

	// 期日の翌日（3/16 0:00 日本時間）：2/20 確定分も超過（30日目の 3/22 を待たない）。国内 1/20 確定分も翌々月16日で超過。
	now = time.Date(2027, 3, 15, 15, 0, 0, 0, time.UTC)
	groups = overdueGroups(t, h)
	if len(groups) != 2 {
		t.Fatalf("on the 16th: %+v", groups)
	}
	for _, g := range groups {
		if g.Domestic && (g.Earnings != 1 || g.AmountYen != 1000) {
			t.Fatalf("domestic on the 16th: %+v", g)
		}
		if !g.Domestic && (g.Earnings != 2 || g.AmountYen != 1100 || g.Coaches != 1) {
			t.Fatalf("overseas on the 16th: %+v", g)
		}
	}
}
