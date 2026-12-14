package cloudinary

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
)

// DeleteCoachingVideo records the outcome of one asset, including failures
// that the provider may report in the body of a successful HTTP response.
func (c Client) DeleteCoachingVideo(ctx context.Context, assetID string) error {
	if !c.Configured() {
		return ErrNotConfigured
	}
	if !ValidCoachingPublicID(assetID) {
		return ErrInvalid
	}
	values := url.Values{"invalidate": {"true"}, "public_ids[]": {assetID}}
	endpoint := c.base() + "/v1_1/" + url.PathEscape(c.Cloud) + "/resources/video/" + CoachingVideoType + "?" + values.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, endpoint, nil)
	if err != nil {
		return ErrUnavailable
	}
	req.SetBasicAuth(c.Key, c.Secret)
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return ErrUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil
	}
	if resp.StatusCode != http.StatusOK {
		return ErrUnavailable
	}
	var result struct {
		Deleted map[string]string `json:"deleted"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil {
		return ErrUnavailable
	}
	switch result.Deleted[assetID] {
	case "deleted", "not_found":
		return nil
	}
	return ErrUnavailable
}
