package httpx_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/config"
)

// 穴調査 4-6：支払期日を過ぎた未送金の報酬を、見回りが集計して返す（国内は確定月の翌々月15日、海外は確定から30日）。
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
	// 海外：確定から31日は過ぎている、20日はまだ。
	execSQLArgs(t, `UPDATE coach_earnings SET confirmed_at=$2 WHERE id=$1`, settlementEarning(t, us, 3000), now.AddDate(0, 0, -31))
	execSQLArgs(t, `UPDATE coach_earnings SET confirmed_at=$2 WHERE id=$1`, settlementEarning(t, us, 500), now.AddDate(0, 0, -20))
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
