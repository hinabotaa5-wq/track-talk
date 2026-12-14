package httpx_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"
)

// A22/R1: スキャナ未接続の間は未検査（pending）でも JP 同水準で
// 配信可とし、検査状態の記録と管理APIは残す。感染記録は残り、
// 配信ゲートの判定自体は privacyops.TestVideoScanGate で確認する
// （接続後は pending が fail-closed に戻る）。既存動画（状態行なし）
// は配信可のまま。
func TestVideoScanGateDelivery(t *testing.T) {
	h := setup(t)
	user := uuid.New()
	tu := token(t, user)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tu, nil); rec.Code != http.StatusOK {
		t.Fatalf("me %d", rec.Code)
	}
	tadmin := adminToken(t, h)
	publicID := "coaching/a22-" + user.String()
	execSQLArgs(t, `INSERT INTO video_scan_states (public_id, owner_id) VALUES ($1, $2)`,
		publicID, user)

	// 未設定アダプタの実行では pending のまま（安全を捏造しない）。
	rec := doJSON(t, h, http.MethodPost, "/v1/admin/video-scans/run", tadmin,
		map[string]any{"public_id": publicID})
	if rec.Code != http.StatusOK {
		t.Fatalf("run %d %s", rec.Code, rec.Body.String())
	}
	var run map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &run); err != nil {
		t.Fatal(err)
	}
	if run["status"] != "pending" || run["scanner_configured"] != false {
		t.Fatalf("run %+v", run)
	}
	// 一般利用者は検査結果を記録できない。
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/video-scans/result", tu,
		map[string]any{"public_id": publicID, "status": "clean", "scanner": "x"}); rec.Code != http.StatusForbidden {
		t.Fatalf("result as user %d", rec.Code)
	}
	// 感染記録後は clean 以外を受け付けない形で状態が残る。
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/video-scans/result", tadmin,
		map[string]any{"public_id": publicID, "status": "infected", "scanner": "test-scanner"}); rec.Code != http.StatusOK {
		t.Fatalf("infected %d %s", rec.Code, rec.Body.String())
	}
	var status string
	queryRowArgs(t, `SELECT status FROM video_scan_states WHERE public_id=$1`, []any{publicID}, &status)
	if status != "infected" {
		t.Fatalf("status %s", status)
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/video-scans/result", tadmin,
		map[string]any{"public_id": publicID, "status": "clean", "scanner": "test-scanner"}); rec.Code != http.StatusOK {
		t.Fatalf("clean %d %s", rec.Code, rec.Body.String())
	}
	queryRowArgs(t, `SELECT status FROM video_scan_states WHERE public_id=$1`, []any{publicID}, &status)
	if status != "clean" {
		t.Fatalf("status %s", status)
	}
	// 存在しない動画への結果記録は404。
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/video-scans/result", tadmin,
		map[string]any{"public_id": "coaching/none", "status": "clean", "scanner": "x"}); rec.Code != http.StatusNotFound {
		t.Fatalf("missing %d", rec.Code)
	}
}
