package httpx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	_ "image/png" // 注釈写真は Canvas の書き出し（PNG／JPEG）だけを受ける。
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/cloudinary"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

// 注釈写真（本体 #2052）。コーチが選手動画のフレームに描き込んだ静止画を回答に添付する。
// スタンダードは1回答に2枚まで、プレミアムはグループごとに2枚まで（まとめには付けない）。任意で、回答の文字数下限の代わりにはならない。
// アップロードした時点では未添付で、回答を返したときに添付する。未添付のまま48時間たったものは日次の storage cleanup が消す。
// 添付した写真は選手動画と同じ保持（video_retention_assets、返却から30日）に乗り、期限が来たら実体ごと消える。
const (
	maxAnnotationPhotosPerAnswer = 2
	// 1つの依頼で、まだ添付していない注釈写真を置いておける数。描き直しの余裕を見て多めにし、無制限には上げさせない。
	maxPendingAnnotationPhotos = 20
	// annotationJPEGQuality は書き直すときの JPEG の品質。手書きの線と文字が滲まない程度に高めにする。
	annotationJPEGQuality = 90
	// 未添付の注釈写真を消すまでの時間。回答の画面を開いたまま描いている間に消えないよう、返却目安（48時間）と揃える。
	annotationPendingTTL = 48 * time.Hour
)

var errAnnotationPhotoMismatch = errors.New("annotation photo does not belong to this answer")

// decodeAnnotationImage は、送られた画像を中身で確かめ（拡張子・Content-Type の申告は見ない）、JPEG に書き直す。
// 書き直すので EXIF などのメタデータは残らない。長辺の上限を超える画像・JPEG と PNG 以外は受け付けない。
func decodeAnnotationImage(data []byte) ([]byte, int, int, string) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png") {
		return nil, 0, 0, "JPEG か PNG の画像を送ってください"
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > cloudinary.AnnotationMaxSide || cfg.Height > cloudinary.AnnotationMaxSide {
		return nil, 0, 0, fmt.Sprintf("注釈写真は長辺%dpx以内にしてください", cloudinary.AnnotationMaxSide)
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, 0, 0, "画像を読み取れませんでした。描き直してから送ってください"
	}
	// 透過（PNG）は白で塗ってから JPEG にする。
	bounds := img.Bounds()
	flat := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(flat, flat.Bounds(), image.White, image.Point{}, draw.Src)
	draw.Draw(flat, flat.Bounds(), img, bounds.Min, draw.Over)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, flat, &jpeg.Options{Quality: annotationJPEGQuality}); err != nil {
		return nil, 0, 0, "画像を読み取れませんでした。描き直してから送ってください"
	}
	if out.Len() > cloudinary.AnnotationMaxBytes {
		return nil, 0, 0, "注釈写真が大きすぎます。描き込みを減らすか、もう一度書き出してください"
	}
	return out.Bytes(), bounds.Dx(), bounds.Dy(), ""
}

// uploadAnnotationPhoto は、担当コーチが返却前の依頼に注釈写真を1枚置く（multipart の file）。
// 返すのは写真の ID と、コーチの確認用の署名付き URL。回答を返すときに ID を添えると添付になる。
func (s *Server) uploadAnnotationPhoto(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireApprovedReviewCoach(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	current, err := s.q.GetCoachReviewRequest(r.Context(), db.GetCoachReviewRequestParams{ID: id, CoachID: p.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "not_found", "依頼が見つかりません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	if current.HealthHoldAt != nil || current.Status != "in_review" || current.StartedAt == nil {
		Error(w, http.StatusConflict, "conflict", "この依頼にはもう注釈写真を付けられません")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, cloudinary.AnnotationMaxBytes+64<<10)
	file, _, err := r.FormFile("file")
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			FieldError(w, map[string]string{"file": "注釈写真が大きすぎます（5MBまで）"})
			return
		}
		FieldError(w, map[string]string{"file": "注釈写真を選んでください"})
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, cloudinary.AnnotationMaxBytes+1))
	if err != nil {
		FieldError(w, map[string]string{"file": "注釈写真を読み取れませんでした"})
		return
	}
	if len(data) > cloudinary.AnnotationMaxBytes {
		FieldError(w, map[string]string{"file": "注釈写真が大きすぎます（5MBまで）"})
		return
	}
	jpegBytes, width, height, msg := decodeAnnotationImage(data)
	if msg != "" {
		FieldError(w, map[string]string{"file": msg})
		return
	}
	var pending int
	if err := s.pool.QueryRow(r.Context(), `SELECT count(*) FROM review_annotation_photos
WHERE request_id = $1 AND coach_id = $2 AND attached_at IS NULL`, id, p.ID).Scan(&pending); err != nil {
		MapDBError(w, err)
		return
	}
	if pending >= maxPendingAnnotationPhotos {
		Error(w, http.StatusTooManyRequests, "rate_limited", "この依頼で作れる注釈写真の数を超えました。画面を読み込み直してください")
		return
	}
	publicID := cloudinary.NewAnnotationPublicID()
	if err := s.cloud.UploadAnnotation(r.Context(), publicID, jpegBytes); err != nil {
		writeAssetReadyError(w, err, "注釈写真")
		return
	}
	var photoID uuid.UUID
	err = s.pool.QueryRow(r.Context(), `INSERT INTO review_annotation_photos (request_id, coach_id, public_id, width, height, bytes)
VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`, id, p.ID, publicID, width, height, len(jpegBytes)).Scan(&photoID)
	if err != nil {
		// 行が作れなかった写真は使われないので、その場で消す（消せなくても使用中でないので storage cleanup が回収する）。
		if delErr := s.cloud.DeleteAnnotations(r.Context(), []string{publicID}); delErr != nil {
			slog.Warn("annotation photo cleanup after insert failure", "err", delErr)
		}
		MapDBError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	JSON(w, http.StatusCreated, map[string]any{"id": photoID, "url": s.cloud.AnnotationURL(publicID), "width": width, "height": height})
}

// annotationPhotoIDs は、回答に添える注釈写真の ID を確かめる。2枚まで・重複なし・UUID の形。
func annotationPhotoIDs(fields map[string]string, key string, raw []string) []uuid.UUID {
	if len(raw) > maxAnnotationPhotosPerAnswer {
		// 上限は maxAnnotationPhotosPerAnswer（2）。Web の英訳表が文言で引くので、数字は文に書く。
		fields[key] = "注釈写真は2枚までです"
		return nil
	}
	out := make([]uuid.UUID, 0, len(raw))
	seen := map[uuid.UUID]bool{}
	for _, v := range raw {
		id, err := uuid.Parse(strings.TrimSpace(v))
		if err != nil || seen[id] {
			fields[key] = "注釈写真を選び直してください"
			return nil
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// attachAnnotationPhotos は、返却のトランザクションの中で注釈写真を添付にする。groupPosition は プレミアムのグループ（スタンダードは 0）。
// この依頼でこのコーチが置いた、まだ添付していない写真だけを添付できる。1枚でも合わなければ errAnnotationPhotoMismatch。
func attachAnnotationPhotos(ctx context.Context, tx pgx.Tx, requestID, coachID uuid.UUID, groupPosition int16, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	tag, err := tx.Exec(ctx, `UPDATE review_annotation_photos
SET attached_at = statement_timestamp(), group_position = NULLIF($4::smallint, 0)
WHERE request_id = $1 AND coach_id = $2 AND id = ANY($3::uuid[]) AND attached_at IS NULL`, requestID, coachID, ids, groupPosition)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != int64(len(ids)) {
		return errAnnotationPhotoMismatch
	}
	return nil
}

func writeAnnotationAttachError(w http.ResponseWriter, err error, key string) {
	if errors.Is(err, errAnnotationPhotoMismatch) {
		FieldError(w, map[string]string{key: "注釈写真を選び直してください"})
		return
	}
	MapDBError(w, err)
}

// withAnnotationPhotos は、返答の JSON に添付した注釈写真を足す（response.annotation_photos）。
// スタンダードは group_position が null、プレミアムはグループの位置。URL は署名付きで、保持期限・削除の後は
// filterReviewPlayback が url を null にして expired を true にする。運営が隠した返答には出さない。
func (s *Server) withAnnotationPhotos(ctx context.Context, conn db.DBTX, resp map[string]any, requestID uuid.UUID) error {
	if resp == nil || resp["hidden"] == true {
		return nil
	}
	rows, err := conn.Query(ctx, `SELECT id, public_id, group_position, width, height FROM review_annotation_photos
WHERE request_id = $1 AND attached_at IS NOT NULL ORDER BY group_position NULLS FIRST, attached_at, id`, requestID)
	if err != nil {
		return err
	}
	defer rows.Close()
	photos := []map[string]any{}
	for rows.Next() {
		var id uuid.UUID
		var publicID string
		var group *int16
		var width, height int32
		if err := rows.Scan(&id, &publicID, &group, &width, &height); err != nil {
			return err
		}
		photos = append(photos, map[string]any{
			"id": id, "group_position": group, "width": width, "height": height,
			"url": nullableString(s.cloud.AnnotationURL(publicID)), "expired": false,
		})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	resp["annotation_photos"] = photos
	return nil
}

func nullableString(v string) any {
	if v == "" {
		return nil
	}
	return v
}

// purgeUnattachedAnnotationPhotos は、回答に添付されないまま annotationPendingTTL を過ぎた注釈写真の行を消し、
// 実体を削除待ち（cloudinary_retirements）に積む。実体は同じ日次処理の削除待ちの消化（drainMediaPurgeQueue）が消す。
func (s *Server) purgeUnattachedAnnotationPhotos(ctx context.Context, now time.Time) (int64, error) {
	var n int64
	err := s.txRaw(ctx, func(_ *db.Queries, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `WITH gone AS (
    DELETE FROM review_annotation_photos WHERE attached_at IS NULL AND created_at < $1 RETURNING public_id
)
INSERT INTO cloudinary_retirements (public_id, purge_resource, purge_delivery)
SELECT public_id, 'image', $2 FROM gone
ON CONFLICT (public_id) DO UPDATE SET purge_resource = EXCLUDED.purge_resource, purge_delivery = EXCLUDED.purge_delivery`,
			now.Add(-annotationPendingTTL), cloudinary.CoachingVideoType)
		if err != nil {
			return err
		}
		n = tag.RowsAffected()
		return nil
	})
	return n, err
}
