package httpx_test

import (
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

// 実行プロンプト E：掃除経路のなかった残留データ（コーチのログイン確認コード・動画の検査状態）を
// 日次の storage cleanup で消す。

// residualCleanup は storage cleanup を1回呼び、新しく足した2段が失敗していないことを確かめる。
// Cloudinary 未設定の環境では後段（外部ストレージ）が失敗扱いになりうるので、応答コードではなく段名で見る。
func residualCleanup(t *testing.T, h http.Handler, secret string) *httptest.ResponseRecorder {
	t.Helper()
	rec := cleanupRequest(h, secret)
	var out struct {
		Failed []string `json:"failed_stages"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("cleanup %d %s", rec.Code, rec.Body.String())
	}
	for _, stage := range []string{"coach_email_login_codes", "video_scan_states"} {
		if slices.Contains(out.Failed, stage) {
			t.Fatalf("stage %s failed: %s", stage, rec.Body.String())
		}
	}
	return rec
}

func codeRowExists(t *testing.T, id uuid.UUID) bool {
	t.Helper()
	var n int
	queryRowArgs(t, `SELECT count(*) FROM coach_email_login_codes WHERE id = $1`, []any{id}, &n)
	return n == 1
}

// テスト項目1・2・4：期限切れ・使用済み（役目の切れた確認済み）のコードは消え、有効なコードと
// 確認済みとして扱われている間のセッションは残ってログインできる。再送制限は従来どおり。対象0件でも失敗しない。
func TestResidualCleanupCoachEmailLoginCodes(t *testing.T) {
	h := setupConfig(t, func(c *config.Config) {
		coachEmailOn(c)
		c.StorageCleanupSecret = "cleanup-secret"
	})
	pool := coachEmailPool(t)
	c := newEmailCoach(t, h, "approved")

	// 有効なコード（発行したばかり・未確認）。
	liveSession := "live-" + uuid.NewString()
	liveCode := issueCode(t, h, c, liveSession)

	digest := sha256.Sum256([]byte(uuid.NewString()))
	insert := func(session, expires, verified string) uuid.UUID {
		t.Helper()
		id := uuid.New()
		execSQLArgs(t, `INSERT INTO coach_email_login_codes (id, user_id, session_id, code_digest, expires_at, verified_at, created_at)
			VALUES ($1, $2, $3, $4, now() - $5::interval, CASE WHEN $6 = '' THEN NULL ELSE now() - $6::interval END,
			        now() - $5::interval - interval '10 minutes')`,
			id, c.id, session, digest[:], expires, verified)
		return id
	}
	expiredOld := insert("old-"+uuid.NewString(), "8 days", "")       // 有効期限から8日：消す
	expiredRecent := insert("recent-"+uuid.NewString(), "6 days", "") // 有効期限から6日：残す
	superseded := insert("sup-"+uuid.NewString(), "8 days", "")       // 置き換え済み・8日：消す
	execSQLArgs(t, `UPDATE coach_email_login_codes SET superseded_at = created_at + interval '1 minute' WHERE id = $1`, superseded)
	verifiedOldSession := "vold-" + uuid.NewString()
	verifiedOld := insert(verifiedOldSession, "38 days", "38 days") // 確認から38日（30日＋7日超）：消す
	verifiedEdgeSession := "vedge-" + uuid.NewString()
	verifiedEdge := insert(verifiedEdgeSession, "36 days", "36 days") // 確認から36日：確認は切れているが猶予内で残す
	verifiedLiveSession := "vlive-" + uuid.NewString()
	verifiedLive := insert(verifiedLiveSession, "10 days", "10 days") // 確認から10日：確認済みのセッションとして残す

	residualCleanup(t, h, "cleanup-secret")

	for id, want := range map[uuid.UUID]bool{
		expiredOld: false, superseded: false, verifiedOld: false,
		expiredRecent: true, verifiedEdge: true, verifiedLive: true,
	} {
		if got := codeRowExists(t, id); got != want {
			t.Errorf("row %s exists=%v, want %v", id, got, want)
		}
	}
	// 有効なコードは残っていて、そのまま確認できる。確認後はコーチの API を呼べる。
	if rec := verifyCode(t, h, c.tok(t, liveSession), liveCode); rec.Code != http.StatusNoContent {
		t.Fatalf("live code after cleanup %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodGet, "/v1/coach/me", c.tok(t, liveSession), nil); rec.Code != http.StatusOK {
		t.Fatalf("coach me after verify %d %s", rec.Code, rec.Body.String())
	}
	// 確認から10日のセッションは、掃除のあとも確認済みのまま。
	if rec := doJSON(t, h, http.MethodGet, "/v1/coach/me", c.tok(t, verifiedLiveSession), nil); rec.Code != http.StatusOK {
		t.Fatalf("verified session after cleanup %d %s", rec.Code, rec.Body.String())
	}
	// 30日を過ぎたセッションは、掃除の前後どちらでも確認が要る（挙動は変わらない）。
	for _, s := range []string{verifiedOldSession, verifiedEdgeSession} {
		if rec := doJSON(t, h, http.MethodGet, "/v1/coach/me", c.tok(t, s), nil); rec.Code != http.StatusForbidden || errorCode(rec) != "coach_email_verification_required" {
			t.Fatalf("expired verification %s %d %s", s, rec.Code, rec.Body.String())
		}
	}

	// 冪等：もう一度呼んでも失敗せず、残すべき行は残る。
	residualCleanup(t, h, "cleanup-secret")
	for _, id := range []uuid.UUID{expiredRecent, verifiedEdge, verifiedLive} {
		if !codeRowExists(t, id) {
			t.Errorf("row %s removed by second cleanup", id)
		}
	}

	// テスト項目2：再送制限（直近1時間に5回）は掃除をはさんでも従来どおり効く。
	c2 := newEmailCoach(t, h, "approved")
	session := "s-" + uuid.NewString()
	issueCode(t, h, c2, session)
	for codeRows(t, pool, c2.id) < 5 {
		execSQLArgs(t, `UPDATE coach_email_login_codes SET created_at = created_at - interval '61 seconds' WHERE user_id = $1`, c2.id)
		issueCode(t, h, c2, session)
	}
	execSQLArgs(t, `UPDATE coach_email_login_codes SET created_at = created_at - interval '61 seconds',
		expires_at = expires_at - interval '61 seconds' WHERE user_id = $1`, c2.id)
	residualCleanup(t, h, "cleanup-secret")
	if n := codeRows(t, pool, c2.id); n != 5 {
		t.Fatalf("rows within the last hour removed: %d", n)
	}
	rec := doJSON(t, h, http.MethodPost, "/v1/me/coach-email-code", c2.tok(t, session), nil)
	if rec.Code != http.StatusTooManyRequests || errorCode(rec) != "code_send_limit" {
		t.Fatalf("send limit after cleanup %d %s", rec.Code, rec.Body.String())
	}
	// 60秒以内の再送の制限も効く。
	c3 := newEmailCoach(t, h, "approved")
	s3 := "s3-" + uuid.NewString()
	issueCode(t, h, c3, s3)
	residualCleanup(t, h, "cleanup-secret")
	if rec := doJSON(t, h, http.MethodPost, "/v1/me/coach-email-code", c3.tok(t, s3), nil); rec.Code != http.StatusTooManyRequests || errorCode(rec) != "code_resend_too_soon" {
		t.Fatalf("resend too soon after cleanup %d %s", rec.Code, rec.Body.String())
	}
}

func scanRowExists(t *testing.T, publicID string) bool {
	t.Helper()
	var n int
	queryRowArgs(t, `SELECT count(*) FROM video_scan_states WHERE public_id = $1`, []any{publicID}, &n)
	return n == 1
}

// テスト項目3・4：動画の実体が消えて7日を過ぎた検査状態だけが消え、動画が残っている間の行
// （進行中の pending、配信を止めている infected、clean）は期間にかかわらず消えない。対象0件でも失敗しない。
func TestResidualCleanupVideoScanStates(t *testing.T) {
	_, deleted := retentionCloud(t)
	now := time.Now()
	h := setupConfig(t, func(cfg *config.Config) {
		cfg.Clock = func() time.Time { return now }
		cfg.StorageCleanupSecret = "storage-secret"
	})
	owner := uuid.New()
	execSQLArgs(t, `INSERT INTO profiles (id) VALUES ($1)`, owner)

	// 対象0件でも失敗しない。
	residualCleanup(t, h, "storage-secret")

	state := func(status, updatedAgo string) string {
		t.Helper()
		id := coachingVideoID()
		execSQLArgs(t, `INSERT INTO video_scan_states (public_id, owner_id, status, created_at, updated_at)
			VALUES ($1, $2, $3, now() - $4::interval, now() - $4::interval)`, id, owner, status, updatedAgo)
		return id
	}
	retire := func(id, ago string, queued bool) {
		t.Helper()
		if queued {
			execSQLArgs(t, `INSERT INTO cloudinary_retirements (public_id, retired_at, purge_resource, purge_delivery)
				VALUES ($1, now() - $2::interval, 'video', 'authenticated')`, id, ago)
			return
		}
		execSQLArgs(t, `INSERT INTO cloudinary_retirements (public_id, retired_at) VALUES ($1, now() - $2::interval)`, id, ago)
	}

	pendingLive := state("pending", "60 days")   // 動画が残る進行中：残す
	infectedLive := state("infected", "60 days") // 動画が残る感染：残す（消すと配信可になる）
	cleanLive := state("clean", "60 days")       // 動画が残る clean：残す
	cleanRetiredOld := state("clean", "8 days")  // 回収から8日：消す
	retire(cleanRetiredOld, "8 days", false)
	infectedRetiredOld := state("infected", "8 days") // 回収から8日：消す
	retire(infectedRetiredOld, "8 days", false)
	pendingRetiredOld := state("pending", "8 days") // 実体が消えた pending は進行中ではない：消す
	retire(pendingRetiredOld, "8 days", false)
	cleanRetiredRecent := state("clean", "8 days") // 回収から3日：残す
	retire(cleanRetiredRecent, "3 days", false)

	// 保持期限で削除された動画（video_asset_deletions の deleted）。
	coach, player := uuid.New(), uuid.New()
	execSQLArgs(t, `INSERT INTO profiles (id) VALUES ($1), ($2)`, coach, player)
	review := seedReview(t, player, coach, "returned", "100 days", "", "100 days")
	execSQLArgs(t, `INSERT INTO video_scan_states (public_id, owner_id, status, updated_at) VALUES ($1, $2, 'clean', now())`, review.video, player)
	residualCleanup(t, h, "storage-secret")
	if !slices.Contains(deleted(), review.video) {
		t.Fatalf("retention did not delete the video: %v", deleted())
	}
	// 実体が消えた直後は残る（7日の保持）。
	if !scanRowExists(t, review.video) {
		t.Fatal("scan state removed right after the video was deleted")
	}
	execSQLArgs(t, `UPDATE video_asset_deletions SET completed_at = completed_at - interval '8 days' WHERE asset_id = $1`, review.video)
	execSQLArgs(t, `UPDATE video_scan_states SET updated_at = updated_at - interval '8 days' WHERE public_id = $1`, review.video)
	// 退会の削除待ちに積まれ、まだ消化されていない動画。検査状態の段は削除待ちの消化（queued_media）より前に走るので、
	// この回では残り、消化で実体が消えた次の回に消える。
	queuedOld := state("infected", "8 days")
	retire(queuedOld, "8 days", true)

	residualCleanup(t, h, "storage-secret")
	for id, want := range map[string]bool{
		pendingLive: true, infectedLive: true, cleanLive: true,
		cleanRetiredOld: false, infectedRetiredOld: false, pendingRetiredOld: false,
		cleanRetiredRecent: true, queuedOld: true, review.video: false,
	} {
		if got := scanRowExists(t, id); got != want {
			t.Errorf("scan state %s exists=%v, want %v", id, got, want)
		}
	}
	var queued *string
	queryRowArgs(t, `SELECT purge_resource FROM cloudinary_retirements WHERE public_id = $1`, []any{queuedOld}, &queued)
	if queued != nil {
		t.Fatalf("queued media was not drained: %v", *queued)
	}
	// 冪等：もう一度呼んでも失敗せず、残すべき行は残る。消化済みになった削除待ちの分はここで消える。
	residualCleanup(t, h, "storage-secret")
	if scanRowExists(t, queuedOld) {
		t.Error("scan state of a drained queued video remains")
	}
	for _, id := range []string{pendingLive, infectedLive, cleanLive, cleanRetiredRecent} {
		if !scanRowExists(t, id) {
			t.Errorf("scan state %s removed by second cleanup", id)
		}
	}
}
