package httpx

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/cloudinary"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/privacyops"
	"github.com/jackc/pgx/v5"
)

func (s *Server) signVideoUpload(w http.ResponseWriter, r *http.Request) {
	if wantsEager(r) {
		p, ok := s.requireProfile(w, r)
		if !ok {
			return
		}
		s.issueUpload(w, r, p.ID, "動画", true, func() (cloudinary.UploadSignature, error) {
			return s.cloud.SignedAsyncVideoUpload(time.Now())
		})
		return
	}
	s.signUpload(w, r, "video", "動画", true)
}

// wantsEager は、画面が eager と eager_async を Cloudinary に送れる（?eager=1 を付けた）かを返す。
// 付けない古い画面には、これまでどおり保存前に縮める署名を出す。eager を含む署名を送らない画面に出すと、
// 署名が合わずにアップロードが断られるため。
func wantsEager(r *http.Request) bool {
	return r.URL.Query().Get("eager") == "1"
}

// videoUploadStatus は、上げ終えた動画が投稿・送信に使える状態かを返す（POST /v1/uploads/video/status）。
// 大きな動画は、配信用の変換を Cloudinary が裏で作り終えるまで ready=false になる。画面はこれを待ってから送る。
func (s *Server) videoUploadStatus(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PublicID string `json:"public_id"`
	}
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "bad_request", "リクエストを読めませんでした")
		return
	}
	// 添削動画の状態確認は、無料コミュニティを提供していない環境でも申込みに必要。
	coaching := cloudinary.ValidCoachingPublicID(req.PublicID)
	if (coaching && !s.cfg.CoachingEnabled) || (!coaching && !s.cfg.CommunityEnabled) {
		Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
		return
	}
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	var check func() error
	switch {
	case cloudinary.ValidPublicID(req.PublicID):
		check = func() error { return s.cloud.Ready(r.Context(), req.PublicID) }
	case coaching:
		check = func() error { return s.cloud.CoachingVideoReady(r.Context(), req.PublicID) }
	default:
		FieldError(w, map[string]string{"public_id": "動画を選び直してください"})
		return
	}
	if !s.uploadIssuedToMe(w, r, p.ID, req.PublicID, "public_id", "動画") {
		return
	}
	err := check()
	if errors.Is(err, cloudinary.ErrProcessing) {
		JSON(w, http.StatusOK, map[string]any{"ready": false})
		return
	}
	if err != nil {
		writeVideoReadyError(w, err)
		return
	}
	// 検査状態がある動画（米国申告者の新規動画）は、配信ゲートと
	// 同じ判定で使える状態にする。スキャナ未接続の間は pending でも
	// JP 同水準で使える（R1）。感染・未知値と、接続後の pending は
	// 使える状態にしない。状態行がない既存・JP動画は従来どおり。
	if row, err := s.q.GetVideoScanState(r.Context(), req.PublicID); err == nil {
		if !privacyops.DeliverableForScanState(privacyops.ScanStatus(row.Status), true, s.scannerConfigured()) {
			JSON(w, http.StatusOK, map[string]any{"ready": false, "scan_status": row.Status})
			return
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		MapDBError(w, err)
		return
	}
	// 使える状態になったら、縮めずに保存した元ファイルを縮めた版へ置き換える（対象でなければ何もしない）。
	s.shrinkOriginalSoon(req.PublicID)
	JSON(w, http.StatusOK, map[string]any{"ready": true})
}

func (s *Server) signImageUpload(w http.ResponseWriter, r *http.Request) {
	s.signUpload(w, r, "image", "写真", false)
}

func (s *Server) signUpload(w http.ResponseWriter, r *http.Request, resource, noun string, scanVideo bool) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	s.issueUpload(w, r, p.ID, noun, scanVideo, func() (cloudinary.UploadSignature, error) {
		return s.cloud.SignedUpload(time.Now(), resource)
	})
}

// issueUpload は、1日の上限を確かめてから署名を出し、出した相手を記録する。
// 同時に頼まれても上限を超えないよう、確認から記録までを本人ごとのロックの中で行う。
func (s *Server) issueUpload(w http.ResponseWriter, r *http.Request, owner uuid.UUID, noun string, scanVideo bool, sign func() (cloudinary.UploadSignature, error)) {
	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	defer tx.Rollback(r.Context())
	q := s.q.WithTx(tx)
	if err := q.LockUploadOwner(r.Context(), owner); err != nil {
		MapDBError(w, err)
		return
	}
	n, err := q.CountRecentUploads(r.Context(), owner)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if n >= maxUploadSignsPerDay {
		Error(w, http.StatusTooManyRequests, "rate_limited", "アップロードの回数が1日の上限に達しました。明日またお試しください")
		return
	}
	// 同じ本人ロック内で未使用の署名を確認。発行済みでも紐付け後は枠を空ける。
	rows, err := tx.Query(r.Context(), unusedUploadSQL+` AND issued.owner_id=$1 LIMIT $2`, owner, maxUnusedUploads)
	if err != nil {
		MapDBError(w, err)
		return
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		MapDBError(w, err)
		return
	}
	if len(ids) >= maxUnusedUploads {
		Error(w, http.StatusTooManyRequests, "rate_limited", "未使用のアップロードが上限に達しました。時間をおいてお試しください")
		return
	}
	signed, err := sign()
	if err != nil {
		writeAssetReadyError(w, err, noun)
		return
	}
	if err := q.RecordUpload(r.Context(), db.RecordUploadParams{PublicID: signed.PublicID, OwnerID: owner}); err != nil {
		MapDBError(w, err)
		return
	}
	if scanVideo {
		// 米国申告者の新規動画だけ検査状態（pending）を記録する。
		// スキャナ未接続の間は pending でも配信可（R1）で、記録は
		// 接続時の隔離有効化に使う。JP・未申告は状態行を作らず
		// 従来どおり配信可（A22、既存動画も同様）。
		residence, err := q.GetProfileResidence(r.Context(), owner)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			MapDBError(w, err)
			return
		}
		if err == nil && residence.Country == "US" {
			if err := q.CreateVideoScanState(r.Context(), db.CreateVideoScanStateParams{
				PublicID: signed.PublicID, OwnerID: owner,
			}); err != nil {
				MapDBError(w, err)
				return
			}
		}
	}
	if err := tx.Commit(r.Context()); err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, signed)
}

func writeVideoReadyError(w http.ResponseWriter, err error) {
	writeAssetReadyError(w, err, "動画")
}

func writeAssetReadyError(w http.ResponseWriter, err error, noun string) {
	switch {
	case errors.Is(err, cloudinary.ErrNotConfigured):
		Error(w, http.StatusServiceUnavailable, "unavailable", noun+"のアップロードはまだ設定されていません")
	case errors.Is(err, cloudinary.ErrInvalid):
		Error(w, http.StatusUnprocessableEntity, "validation_error", noun+"IDが不正です")
	case errors.Is(err, cloudinary.ErrNotFound):
		Error(w, http.StatusUnprocessableEntity, "validation_error", noun+"が見つかりません")
	case errors.Is(err, cloudinary.ErrRejected):
		Error(w, http.StatusUnprocessableEntity, "validation_error", "対応していないファイル形式です")
	case errors.Is(err, cloudinary.ErrTooLarge):
		Error(w, http.StatusUnprocessableEntity, "validation_error", noun+"はサイズの上限を超えています")
	case errors.Is(err, cloudinary.ErrTooLong):
		Error(w, http.StatusUnprocessableEntity, "validation_error", noun+"は"+strconv.Itoa(cloudinary.MaxCoachingSeconds)+"秒以内にしてください")
	case errors.Is(err, cloudinary.ErrProcessing):
		Error(w, http.StatusConflict, "processing", noun+"を処理しています。少し待ってからもう一度送ってください")
	default:
		Error(w, http.StatusBadGateway, "unavailable", noun+"の確認に失敗しました")
	}
}

// maxUploadSignsPerDay は、1人が1日(24時間)に受け取れる署名の数。署名があれば Cloudinary に直接アップロードできるので、数を絞る。
const maxUploadSignsPerDay = 30
const maxUnusedUploads = 15

// uploadIssuedToMe は、この public_id の署名を、ログイン中の本人に出したかを確かめる。
// public_id は公開 URL や署名付き URL に出るので、ID を知っているだけでは他人の画像・動画を使えないようにする。
// 違えば 422 を書いて false を返す。
func (s *Server) uploadIssuedToMe(w http.ResponseWriter, r *http.Request, owner uuid.UUID, publicID, field, noun string) bool {
	ok, err := s.q.UploadIssuedTo(r.Context(), db.UploadIssuedToParams{PublicID: publicID, OwnerID: owner})
	if err != nil {
		MapDBError(w, err)
		return false
	}
	if !ok {
		FieldError(w, map[string]string{field: noun + "を選び直してください"})
		return false
	}
	return true
}
