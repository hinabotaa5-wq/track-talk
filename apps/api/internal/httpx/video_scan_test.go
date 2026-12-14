package httpx_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/golang-jwt/jwt/v5"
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

// R1: スキャナ未接続のまま米国販売を開けても、米国申告者が新しく上げた
// 動画（pending 記録あり）が投稿に使え、コーチに署名URLつきで届くこと。
// 48時間返却を履行できる状態を担保する。記録（pending）自体は残る。
func TestUSNewVideoDeliveredToCoachWithoutScanner(t *testing.T) {
	h, _, owner, coach, root := answeredCashReviewRoom(t, nil)
	claims := jwt.MapClaims{}
	if _, _, err := jwt.NewParser().ParseUnverified(owner, claims); err != nil {
		t.Fatal(err)
	}
	ownerID := uuid.MustParse(claims["sub"].(string))

	// 米国申告者として添削動画の署名を受ける → pending が記録される。
	setTestResidence(t, ownerID, "US", "CA")
	rec := doJSON(t, h, http.MethodPost, "/v1/uploads/coaching-video", owner, map[string]any{})
	if rec.Code != http.StatusOK {
		t.Fatalf("sign %d %s", rec.Code, rec.Body.String())
	}
	var signed struct {
		PublicID string `json:"public_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &signed); err != nil || signed.PublicID == "" {
		t.Fatalf("signed %s", rec.Body.String())
	}
	var status string
	queryRowArgs(t, `SELECT status FROM video_scan_states WHERE public_id=$1`, []any{signed.PublicID}, &status)
	if status != "pending" {
		t.Fatalf("scan status %q, want pending", status)
	}

	// 投稿前の状態確認は pending でも ready（隔離で止めない）。
	rec = doJSON(t, h, http.MethodPost, "/v1/uploads/video/status", owner, map[string]any{"public_id": signed.PublicID})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ready":true`) {
		t.Fatalf("status %d %s", rec.Code, rec.Body.String())
	}

	// 追加質問は JP 決済経路で用意する（米国決済は本テストの対象外で、
	// US_PURCHASE_ENABLED の扱いに依存させない）。動画の pending 記録は残す。
	setTestResidence(t, ownerID, "JP", "")
	path := "/v1/coaching/requests/" + root + "/consultations"
	if r := doJSON(t, h, http.MethodPost, path, owner, map[string]any{"request_key": uuid.NewString(), "body": marker(), "video_public_id": signed.PublicID}); r.Code != http.StatusOK {
		t.Fatalf("draft %d %s", r.Code, r.Body.String())
	}
	var id string
	queryRowArgs(t, `SELECT id::text FROM coaching_consultations WHERE video_public_id=$1`, []any{signed.PublicID}, &id)
	consultationAction(t, h, owner, id, "submit", nil)
	if code := payConsultation(t, h, id, 500); code != http.StatusOK {
		t.Fatalf("pay %d", code)
	}

	// コーチの画面に署名URLが出る（空文字なら配信されていない）。
	var room struct {
		Items []struct {
			ID       string `json:"id"`
			VideoURL string `json:"video_url"`
		} `json:"consultations"`
	}
	if err := json.Unmarshal([]byte(roomBody(t, h, coach, path)), &room); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range room.Items {
		if it.ID == id {
			found = true
			if it.VideoURL == "" {
				t.Fatal("US new video (pending) not delivered to coach without scanner")
			}
		}
	}
	if !found {
		t.Fatalf("consultation %s not in coach room", id)
	}
	queryRowArgs(t, `SELECT status FROM video_scan_states WHERE public_id=$1`, []any{signed.PublicID}, &status)
	if status != "pending" {
		t.Fatalf("scan record changed to %q", status)
	}
}
