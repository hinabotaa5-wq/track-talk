package httpx

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// 本体 #2385：通報のアプリ内通知は現行の集約仕様を保つ。通常の通報は15分集約され、
// 保護者からの通報と未成年が絡む通報（urgent）は集約窓の中でも即時に届く。
func TestReportInAppNoticeAggregationKeepsUrgentImmediate(t *testing.T) {
	s, _, _ := mailOnceTestServer(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	s.cfg.Clock = func() time.Time { return now }
	admin := uuid.New()
	if _, err := s.pool.Exec(ctx, `INSERT INTO profiles (id, is_admin) VALUES ($1, true)`, admin); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = s.pool.Exec(context.Background(), `UPDATE profiles SET is_admin = false WHERE id = $1`, admin) })
	// 数えるたびに既読にし、次の通知が新しい行として入るようにする（同じ見出し・行き先の未読は最新化されるため）。
	take := func() []string {
		t.Helper()
		rows, err := s.pool.Query(ctx, `UPDATE notifications SET read_at = now()
			WHERE recipient_id = $1 AND read_at IS NULL AND title = '通報がありました' AND url = '/admin' AND coaching_role IS NULL
			RETURNING body`, admin)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var b string
			if err := rows.Scan(&b); err != nil {
				t.Fatal(err)
			}
			out = append(out, b)
		}
		return out
	}

	s.notifyReportOperator(ctx, uuid.New(), "post", "spam", false, false, now)
	if got := take(); len(got) != 1 || !strings.Contains(got[0], "対象：投稿") || !strings.Contains(got[0], "理由：spam") {
		t.Fatalf("first report bells = %q", got)
	}
	// 窓内の通常の通報は集約される。
	s.notifyReportOperator(ctx, uuid.New(), "comment", "spam", false, false, now)
	if got := take(); len(got) != 0 {
		t.Fatalf("held report bells = %q", got)
	}
	// 保護者からの通報は窓内でも即時。
	s.notifyReportOperator(ctx, uuid.New(), "coaching_message", "harassment", true, true, now)
	if got := take(); len(got) != 1 || !strings.Contains(got[0], "保護者からの通報") {
		t.Fatalf("guardian report bells = %q", got)
	}
	// 未成年が絡む通報（urgent）も窓内で即時。
	s.notifyReportOperator(ctx, uuid.New(), "coaching_consultation", "other", false, true, now)
	if got := take(); len(got) != 1 || !strings.Contains(got[0], "対象：追加相談") {
		t.Fatalf("minor report bells = %q", got)
	}
	// 窓明けの tick で、保留の1件を件数だけの集約通知で届ける。
	now = now.Add(16 * time.Minute)
	if sent := s.flushAggregatedOperatorNotices(ctx); sent != 1 {
		t.Fatalf("flushed = %d, want 1", sent)
	}
	if got := take(); len(got) != 1 || !strings.Contains(got[0], "通報が他に1件あります") {
		t.Fatalf("summary bells = %q", got)
	}
}
