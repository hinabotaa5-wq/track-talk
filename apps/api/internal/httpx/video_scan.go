package httpx

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/privacyops"
	"github.com/jackc/pgx/v5"
)

// A22 動画ウイルス検査の入口配線（US-09）。米国申告者の新規動画は
// アップロード署名発行時に検査状態（pending）として記録する。
// 実スキャナの選定・契約は B9 で未接続（Perception Point 適用保留）の
// ため、未接続の間は pending でも JP と同水準で配信可とし、米国新規
// 動画がコーチに届かず48時間返却を履行できない事態を避ける（R1）。
// 記録の仕組み自体は残し、スキャナ接続（scanner 設定）で pending の
// 隔離（clean まで署名URLを発行しない）を有効化できる。接続して動画を
// 送信する前に、開示の更新と同意取得が必要（現行開示は未接続・未送信）。
// 既存動画とJPアップロードは状態行がなく従来どおり配信可。感染・未知値
// の記録がある動画は接続状態にかかわらず配信しない。既定のアダプタは
// 本番で「安全」を返さない。

// videoScanner は差し替え可能な検査アダプタ。未設定なら
// UnconfiguredScanner（常に未検査）を使う。
func (s *Server) videoScanner() privacyops.VideoScanner {
	if s.scanner != nil {
		return s.scanner
	}
	return privacyops.UnconfiguredScanner{}
}

// scannerConfigured は実スキャナのアダプタが接続されているか。
// 未接続の間は pending を配信可とし、接続で隔離を有効化する（R1）。
func (s *Server) scannerConfigured() bool {
	return s.scanner != nil
}

// videoDeliverable は動画を配信してよいか。状態行がない動画は
// 既存・JPとして配信可。pending はスキャナ未接続の間だけ配信可で、
// 接続後は clean のみ配信可。感染・未知値は常に配信不可。
// DB確認に失敗した場合は配信しない（fail-closed）。ただし
// DB未接続の単体テスト用 Server（q=nil）では状態行自体が
// 存在し得ないため従来どおり返す。
func (s *Server) videoDeliverable(publicID string) bool {
	if s.q == nil || publicID == "" {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	row, err := s.q.GetVideoScanState(ctx, publicID)
	if errors.Is(err, pgx.ErrNoRows) {
		return privacyops.DeliverableForScanState("", false, s.scannerConfigured())
	}
	if err != nil {
		return false
	}
	return privacyops.DeliverableForScanState(privacyops.ScanStatus(row.Status), true, s.scannerConfigured())
}

// coachingPlaybackURL は検査ゲートを通った場合だけ署名URLを返す。
// 配信不可（感染・未知値、接続後の未検査）の動画は空文字
// （署名URLを発行しない）。
func (s *Server) coachingPlaybackURL(publicID string) string {
	if !s.videoDeliverable(publicID) {
		return ""
	}
	return s.cloud.CoachingPlaybackURL(publicID)
}

func (s *Server) coachingThumbnailURL(publicID string) string {
	if !s.videoDeliverable(publicID) {
		return ""
	}
	return s.cloud.CoachingThumbnailURL(publicID)
}

// runVideoScan はアダプタで検査し、結果を記録する。未設定
// アダプタでは pending のまま変わらない（安全を捏造しない）。
func (s *Server) runVideoScan(ctx context.Context, publicID string) (string, error) {
	status, err := s.videoScanner().Scan(ctx, publicID)
	if err != nil {
		return string(privacyops.ScanPending), err
	}
	if status != privacyops.ScanClean && status != privacyops.ScanInfected {
		return string(privacyops.ScanPending), nil
	}
	_, err = s.q.UpdateVideoScanResult(ctx, db.UpdateVideoScanResultParams{
		PublicID: publicID, Status: string(status), Scanner: "adapter",
	})
	return string(status), err
}

type videoScanReq struct {
	PublicID string `json:"public_id"`
	Status   string `json:"status"`
	Scanner  string `json:"scanner"`
	Detail   string `json:"detail"`
}

// adminRecordVideoScanResult は検査結果（clean/infected）を記録する。
// スキャナ契約（B9）後はアダプタ経由が正で、これは記録口。
func (s *Server) adminRecordVideoScanResult(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	var req videoScanReq
	if err := DecodeJSON(r, &req); err != nil || strings.TrimSpace(req.PublicID) == "" {
		FieldError(w, map[string]string{"public_id": "動画を指定してください"})
		return
	}
	if req.Status != string(privacyops.ScanClean) && req.Status != string(privacyops.ScanInfected) {
		FieldError(w, map[string]string{"status": "検査結果を選んでください"})
		return
	}
	if strings.TrimSpace(req.Scanner) == "" {
		FieldError(w, map[string]string{"scanner": "検査手段を入力してください"})
		return
	}
	n, err := s.q.UpdateVideoScanResult(r.Context(), db.UpdateVideoScanResultParams{
		PublicID: req.PublicID, Status: req.Status,
		Scanner: strings.TrimSpace(req.Scanner), Detail: strings.TrimSpace(req.Detail),
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	if n == 0 {
		Error(w, http.StatusNotFound, "not_found", "検査対象の動画が見つかりませんでした")
		return
	}
	JSON(w, http.StatusOK, map[string]any{"public_id": req.PublicID, "status": req.Status})
}

// adminRunVideoScan はアダプタ検査を実行する。未契約の間は
// pending のまま返る（配信自体は JP 同水準で可、R1）。
func (s *Server) adminRunVideoScan(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	var req videoScanReq
	if err := DecodeJSON(r, &req); err != nil || strings.TrimSpace(req.PublicID) == "" {
		FieldError(w, map[string]string{"public_id": "動画を指定してください"})
		return
	}
	if _, err := s.q.GetVideoScanState(r.Context(), req.PublicID); errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "not_found", "検査対象の動画が見つかりませんでした")
		return
	} else if err != nil {
		MapDBError(w, err)
		return
	}
	status, err := s.runVideoScan(r.Context(), req.PublicID)
	if errors.Is(err, privacyops.ErrScannerNotConfigured) {
		JSON(w, http.StatusOK, map[string]any{
			"public_id": req.PublicID, "status": status, "scanner_configured": false,
		})
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{
		"public_id": req.PublicID, "status": status, "scanner_configured": true,
	})
}
