package httpx_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

// 本体 #1883: 保持管理API（選択・同意・ダウンロード・文章書き出し・今すぐ削除）は廃止され、
// どの経路も404になる。規約・プライバシーへの同意を拒否した利用者は退会だけを利用でき、
// 保持管理は拒否時の例外からも外れる。
func TestVideoRetentionManagementRoutesRemovedAndRefusalGate(t *testing.T) {
	retentionCloud(t)
	h := setup(t)
	coach, player := uuid.New(), uuid.New()
	tc, tu := token(t, coach), token(t, player)
	execSQLArgs(t, "INSERT INTO profiles (id) VALUES ($1)", coach)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tu, nil); rec.Code != http.StatusOK {
		t.Fatalf("profile %d: %s", rec.Code, rec.Body)
	}
	review := seedReview(t, player, coach, "returned", "8 days", "", "8 days")
	base := "/v1/me/video-retention/review/" + review.id
	for _, route := range []struct{ method, path, tok string }{
		{http.MethodGet, "/v1/me/video-retention", tu},
		{http.MethodGet, base, tu},
		{http.MethodPut, base + "/selection", tu},
		{http.MethodDelete, base + "/videos", tu},
		{http.MethodGet, base + "/videos/video", tu},
		{http.MethodGet, base + "/response.txt", tu},
		{http.MethodGet, "/v1/coach/me/video-retention-consent", tc},
		{http.MethodPut, "/v1/coach/me/video-retention-consent", tc},
	} {
		rec := doJSON(t, h, route.method, route.path, route.tok, map[string]any{"days": 180, "consent": true})
		if rec.Code != http.StatusNotFound {
			t.Errorf("削除済み経路 %s %s = %d: %s", route.method, route.path, rec.Code, rec.Body)
		}
	}

	// 同意を拒否すると、保持管理も含めて通常機能は403で止まり、案内は退会だけになる。
	if rec := doJSON(t, h, http.MethodPost, "/v1/me/consents/documents/refuse", tu, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("refuse %d: %s", rec.Code, rec.Body)
	}
	const refusalMessage = "退会を利用できます。ほかの機能には規約とプライバシーポリシーへの同意が必要です"
	for _, path := range []string{"/v1/me/video-retention", base, "/v1/me/coaching/requests"} {
		rec := doJSON(t, h, http.MethodGet, path, tu, nil)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), refusalMessage) {
			t.Errorf("拒否時の %s = %d: %s", path, rec.Code, rec.Body)
		}
	}
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tu, nil); rec.Code != http.StatusOK {
		t.Fatalf("拒否時でも自分の情報は読めるはず: %d %s", rec.Code, rec.Body)
	}

	// 退会だけは拒否後も実行できる。
	leaver := token(t, uuid.New())
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", leaver, nil); rec.Code != http.StatusOK {
		t.Fatalf("leaver profile %d: %s", rec.Code, rec.Body)
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/me/consents/documents/refuse", leaver, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("leaver refuse %d: %s", rec.Code, rec.Body)
	}
	if rec := doJSON(t, h, http.MethodDelete, "/v1/me", leaver, map[string]string{"confirm": "退会する"}); rec.Code != http.StatusOK {
		t.Fatalf("拒否後の退会 %d: %s", rec.Code, rec.Body)
	}
}

// 既存の延長済み期限は廃止後も縮めない。期限が来れば削除ジョブが消し、
// 保全ホールド中は消さず、解除後は7日の猶予を置いてから消す。削除の証跡と再生停止も残る。
func TestVideoRetentionExtendedDeadlinePreservedAndPurgeHold(t *testing.T) {
	_, deleted := retentionCloud(t)
	now := time.Now()
	h := setupConfig(t, func(cfg *config.Config) {
		cfg.Clock = func() time.Time { return now }
		cfg.StorageCleanupSecret = "storage-secret"
	})
	admin := adminToken(t, h)
	coach, player := uuid.New(), uuid.New()
	tu := token(t, player)
	execSQLArgs(t, "INSERT INTO profiles (id) VALUES ($1)", coach)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tu, nil); rec.Code != http.StatusOK {
		t.Fatalf("profile %d: %s", rec.Code, rec.Body)
	}
	review := seedReview(t, player, coach, "returned", "100 days", "", "100 days")
	// 廃止前に延長されていた行。返却から100日たっていても、保存済みの期限が正本。
	execSQLArgs(t, `UPDATE review_requests SET retention_policy = 'extended',
retention_anchor_at = returned_at + interval '168 hours',
video_retention_until = now() + interval '10 days',
coach_material_retention_until = now() + interval '10 days',
retention_selection_deadline = NULL WHERE id = $1`, review.id)
	deadlines := func() (time.Time, time.Time) {
		t.Helper()
		var playerUntil, coachUntil time.Time
		queryRowArgs(t, "SELECT video_retention_until, coach_material_retention_until FROM review_requests WHERE id = $1",
			[]any{review.id}, &playerUntil, &coachUntil)
		return playerUntil, coachUntil
	}
	playerUntil, coachUntil := deadlines()
	if rec := cleanupRequest(h, "storage-secret"); rec.Code != http.StatusOK {
		t.Fatalf("cleanup %d: %s", rec.Code, rec.Body)
	}
	if gotPlayer, gotCoach := deadlines(); !gotPlayer.Equal(playerUntil) || !gotCoach.Equal(coachUntil) {
		t.Fatalf("延長済み期限が変わった: player %s -> %s, coach %s -> %s", playerUntil, gotPlayer, coachUntil, gotCoach)
	}
	if len(deleted()) != 0 {
		t.Fatalf("期限前に消えた: %v", deleted())
	}

	// 期限を過ぎても保全ホールド中は消さない。
	setHold := func(hold bool) {
		t.Helper()
		rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/retention-hold", admin,
			map[string]any{"target": "review", "id": review.id, "hold": hold})
		if rec.Code != http.StatusOK {
			t.Fatalf("hold %d: %s", rec.Code, rec.Body)
		}
	}
	setHold(true)
	execSQLArgs(t, `UPDATE review_requests SET video_retention_until = now() - interval '1 hour',
coach_material_retention_until = now() - interval '1 hour' WHERE id = $1`, review.id)
	if rec := cleanupRequest(h, "storage-secret"); rec.Code != http.StatusOK || len(deleted()) != 0 {
		t.Fatalf("ホールド中に消えた: %d %s deleted=%v", rec.Code, rec.Body, deleted())
	}

	// 解除直後は7日の猶予があるのでまだ消えず、猶予を過ぎると両方の動画が消える。
	setHold(false)
	if rec := cleanupRequest(h, "storage-secret"); rec.Code != http.StatusOK || len(deleted()) != 0 {
		t.Fatalf("解除後の猶予中に消えた: %d %s deleted=%v", rec.Code, rec.Body, deleted())
	}
	now = now.Add(8 * 24 * time.Hour)
	if rec := cleanupRequest(h, "storage-secret"); rec.Code != http.StatusOK {
		t.Fatalf("cleanup after grace %d: %s", rec.Code, rec.Body)
	}
	for _, want := range []string{review.video, review.demo} {
		if !slices.Contains(deleted(), want) {
			t.Errorf("期限後に消えていない: %s (deleted=%v)", want, deleted())
		}
	}
	var evidence int
	queryRowArgs(t, "SELECT count(*) FROM video_deletion_evidence WHERE root_id = $1 AND outcome = 'deleted'", []any{review.id}, &evidence)
	if evidence != 2 {
		t.Fatalf("削除の証跡: %d", evidence)
	}
	// 再生は止まり、回答の文章は残る。
	body := doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+review.id, tu, nil).Body.String()
	if !strings.Contains(body, `"videos_purged":true`) || !strings.Contains(body, `"video_url":null`) ||
		!strings.Contains(body, `"demo_video_url":null`) || !strings.Contains(body, "よいところ") {
		t.Fatalf("削除後の依頼表示: %s", body)
	}
}

// 期限の通知は依頼ページへリンクし、廃止した選択案内（legacy）は新たに積まれず、
// 送信待ちだった分も送られない。7日前・1日前の通知と表示言語は従来どおり。
func TestVideoRetentionNoticeLinkAndLegacyNotSent(t *testing.T) {
	retentionCloud(t)
	now := time.Now()
	h := setupConfig(t, func(cfg *config.Config) {
		cfg.Clock = func() time.Time { return now }
		cfg.StorageCleanupSecret = "storage-secret"
	})
	coach, player := uuid.New(), uuid.New()
	execSQLArgs(t, "INSERT INTO profiles (id, locale) VALUES ($1, 'en'), ($2, 'ja')", player, coach)
	// 新規の既定は返却+30日。23日前に返却された依頼は7日後が期限になる。
	review := seedReview(t, player, coach, "returned", "23 days", "", "23 days")
	// 選択案内が送信待ちのまま残っていた旧行。
	legacy := seedReview(t, player, coach, "returned", "8 days", "", "8 days")
	execSQLArgs(t, `UPDATE review_requests SET retention_policy = 'legacy',
retention_anchor_at = returned_at + interval '168 hours',
video_retention_until = now() + interval '60 days',
coach_material_retention_until = now() + interval '60 days',
retention_selection_deadline = now() + interval '30 days' WHERE id = $1`, legacy.id)
	execSQLArgs(t, `INSERT INTO retention_notices
(root_type, root_id, review_id, stage, due_at, channel, recipient_role, recipient_id, material)
VALUES ('review', $1, $1, 'legacy', now() + interval '30 days', 'in_app', 'player', $2, 'both')`, legacy.id, player)

	noticeJob := func() {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/internal/storage/retention-notices", nil)
		r.Header.Set("X-Storage-Cleanup-Secret", "storage-secret")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusNoContent {
			t.Fatalf("notification job %d: %s", w.Code, w.Body)
		}
	}
	noticeJob()
	noticeJob()

	var notices int
	var title, url string
	queryRowArgs(t, `SELECT count(*), COALESCE(max(n.title), ''), COALESCE(max(n.url), '') FROM retention_notices p
LEFT JOIN notifications n ON n.id = p.id AND n.recipient_id = $2
WHERE p.root_id = $1 AND p.stage = 'seven_days'`, []any{review.id, player}, &notices, &title, &url)
	if notices != 6 || title != "Your video retention deadline" || url != "/coaching/requests/"+review.id {
		t.Fatalf("seven-day notices %d %q %q", notices, title, url)
	}
	// 選択案内は送られず取り消され、新たにも積まれない。保持管理へのリンクも出ない。
	var legacyState string
	var legacyCount, retentionLinks int
	queryRowArgs(t, `SELECT
 (SELECT state FROM retention_notices WHERE root_id = $1 AND stage = 'legacy'),
 (SELECT count(*) FROM retention_notices WHERE root_id = $1 AND stage = 'legacy'),
 (SELECT count(*) FROM notifications WHERE url LIKE '%video-retention%')`,
		[]any{legacy.id}, &legacyState, &legacyCount, &retentionLinks)
	if legacyState != "cancelled" || legacyCount != 1 || retentionLinks != 0 {
		t.Fatalf("legacy notice state=%q count=%d retentionLinks=%d", legacyState, legacyCount, retentionLinks)
	}

	now = now.Add(6 * 24 * time.Hour)
	noticeJob()
	noticeJob()
	queryRowArgs(t, "SELECT count(*) FROM retention_notices WHERE root_id = $1 AND stage = 'one_day'", []any{review.id}, &notices)
	if notices != 6 {
		t.Fatalf("one-day notices %d", notices)
	}
}
