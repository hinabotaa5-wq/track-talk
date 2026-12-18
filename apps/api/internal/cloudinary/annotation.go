package cloudinary

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
)

// 注釈写真（本体 #2052）。コーチが選手動画のフレームに描き込んだ静止画で、選手の体が写るので添削の動画と同じく
// 非公開（type=authenticated）の image に置き、署名付き URL でだけ配信する。ブラウザから直接は上げさせず、
// API が中身を確かめて JPEG に書き直してから（メタデータを落としてから）サーバーから上げる。
const (
	AnnotationFolder = "track-talk-coaching-annotation"
	// AnnotationMaxSide は注釈写真の長辺の上限（px）。保存前に縮める写真（ImageIncoming）の 2048px と揃える。
	AnnotationMaxSide = 2048
	// AnnotationMaxBytes は API が受け取る注釈写真の大きさの上限。Canvas の書き出し（長辺 1600px 前後の JPEG）は
	// 1MB 前後なので、余裕をもって 5MB にする（写真の上限 MaxImageBytes 10MB より小さい）。
	AnnotationMaxBytes = 5 << 20
	// annotationDelivery は配信の変換。保存した JPEG を長辺 2048px 以内のまま配信する。
	annotationDelivery = "c_limit,w_2048,h_2048"
	annotationExt      = "jpg"
	annotationTimeout  = 30 * time.Second
)

func NewAnnotationPublicID() string {
	return AnnotationFolder + "/" + uuid.NewString()
}

func ValidAnnotationPublicID(publicID string) bool {
	rest, ok := strings.CutPrefix(publicID, AnnotationFolder+"/")
	if !ok || strings.Contains(rest, "/") {
		return false
	}
	_, err := uuid.Parse(rest)
	return err == nil
}

// UploadAnnotation は、API が確かめて書き直した JPEG を非公開で Cloudinary に上げる。
// 署名には public_id・timestamp・type を含めるので、公開の配信に書き換えられない。
func (c Client) UploadAnnotation(ctx context.Context, publicID string, jpeg []byte) error {
	if !c.Configured() {
		return ErrNotConfigured
	}
	if !ValidAnnotationPublicID(publicID) {
		return ErrInvalid
	}
	if len(jpeg) == 0 || len(jpeg) > AnnotationMaxBytes {
		return ErrTooLarge
	}
	params := map[string]string{
		"public_id": publicID,
		"timestamp": fmt.Sprintf("%d", c.now().Unix()),
		"type":      CoachingVideoType,
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for k, v := range params {
		if err := form.WriteField(k, v); err != nil {
			return ErrUnavailable
		}
	}
	if err := form.WriteField("signature", Sign(params, c.Secret)); err != nil {
		return ErrUnavailable
	}
	if err := form.WriteField("api_key", c.Key); err != nil {
		return ErrUnavailable
	}
	part, err := form.CreateFormFile("file", "annotation.jpg")
	if err != nil {
		return ErrUnavailable
	}
	if _, err := part.Write(jpeg); err != nil {
		return ErrUnavailable
	}
	if err := form.Close(); err != nil {
		return ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, annotationTimeout)
	defer cancel()
	endpoint := c.base() + "/v1_1/" + url.PathEscape(c.Cloud) + "/image/upload"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &body)
	if err != nil {
		return ErrUnavailable
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: annotationTimeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return ErrUnavailable
	}
	defer resp.Body.Close()
	var result struct {
		PublicID string `json:"public_id"`
		Type     string `json:"type"`
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		return fmt.Errorf("%w: upload annotation (%d)", ErrUnavailable, resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil {
		return ErrUnavailable
	}
	if result.PublicID != publicID || result.Type != CoachingVideoType {
		return fmt.Errorf("%w: upload annotation returned another asset", ErrUnavailable)
	}
	return nil
}

// AnnotationURL は注釈写真の署名付き URL を返す。トークン認証の鍵があれば期限付き（AuthTokenTTL）になる。
func (c Client) AnnotationURL(publicID string) string {
	if !ValidAnnotationPublicID(publicID) {
		return ""
	}
	return c.signedAuthenticatedURL("image", annotationDelivery, publicID, annotationExt)
}

// DeleteAnnotations は注釈写真を Cloudinary から消す。見つからないものは消えたものとして扱う。
func (c Client) DeleteAnnotations(ctx context.Context, publicIDs []string) error {
	if !c.Configured() || len(publicIDs) == 0 {
		return nil
	}
	for _, id := range publicIDs {
		if !ValidAnnotationPublicID(id) {
			return ErrInvalid
		}
	}
	return c.deleteResources(ctx, "image", CoachingVideoType, publicIDs)
}
