package httpx

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

// 特集ページの証拠リンク・証拠画像と、コーチが選ぶ写真（本体 #1413）。
//   - 写真（最大4枚）はコーチ本人が PUT /v1/coach/me/photos で全置換する。配列順＝表示順。
//     運営も POST /v1/admin/coaching/coaches/{id}/photos で同じく全置換できる（本体 #1456、初期設定用）。
//     どちらが設定した写真も、もう一方から差し替え・削除できる（所有の区別はない）。
//   - 証拠リンク・証拠画像は運営だけが POST /v1/admin/coaching/coaches/{id}/proof で設定する。
//     コーチ本人の応募・プロフィール更新の経路は proof 系の項目を受け取らない（リクエストに混ぜても変わらない）。
// 表示は特集ページだけ。証拠画像は公式ページのスクリーンショット（横長・文字入り）なので、顔写真の
// 正方形の切り抜き（AvatarURL）ではなく、縦横比を保つ ImageURL で配信する（全画面で文字が読めるように）。

// maxCoachProfilePhotos は、コーチが選べる写真の上限。証拠画像と合わせて特集ページの写真列は最大5枚。
const maxCoachProfilePhotos = 4

// maxCoachProofURLLength は、証拠リンクの長さの上限（SNS・ホームページ欄の各項目と同じ300文字）。
const maxCoachProofURLLength = 300

// coachGalleryImageURL は、写真列（証拠画像・コーチが選んだ写真）の画像 URL。未設定なら空。
func (s *Server) coachGalleryImageURL(publicID *string) string {
	if publicID == nil || *publicID == "" {
		return ""
	}
	return s.cloud.ImageURL(*publicID)
}

// coachGalleryImageURLs は、コーチが選んだ写真の URL を並び順のまま返す。無ければ空の配列。
func (s *Server) coachGalleryImageURLs(ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		id := id
		if u := s.coachGalleryImageURL(&id); u != "" {
			out = append(out, u)
		}
	}
	return out
}

type coachProfilePhotosReq struct {
	PhotoPublicIDs *[]string `json:"photo_public_ids"`
}

// setCoachProfilePhotos は、応募中か承認済みのコーチが選んだ写真（最大4枚）を全置換する（本体 #1413）。
// 写真は /v1/uploads/image で先に上げておく。新しく加える写真は setCoachPhoto と同じく
// 形式・自分宛てに発行されたか・Cloudinary に届いているか、の3点を確かめる。
// いま登録済みの写真はそのときに確かめ済みなので、並びに残すだけなら確かめ直さない。
// 外れた写真は、他で使っていなければ Cloudinary から消す（setCoachPhoto の差し替えと同じ）。
func (s *Server) setCoachProfilePhotos(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	ids, ok := coachProfilePhotoIDs(w, r)
	if !ok {
		return
	}
	current, err := s.q.GetCoachProfile(r.Context(), p.ID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && current.Status != "pending" && current.Status != "approved") {
		Error(w, http.StatusConflict, "conflict", "コーチ登録をしてから写真を登録してください")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	for _, id := range ids {
		if slices.Contains(current.ProfilePhotoPublicIds, id) {
			continue
		}
		if !s.uploadIssuedToMe(w, r, p.ID, id, "photo_public_ids", "写真") {
			return
		}
		if err := s.cloud.ImageReady(r.Context(), id); err != nil {
			s.purgeRejectedUpload(err, "image", id)
			writeAssetReadyError(w, err, "写真")
			return
		}
	}
	old, err := s.q.SetCoachProfilePhotos(r.Context(), db.SetCoachProfilePhotosParams{PhotoPublicIds: ids, ProfileID: p.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusConflict, "conflict", "コーチ登録をしてから写真を登録してください")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	// 外れた写真が他人の投稿などで使われていたら消さない（deleteUnusedMedia が使用中を除く）。
	if removed := unused(old, ids); len(removed) > 0 {
		s.deleteUnusedMedia(r.Context(), postMedia{Images: removed})
	}
	c, err := s.q.GetCoachProfile(r.Context(), p.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"application": s.coachProfileJSON(c)})
}

// coachProfilePhotoIDs は、写真の全置換のリクエストを読み、並びを確かめる（コーチ側・運営側で共通の検証）。
// 問題があればエラー応答を書いて ok=false を返す。
func coachProfilePhotoIDs(w http.ResponseWriter, r *http.Request) ([]string, bool) {
	var req coachProfilePhotosReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return nil, false
	}
	if req.PhotoPublicIDs == nil {
		FieldError(w, map[string]string{"photo_public_ids": "写真を指定してください"})
		return nil, false
	}
	ids := make([]string, 0, len(*req.PhotoPublicIDs))
	for _, raw := range *req.PhotoPublicIDs {
		ids = append(ids, strings.TrimSpace(raw))
	}
	if len(ids) > maxCoachProfilePhotos {
		FieldError(w, map[string]string{"photo_public_ids": "写真は4枚まで登録できます"})
		return nil, false
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if e := ImagePublicID(id); e != "" {
			FieldError(w, map[string]string{"photo_public_ids": e})
			return nil, false
		}
		if seen[id] {
			FieldError(w, map[string]string{"photo_public_ids": "同じ写真が重なっています"})
			return nil, false
		}
		seen[id] = true
	}
	return ids, true
}

// setCoachProfilePhotosAdmin は、運営がコーチの写真（最大4枚）を全置換する（本体 #1456）。
// 検証・文言はコーチ側の setCoachProfilePhotos と同じ。状態は問わない（setCoachProof と同じく、
// 承認前のコーチにも先に設定でき、停止中・登録終了でも運営は触れる）。
// 新しく加える写真だけ、運営者本人宛てに発行されたか・Cloudinary に届いているかを確かめる（証拠画像と同じ）。
// 既に並んでいる写真は確かめ直さない。変更前後は admin_actions に coach.photos として残す。
func (s *Server) setCoachProfilePhotosAdmin(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	ids, ok := coachProfilePhotoIDs(w, r)
	if !ok {
		return
	}
	current, err := s.q.GetCoachProfile(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "not_found", "コーチが見つかりません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	for _, pid := range ids {
		if slices.Contains(current.ProfilePhotoPublicIds, pid) {
			continue
		}
		if !s.uploadIssuedToMe(w, r, admin.ID, pid, "photo_public_ids", "写真") {
			return
		}
		if err := s.cloud.ImageReady(r.Context(), pid); err != nil {
			s.purgeRejectedUpload(err, "image", pid)
			writeAssetReadyError(w, err, "写真")
			return
		}
	}
	var old []string
	c, err := s.withAdminCoachTx(r, admin.ID, "coach.photos", id, func(q *db.Queries) (db.CoachProfile, error) {
		// 前の並びは行ロックを取った後の更新で返る値を使う（上の読み取りとの間に変わっていても、外れる写真を取り違えない）。
		prev, err := q.SetCoachProfilePhotosAdmin(r.Context(), db.SetCoachProfilePhotosAdminParams{PhotoPublicIds: ids, ProfileID: id})
		if err != nil {
			return db.CoachProfile{}, err
		}
		old = prev
		return q.GetCoachProfile(r.Context(), id)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "not_found", "コーチが見つかりません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	// 外れた写真が他で使われていたら消さない（deleteUnusedMedia が使用中を除く）。
	if removed := unused(old, ids); len(removed) > 0 {
		s.deleteUnusedMedia(r.Context(), postMedia{Images: removed})
	}
	JSON(w, http.StatusOK, map[string]any{"application": s.coachProfileJSON(c)})
}

// coachProofURLError は、証拠リンクを確かめる。http/https でホストがあり、userinfo の無い URL だけ許す
// （coachSnsSchemeError と同じ条件。証拠リンクは URL 以外のテキストを許さない）。問題がなければ空文字。
func coachProofURLError(v string) string {
	const schemeErr = "証拠リンクは http:// または https:// で始まる URL を入力してください"
	if utf8.RuneCountInString(v) > maxCoachProofURLLength {
		return "証拠リンクは300文字以内で入力してください"
	}
	if strings.ContainsAny(v, " \t\n\r\x00") {
		return schemeErr
	}
	u, err := url.Parse(v)
	if err != nil {
		return schemeErr
	}
	if !strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https") {
		return schemeErr
	}
	if u.Host == "" || u.User != nil {
		return schemeErr
	}
	return ""
}

// rawOptionalString は、生の JSON の値を任意の文字列として読む。無い・null・空白だけなら nil。
// 文字列でなければ ok=false。
func rawOptionalString(raw map[string]json.RawMessage, key string) (*string, bool) {
	v, present := raw[key]
	if !present || string(v) == "null" {
		return nil, true
	}
	var s string
	if err := json.Unmarshal(v, &s); err != nil {
		return nil, false
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, true
	}
	return &s, true
}

// setCoachProof は、運営がコーチの証拠リンク・証拠画像を設定・解除する（本体 #1413）。
// setCoachFeatured と同じ形（requireAdmin、生の JSON、フィールドエラー、変更前後を admin_actions に残す）。
// 本文の2項目はどちらも全置換で、空文字・null・省略は解除。状態は問わない（承認前のコーチにも先に設定できる）。
// 証拠画像は /v1/uploads/image で運営者本人が先に上げておく。新しい画像は setCoachPhoto と同じ3点
// （形式・運営者本人宛てに発行されたか・Cloudinary に届いているか）を確かめ、外れた画像は使っていなければ消す。
func (s *Server) setCoachProof(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	var raw map[string]json.RawMessage
	if err := DecodeJSON(r, &raw); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	fields := map[string]string{}
	proofURL, ok := rawOptionalString(raw, "proof_url")
	if !ok {
		fields["proof_url"] = "証拠リンクは文字列で指定してください"
	} else if proofURL != nil {
		if e := coachProofURLError(*proofURL); e != "" {
			fields["proof_url"] = e
		}
	}
	imageID, ok := rawOptionalString(raw, "proof_image_public_id")
	if !ok {
		fields["proof_image_public_id"] = "写真IDが不正です"
	} else if imageID != nil {
		if e := ImagePublicID(*imageID); e != "" {
			fields["proof_image_public_id"] = e
		}
	}
	if len(fields) > 0 {
		FieldError(w, fields)
		return
	}
	current, err := s.q.GetCoachProfile(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "not_found", "コーチが見つかりません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	if imageID != nil && (current.ProofImagePublicID == nil || *current.ProofImagePublicID != *imageID) {
		if !s.uploadIssuedToMe(w, r, admin.ID, *imageID, "proof_image_public_id", "証拠画像") {
			return
		}
		if err := s.cloud.ImageReady(r.Context(), *imageID); err != nil {
			s.purgeRejectedUpload(err, "image", *imageID)
			writeAssetReadyError(w, err, "証拠画像")
			return
		}
	}
	var oldImage *string
	c, err := s.withAdminCoachTx(r, admin.ID, "coach.proof", id, func(q *db.Queries) (db.CoachProfile, error) {
		// 変更前の画像は行ロックを取った後に読み直す（上の読み取りとの間に変わっていても、外れる画像を取り違えない）。
		before, err := q.GetCoachProfile(r.Context(), id)
		if err != nil {
			return db.CoachProfile{}, err
		}
		oldImage = before.ProofImagePublicID
		return q.SetCoachProof(r.Context(), db.SetCoachProofParams{ProofUrl: proofURL, ProofImagePublicID: imageID, ProfileID: id})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "not_found", "コーチが見つかりません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	if oldImage != nil && (imageID == nil || *oldImage != *imageID) {
		s.deleteUnusedMedia(r.Context(), postMedia{Images: []string{*oldImage}})
	}
	JSON(w, http.StatusOK, map[string]any{"application": s.coachProfileJSON(c)})
}
