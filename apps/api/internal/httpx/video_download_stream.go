package httpx

import (
	"errors"
	"io"
	"net/http"
	"regexp"

	"github.com/hinata/track-talk/apps/api/internal/cloudinary"
)

var errInvalidDownloadRange = errors.New("invalid download range")

var singleDownloadRange = regexp.MustCompile(`^bytes=([0-9]+-[0-9]*|-[0-9]+)$`)

func streamVideoDownload(w http.ResponseWriter, r *http.Request, cloud cloudinary.Client, assetID string) error {
	byteRange := r.Header.Get("Range")
	if byteRange != "" && (len(byteRange) > 64 || !singleDownloadRange.MatchString(byteRange)) {
		Error(w, http.StatusRequestedRangeNotSatisfiable, "invalid_range", "動画の取得範囲が不正です")
		return errInvalidDownloadRange
	}
	resp, err := cloud.OpenCoachingDownload(r.Context(), assetID, byteRange)
	if errors.Is(err, cloudinary.ErrNotFound) {
		Error(w, http.StatusNotFound, "not_found", "動画が見つかりませんでした")
		return err
	}
	if err != nil {
		Error(w, http.StatusBadGateway, "video_unavailable", "動画を取得できませんでした")
		return err
	}
	defer resp.Body.Close()

	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Accept-Ranges", "bytes")
	if value := resp.Header.Get("Content-Range"); value != "" {
		h.Set("Content-Range", value)
	}
	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		w.WriteHeader(resp.StatusCode)
		return errInvalidDownloadRange
	}
	h.Set("Content-Type", "video/mp4")
	h.Set("Content-Disposition", `attachment; filename="tracktalk-video.mp4"`)
	if value := resp.Header.Get("Content-Length"); value != "" {
		h.Set("Content-Length", value)
	}
	w.WriteHeader(resp.StatusCode)
	n, err := io.Copy(w, io.LimitReader(resp.Body, cloudinary.MaxVideoBytes))
	if err == nil && resp.ContentLength >= 0 && n != resp.ContentLength {
		return io.ErrUnexpectedEOF
	}
	return err
}
