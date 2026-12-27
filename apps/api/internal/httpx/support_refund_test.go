package httpx

import (
	"testing"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/jst"
)

func jstDay(y int, m time.Month, d, h int) time.Time { return time.Date(y, m, d, h, 0, 0, 0, jst.Zone) }

// 未提供分：動画が無制限の1ヶ月プランは日割りに倒れ（通話の回数で按分しない）、未開始は全額、動画の回数がある従来の契約は回数で按分する。
func TestSupportRemaining(t *testing.T) {
	zero := int16(0)
	start, comp := jstDay(2026, 11, 10, 9), jstDay(2026, 11, 19, 0) // 10日間（両端を含む）
	ct := db.CoachingContract{PriceYen: 9000, VideoReviews: &zero, StartsAt: &start, CompetitionDate: &comp, CallCount: 0}
	// 通話0回でも日割りで返る（回数の按分は使わない）。通話があっても同じ。
	ct.CallCount = 2
	if got := supportRemaining(ct, db.SupportUsageRow{CallsCompleted: 2}, time.Now()); got < 0 {
		t.Errorf("remaining %d", got)
	}
	// 始まっていない契約は全額。
	ct.StartsAt = nil
	if got := supportRemaining(ct, db.SupportUsageRow{}, time.Now()); got != 9000 {
		t.Errorf("not started: %d", got)
	}
	// 動画の回数がある従来の契約は、これまでどおり回数で按分する。
	one := int16(1)
	old := db.CoachingContract{PriceYen: 9000, VideoReviews: &one, CallCount: 1}
	if got := supportRemaining(old, db.SupportUsageRow{VideoAnswered: 1}, time.Now()); got != 4500 {
		t.Errorf("old: %d", got)
	}
}
