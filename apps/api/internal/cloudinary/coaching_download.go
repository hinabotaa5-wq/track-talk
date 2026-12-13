package cloudinary

import (
	"context"
	"net/http"
	"strings"
	"time"
)

var coachingDownloadHTTP = &http.Client{
	Timeout: 2 * time.Minute,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// OpenCoachingDownload opens the same MP4 rendition that TrackTalk plays. The
// caller owns the body and must never pass the signed URL to the browser.
func (c Client) OpenCoachingDownload(ctx context.Context, assetID, byteRange string) (*http.Response, error) {
	if !ValidCoachingPublicID(assetID) {
		return nil, ErrInvalid
	}
	source := c.CoachingPlaybackURL(assetID)
	if source == "" {
		return nil, ErrNotConfigured
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return nil, ErrUnavailable
	}
	req.Header.Set("Accept", "video/mp4")
	req.Header.Set("Accept-Encoding", "identity")
	if byteRange != "" {
		req.Header.Set("Range", byteRange)
	}

	client := coachingDownloadHTTP
	if c.HTTP != nil {
		configured := *c.HTTP
		configured.CheckRedirect = coachingDownloadHTTP.CheckRedirect
		client = &configured
	}
	resp, err := client.Do(req)
	if err != nil {
		// http.Client errors can contain the signed delivery URL.
		return nil, ErrUnavailable
	}
	switch resp.StatusCode {
	case http.StatusOK, http.StatusPartialContent:
		contentType, _, _ := strings.Cut(resp.Header.Get("Content-Type"), ";")
		if contentType == "video/mp4" && resp.ContentLength <= MaxVideoBytes {
			return resp, nil
		}
	case http.StatusRequestedRangeNotSatisfiable:
		return resp, nil
	case http.StatusNotFound:
		resp.Body.Close()
		return nil, ErrNotFound
	}
	resp.Body.Close()
	return nil, ErrUnavailable
}
