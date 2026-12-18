package httpx_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

// 定期ジョブの段隔離（本体 #1979）。毒行・毒段を DB のトリガーで作り、後続の段・後続の行が止まらないことを確かめる。
// トリガー・列名の変更はテストの終わりに必ず戻す（DB は他のテストと共有）。

type jobResult struct {
	FailedStages  []string `json:"failed_stages"`
	SkippedStages []string `json:"skipped_stages"`
}

func decodeJobResult(t *testing.T, rec *httptest.ResponseRecorder, keys ...string) jobResult {
	t.Helper()
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	for _, key := range append([]string{"failed_stages"}, keys...) {
		if v := string(raw[key]); v == "" || v == "null" || v[0] != '[' {
			t.Fatalf("%s must be an array: %s", key, rec.Body.String())
		}
	}
	var out jobResult
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if strings.Contains(rec.Body.String(), "test poison") {
		t.Fatalf("error text leaked into response %s", rec.Body.String())
	}
	return out
}

// poison は、テストの間だけ毒を入れる。返す関数（テストの終わりにも呼ばれる）で1回だけ戻す。
func poison(t *testing.T, apply, revert string) func() {
	t.Helper()
	execSQL(t, `CREATE OR REPLACE FUNCTION test_job_poison() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN RAISE EXCEPTION 'test poison row'; END $$`)
	execSQL(t, apply)
	var once sync.Once
	undo := func() { once.Do(func() { execSQL(t, revert) }) }
	t.Cleanup(undo)
	return undo
}

// tick: 前段（クーポンの失効）が恒久的に失敗しても、後段の capture は進み、失敗段名つきの 500 を返す。
// settle_review_payments の中では、返金の確定が失敗しても capture は進む。毒を外せば 200・failed_stages は空の配列。
func TestCoachingTickContinuesPastFailingStages(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, f := setupStripe(t)
	tadmin := adminToken(t, h)
	_, tu := demoRequester(t, h, tadmin)
	id := paidReview(t, h, tu, "card", "pi_card_poison_"+uuid.NewString()[:8])
	execSQLArgs(t, `UPDATE review_requests SET status = 'returned', returned_at = now() WHERE id = $1`, id)
	execSQLArgs(t, `UPDATE review_payments SET authorized_at = now() - interval '2 minutes' WHERE request_id = $1`, id)

	undoCoupons := poison(t, `CREATE TRIGGER test_job_poison BEFORE UPDATE ON coaching_coupons FOR EACH STATEMENT EXECUTE FUNCTION test_job_poison()`,
		`DROP TRIGGER IF EXISTS test_job_poison ON coaching_coupons`)
	// 返金の確定（settleCapturedRefunds）の一覧取得だけを壊す。
	undoRefunds := poison(t, `ALTER TABLE captured_payment_refunds RENAME COLUMN reconciled_at TO reconciled_at_test_poison`,
		`ALTER TABLE captured_payment_refunds RENAME COLUMN reconciled_at_test_poison TO reconciled_at`)

	rec := tick(t, h, "tick-secret")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("poisoned tick %d %s", rec.Code, rec.Body.String())
	}
	out := decodeJobResult(t, rec)
	for _, want := range []string{"expire_coupons", "settle_review_payments"} {
		if !slices.Contains(out.FailedStages, want) {
			t.Fatalf("failed_stages %v lacks %s", out.FailedStages, want)
		}
	}
	for _, ok := range []string{"expire_overdue_reviews", "refund_coaching_payments", "record_coach_earnings", "coach_listing_snapshots"} {
		if slices.Contains(out.FailedStages, ok) {
			t.Fatalf("failed_stages %v should not contain %s", out.FailedStages, ok)
		}
	}
	if captured, _ := f.calls(); len(captured) != 1 {
		t.Fatalf("capture should run past the failing stages, captured %v", captured)
	}
	if reviewPaymentStatus(t, id) != "captured" {
		t.Fatalf("payment %s", reviewPaymentStatus(t, id))
	}
	var failures int
	var stages []string
	queryRowArgs(t, `SELECT consecutive_failures, last_failed_stages FROM job_heartbeats WHERE job='coaching_tick'`, nil, &failures, &stages)
	if failures < 1 || !slices.Contains(stages, "expire_coupons") {
		t.Fatalf("heartbeat failures=%d stages=%v", failures, stages)
	}

	undoCoupons()
	undoRefunds()
	rec = tick(t, h, "tick-secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("healthy tick %d %s", rec.Code, rec.Body.String())
	}
	if out := decodeJobResult(t, rec); len(out.FailedStages) != 0 {
		t.Fatalf("failed_stages %v, want empty", out.FailedStages)
	}
	queryRowArgs(t, `SELECT consecutive_failures, last_failed_stages FROM job_heartbeats WHERE job='coaching_tick'`, nil, &failures, &stages)
	if failures != 0 || len(stages) != 0 {
		t.Fatalf("heartbeat after success failures=%d stages=%v", failures, stages)
	}
}

// tick の purge_consultations: 1件の失敗で止めず、残りの下書きは消す。失敗は段の失敗として返る。
func TestCoachingTickConsultationPurgeSkipsPoisonRow(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	draft := func() string {
		t.Helper()
		owner, _, root := endedCashRoom(t, h)
		c := consultationDraft(t, h, owner, "/v1/coaching/contracts/"+root+"/consultations", uuid.NewString(), "期限切れの下書き")
		execSQLArgs(t, `UPDATE coaching_consultations SET expires_at=now()-interval '1 minute' WHERE id=$1`, c.ID)
		return c.ID
	}
	bad, good := draft(), draft()
	undo := poison(t, `CREATE TRIGGER test_job_poison BEFORE UPDATE ON coaching_consultations FOR EACH ROW
WHEN (OLD.id = '`+bad+`'::uuid) EXECUTE FUNCTION test_job_poison()`, `DROP TRIGGER IF EXISTS test_job_poison ON coaching_consultations`)
	rec := tick(t, h, "tick-secret")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
	}
	if out := decodeJobResult(t, rec); !slices.Contains(out.FailedStages, "purge_consultations") {
		t.Fatalf("failed_stages %v", out.FailedStages)
	}
	purged := func(id string) bool {
		var done bool
		queryRowArgs(t, `SELECT purged_at IS NOT NULL FROM coaching_consultations WHERE id=$1`, []any{id}, &done)
		return done
	}
	if purged(bad) || !purged(good) {
		t.Fatalf("bad purged=%v good purged=%v", purged(bad), purged(good))
	}
	undo()
	if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK || !purged(bad) {
		t.Fatalf("retry %d %s purged=%v", rec.Code, rec.Body.String(), purged(bad))
	}
}

// cleanup: 前段（通知の削除）が失敗しても動画30日削除は実行される。動画の中では、1件の失敗で残りを止めない。
// 旧条件のやりとりの削除も、1契約の失敗で他の契約を止めない。毒を外せば 200 で残りも消える。
func TestStorageCleanupContinuesPastFailingStagesAndRows(t *testing.T) {
	_, deleted := retentionCloud(t)
	h := setupConfig(t, func(c *config.Config) {
		c.StorageCleanupSecret = "storage-secret"
		c.CoachingTickSecret = "tick-secret"
	})
	textRetentionTransition(t, "31 days")
	requesterID, coachID := uuid.New(), uuid.New()
	tu := token(t, requesterID)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tu, nil); rec.Code != http.StatusOK {
		t.Fatalf("me %d", rec.Code)
	}
	execSQLArgs(t, `INSERT INTO profiles(id) VALUES ($1)`, coachID)
	badReview := seedReview(t, requesterID, coachID, "returned", "38 days", "", "38 days")
	goodReview := seedReview(t, requesterID, coachID, "returned", "38 days", "", "38 days")

	// 旧条件（legacy1y）で終了から13か月たった契約2件。片方の削除だけ毒で止める。
	ended := func() string {
		t.Helper()
		_, tu, id := activeContract(t, h)
		if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/contracts/"+id+"/messages", tu, map[string]any{"body": "よろしくお願いします"}); rec.Code != http.StatusCreated {
			t.Fatalf("send %d %s", rec.Code, rec.Body.String())
		}
		execSQLArgs(t, `UPDATE coaching_contracts SET text_retention_policy='legacy1y', status='ended',
			starts_at=now()-interval '14 months', ends_at=now()-interval '13 months' WHERE id=$1`, id)
		return id
	}
	badContract, goodContract := ended(), ended()

	undoNotifications := poison(t, `CREATE TRIGGER test_job_poison BEFORE DELETE ON notifications FOR EACH STATEMENT EXECUTE FUNCTION test_job_poison()`,
		`DROP TRIGGER IF EXISTS test_job_poison ON notifications`)
	// 動画は、1件（依頼の削除済み印の書き込み）が失敗しても残りの依頼は消す。
	undoVideos := poison(t, `CREATE TRIGGER test_job_poison_reviews BEFORE UPDATE ON review_requests FOR EACH ROW
WHEN (OLD.id = '`+badReview.id+`'::uuid) EXECUTE FUNCTION test_job_poison()`, `DROP TRIGGER IF EXISTS test_job_poison_reviews ON review_requests`)
	undoMessages := poison(t, `CREATE TRIGGER test_job_poison_messages BEFORE DELETE ON coaching_messages FOR EACH ROW
WHEN (OLD.contract_id = '`+badContract+`'::uuid) EXECUTE FUNCTION test_job_poison()`, `DROP TRIGGER IF EXISTS test_job_poison_messages ON coaching_messages`)

	rec := cleanupRequest(h, "storage-secret")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("poisoned cleanup %d %s", rec.Code, rec.Body.String())
	}
	out := decodeJobResult(t, rec, "skipped_stages")
	if !slices.Equal(out.FailedStages, []string{"notifications", "videos", "messages"}) || len(out.SkippedStages) != 0 {
		t.Fatalf("failed %v skipped %v", out.FailedStages, out.SkippedStages)
	}
	videosPurged := func(id string) bool {
		var done bool
		queryRowArgs(t, `SELECT videos_purged_at IS NOT NULL FROM review_requests WHERE id=$1`, []any{id}, &done)
		return done
	}
	if !slices.Contains(deleted(), goodReview.video) || !videosPurged(goodReview.id) || videosPurged(badReview.id) {
		t.Fatalf("deleted %v good purged=%v bad purged=%v", deleted(), videosPurged(goodReview.id), videosPurged(badReview.id))
	}
	messages := func(id string) int {
		var n int
		queryRowArgs(t, `SELECT count(*)::int FROM coaching_messages WHERE contract_id=$1`, []any{id}, &n)
		return n
	}
	if messages(goodContract) != 0 || messages(badContract) == 0 {
		t.Fatalf("messages good=%d bad=%d", messages(goodContract), messages(badContract))
	}
	var failures int
	queryRowArgs(t, `SELECT consecutive_failures FROM job_heartbeats WHERE job='storage_cleanup'`, nil, &failures)
	if failures < 1 {
		t.Fatalf("heartbeat failures=%d", failures)
	}

	undoNotifications()
	undoMessages()
	undoVideos()
	rec = cleanupRequest(h, "storage-secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("healthy cleanup %d %s", rec.Code, rec.Body.String())
	}
	if out := decodeJobResult(t, rec, "skipped_stages"); len(out.FailedStages) != 0 || len(out.SkippedStages) != 0 {
		t.Fatalf("healthy failed %v skipped %v", out.FailedStages, out.SkippedStages)
	}
	if !videosPurged(badReview.id) || messages(badContract) != 0 {
		t.Fatalf("retry: deleted %v messages %d", deleted(), messages(badContract))
	}
	queryRowArgs(t, `SELECT consecutive_failures FROM job_heartbeats WHERE job='storage_cleanup'`, nil, &failures)
	if failures != 0 {
		t.Fatalf("heartbeat after success failures=%d", failures)
	}
}

// Cloudinary 未設定: 外部ストレージを消せない段（と文章の削除）は実行せず skipped、未設定を失敗段にする。DB だけの段は実行する。
func TestStorageCleanupWithoutCloudinarySkipsStorageStages(t *testing.T) {
	t.Setenv("CLOUDINARY_CLOUD_NAME", "")
	t.Setenv("CLOUDINARY_API_KEY", "")
	t.Setenv("CLOUDINARY_API_SECRET", "")
	t.Setenv("CLOUDINARY_API_BASE", "")
	h := setupConfig(t, func(c *config.Config) { c.StorageCleanupSecret = "storage-secret" })
	textRetentionTransition(t, "31 days")
	_, tu, contract := activeContract(t, h)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/contracts/"+contract+"/messages", tu, map[string]any{"body": "残る文章"}); rec.Code != http.StatusCreated {
		t.Fatalf("send %d %s", rec.Code, rec.Body.String())
	}
	execSQLArgs(t, `UPDATE coaching_contracts SET text_retention_policy='legacy1y', status='ended',
		starts_at=now()-interval '14 months', ends_at=now()-interval '13 months' WHERE id=$1`, contract)
	rec := cleanupRequest(h, "storage-secret")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("cleanup %d %s", rec.Code, rec.Body.String())
	}
	out := decodeJobResult(t, rec, "skipped_stages")
	if !slices.Equal(out.FailedStages, []string{"cloudinary_configured"}) {
		t.Fatalf("failed %v", out.FailedStages)
	}
	if want := []string{"videos", "consultations", "messages", "annotation_photos", "queued_media", "unused_assets", "originals"}; !slices.Equal(out.SkippedStages, want) {
		t.Fatalf("skipped %v, want %v", out.SkippedStages, want)
	}
	var kept int
	queryRowArgs(t, `SELECT count(*)::int FROM coaching_messages WHERE contract_id=$1`, []any{contract}, &kept)
	if kept != 1 {
		t.Fatalf("text purged without storage: %d", kept)
	}
	// DB だけの段（保持監査・取引記録など）は実行された（失敗段・skipped に入っていない）。
	for _, ran := range []string{"notifications", "video_retention_consents", "video_deletion_evidence", "video_download_audit", "support_contract_statements"} {
		if slices.Contains(out.FailedStages, ran) || slices.Contains(out.SkippedStages, ran) {
			t.Fatalf("%s should run without Cloudinary", ran)
		}
	}
}
