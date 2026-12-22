package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/coachonboarding"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/push"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// コーチの担当種目。アプリ内の種目(appEvents)と同じ。並びは画面に出す順。
var coachEvents = func() []string {
	out := make([]string, 0, len(appEvents))
	for _, event := range appEvents {
		out = append(out, event.Code)
	}
	return out
}()

func validCoachTier(tier string) bool {
	return tier == "coach"
}

// bestRecordDisplay は、記録ピルの表示モードの任意項目（本体 #1191）。
// 'best_record' = 従来どおり記録を表示、'active_coach' = 記録の代わりに「現役コーチ」タグを表示。
// 省略（未指定）と空文字は既定の 'best_record'。null の明示は JSON の時点で弾く（§7 の検証項目）。
type bestRecordDisplay struct {
	set   bool
	value string
}

func (d *bestRecordDisplay) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		return errors.New("best_record_display must not be null")
	}
	var v string
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	d.set = true
	d.value = v
	return nil
}

// resolved は、検証済みの表示モードを返す。不正値ならフィールドエラーの文言を返す。
func (d bestRecordDisplay) resolved() (string, string) {
	v := strings.TrimSpace(d.value)
	if v == "" {
		return "best_record", ""
	}
	if v == "best_record" || v == "active_coach" {
		return v, ""
	}
	return "", "記録の表示方法が不正です"
}

func validCoachStatus(status string) bool {
	switch status {
	case "pending", "approved", "rejected", "suspended", "withdrawn", "ended":
		return true
	}
	return false
}

// normalizeCoachEvents は、重複を除いて画面と同じ順に並べ直す。知らない値があれば false。
func normalizeCoachEvents(events []string) ([]string, bool) {
	picked := map[string]bool{}
	for _, e := range events {
		picked[e] = true
	}
	out := make([]string, 0, len(picked))
	for _, g := range coachEvents {
		if picked[g] {
			out = append(out, g)
			delete(picked, g)
		}
	}
	return out, len(picked) == 0
}

func coachTextError(label, value string, max int) string {
	n := utf8.RuneCountInString(value)
	if n == 0 {
		return label + "を入力してください"
	}
	if n > max {
		return label + "は" + strconv.Itoa(max) + "文字以内で入力してください"
	}
	return ""
}

// coachPublicTextError は、コーチ一覧で誰でも見る欄を確かめる。coachTextError に加えて、連絡先を書かせない。
func coachPublicTextError(label, value string, max int) string {
	if e := coachTextError(label, value, max); e != "" {
		return e
	}
	if looksLikeContact(value) {
		return "URL・メールアドレス・電話番号・SNS の ID など、連絡先らしきものは書けません"
	}
	return ""
}

func (s *Server) coachProfileJSON(c db.CoachProfile) map[string]any {
	return map[string]any{
		"name":          c.Name,
		"tier":          c.Tier,
		"events":        c.Events,
		"service_types": nonNilStrings(c.ServiceTypes),
		"best_record":   c.BestRecord,
		// 記録ピルの表示モード（本体 #1191）。キーは常に出す。
		"best_record_display": c.BestRecordDisplay,
		// 特集の指定と並び順（本体 #1193）。運営が読み戻すために返す。公開側には出さない。
		"is_featured": c.IsFeatured,
		// テスト用フラグ（#1814）。運営が読み戻すために返す。公開側には出さない。
		"is_test":        c.IsTest,
		"featured_order": c.FeaturedOrder,
		"achievements":   c.Achievements,
		"years":          c.Years,
		"sns_urls":       nonNilStrings(c.SnsUrls),
		"hitokoto":       c.Hitokoto,
		"status":         c.Status,
		"applied_at":     c.AppliedAt,
		"reviewed_at":    c.ReviewedAt,
		"on_duty":        c.OnDuty,
		// 実際に申込みを受け付けているか（本体 #2101）。受付ONでも国内・口座未登録なら申込みは受け付けていない。
		// テスト用コーチは口座未登録でも運営の申込みテストを受け付ける。表示はこの値に合わせる。
		"accepting":      c.Status == "approved" && c.OnDuty && (s.payoutsReady(c) || c.IsTest),
		"daily_cap":      c.DailyCap,
		"capacity_limit": c.CapacityLimit,
		// コーチの国（本体 #932）。運営が設定する。コーチ本人は読み取りのみ。
		"country_code": c.CountryCode,
		// 名前のカタカナ読み（本体 #1888）。運営が設定する。コーチ本人は読み取りのみ。未設定は空文字。
		"name_kana": c.NameKana,
		"photo_url": s.coachPhotoURL(c.PhotoPublicID),
		// いまの版のパーソナル指導の誓約をしたか。
		"pledged": pledged(c), "pledged_current": pledgedCurrent(c), "pledge_version": c.PledgeVersion,
		// 報酬の受け取り口座（Stripe）の登録が済み、受付やパーソナル指導の承諾ができるか。
		"payouts_ready": s.payoutsReady(c),
		// 運営が Wise 口座の登録名を確認した時刻（本体 #1155）。未確認は null。運営が設定状態を読み戻すために返す。
		"wise_identity_verified_at": c.WiseIdentityVerifiedAt,
		// コーチが選んだ写真（最大4枚、本体 #1413）。編集画面が現状を出すために、ID と URL を同じ並びで返す。
		"profile_photo_public_ids": nonNilStrings(c.ProfilePhotoPublicIds),
		"profile_photo_urls":       s.coachGalleryImageURLs(c.ProfilePhotoPublicIds),
		// 証拠リンク・証拠画像（本体 #1413）。運営だけが設定し、コーチ本人は読み取りのみ（変更の経路はない）。
		"proof_url":       derefString(c.ProofUrl),
		"proof_image_url": s.coachGalleryImageURL(c.ProofImagePublicID),
	}
}

// coachPhotoURL は、コーチの顔写真の URL。登録していなければ空。
func (s *Server) coachPhotoURL(publicID *string) string {
	if publicID == nil {
		return ""
	}
	return s.cloud.AvatarURL(*publicID)
}

type coachPhotoReq struct {
	PhotoPublicID string `json:"photo_public_id"`
}

// setCoachPhoto は、応募中か承認済みのコーチの顔写真を差し替える。写真は /v1/uploads/image で先に上げておく。
func (s *Server) setCoachPhoto(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	var req coachPhotoReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	id := strings.TrimSpace(req.PhotoPublicID)
	if e := ImagePublicID(id); e != "" {
		FieldError(w, map[string]string{"photo_public_id": e})
		return
	}
	if !s.uploadIssuedToMe(w, r, p.ID, id, "photo_public_id", "写真") {
		return
	}
	if err := s.cloud.ImageReady(r.Context(), id); err != nil {
		s.purgeRejectedUpload(err, "image", id)
		writeAssetReadyError(w, err, "写真")
		return
	}
	old, err := s.q.SetCoachPhoto(r.Context(), db.SetCoachPhotoParams{PhotoPublicID: id, ProfileID: p.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusConflict, "conflict", "コーチ登録をしてから写真を登録してください")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	// 前の写真が他人の投稿などの写真だったら消さない（他人の写真の ID を登録してから差し替える手を防ぐ）。
	if old != nil && *old != id {
		s.deleteUnusedMedia(r.Context(), postMedia{Images: []string{*old}})
	}
	c, err := s.q.GetCoachProfile(r.Context(), p.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"application": s.coachProfileJSON(c)})
}

// coachMe は自分の応募を返す。まだ応募していなければ application は null。
// completed_review_count は本人が今までに返却した1回プランの依頼の数（本人の画面に出すだけで、他には使わない）。
func (s *Server) coachMe(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	w, read := s.coachingReadOnSuccess(w, r, p.ID, "coach", nil, "/coach", "/coach/apply", "/coach/reviewing")
	defer read()
	c, err := s.q.GetCoachProfile(r.Context(), p.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		JSON(w, http.StatusOK, map[string]any{"application": nil, "completed_review_count": 0})
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	rating, err := s.q.GetCoachRatingSummary(r.Context(), p.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	completed, err := s.q.CountCoachReturnedReviews(r.Context(), &p.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{
		"application":            s.coachProfileJSON(c),
		"completed_review_count": completed,
		"rating": map[string]any{
			"count":   rating.Count,
			"average": rating.Average,
			// 評価制度は廃止。除外は行わないため常に false（形状は後方互換のため維持）。
			"paused": false,
		},
	})
}

type coachApplicationReq struct {
	Name       *string  `json:"name"`
	Tier       string   `json:"tier"`
	Events     []string `json:"events"`
	BestRecord string   `json:"best_record"`
	// 記録ピルの表示モード（任意、本体 #1191）。省略時は 'best_record'。
	BestRecordDisplay bestRecordDisplay `json:"best_record_display"`
	Achievements      string            `json:"achievements"`
	Years             *int              `json:"years"`
	SnsUrls           []string          `json:"sns_urls"`
	Hitokoto          string            `json:"hitokoto"`
	// 希望価格（任意、円）。運営が承認したものが初期価格になる（本体 #1052）。
	DesiredStandardPriceYen *int64 `json:"desired_standard_price_yen"`
	DesiredPremiumPriceYen  *int64 `json:"desired_premium_price_yen"`
}

// normalizeCoachSnsEntries は、SNS・ホームページ欄の空行と重複を除く。
// URL 形式の入力は http/https だけ許可する（表示側のリンク判定と揃えるための入力チェック）。
// URL・ドメインは主要 SNS のものだけ許可する（本体 #2184、coachSnsHostError）。
// keep は、いま保存されている値。保存済みの値と同じ項目は、許可外のドメインでもそのまま残せる（勝手に削除しない）。
func normalizeCoachSnsEntries(entries []string, keep ...string) ([]string, string) {
	out := make([]string, 0, len(entries))
	seen := map[string]bool{}
	for _, raw := range entries {
		v := strings.TrimSpace(raw)
		if v == "" || seen[v] {
			continue
		}
		if len(out) >= 3 {
			return nil, "SNS・ホームページは3件まで入力できます"
		}
		if e := coachTextError("SNS・ホームページの各項目", v, 300); e != "" {
			return nil, e
		}
		if strings.ContainsRune(v, 0) {
			return nil, "SNS・ホームページに使用できない文字が含まれています"
		}
		if e := coachSnsSchemeError(v); e != "" {
			return nil, e
		}
		if e := coachSnsHostError(v); e != "" && !slices.Contains(keep, v) {
			return nil, e
		}
		seen[v] = true
		out = append(out, v)
	}
	if len(out) == 0 {
		return nil, "SNS・ホームページを1件以上入力してください"
	}
	return out, ""
}

// coachSnsSchemeError は、URL 形式の入力の scheme を確かめる。
// 空白を含む入力・scheme が無い入力・ドメインとポートらしいテキストは
// URL 形式とみなさず許可する。http/https はホストと userinfo を確かめ、
// それ以外の scheme はすべて断る。問題がなければ空文字を返す。
func coachSnsSchemeError(v string) string {
	const schemeErr = "SNS・ホームページの URL は http:// または https:// で始まるものだけ入力できます"
	if strings.ContainsAny(v, " \t\n\r") {
		return ""
	}
	u, err := url.Parse(v)
	if err != nil || u.Scheme == "" {
		return ""
	}
	if strings.Contains(u.Scheme, ".") {
		return ""
	}
	if strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https") {
		if u.Host == "" || u.User != nil {
			return schemeErr
		}
		return ""
	}
	return schemeErr
}

// coachSnsAllowedHosts は、SNS 欄に入力できる URL・ドメインのホスト（本体 #2184）。
// コーチ詳細の表示（apps/web/components/coach-sns-entry.tsx の platformPatterns）でブランド表示する8サービスと同じ範囲。
var coachSnsAllowedHosts = map[string]bool{
	"instagram.com": true, "www.instagram.com": true, "m.instagram.com": true,
	"x.com": true, "www.x.com": true,
	"twitter.com": true, "www.twitter.com": true,
	"youtube.com": true, "www.youtube.com": true, "m.youtube.com": true, "youtu.be": true,
	"tiktok.com": true, "www.tiktok.com": true,
	"facebook.com": true, "www.facebook.com": true,
	"line.me":  true,
	"note.com": true, "www.note.com": true,
	"threads.com": true, "www.threads.com": true, "threads.net": true, "www.threads.net": true,
}

const coachSnsHostErr = "SNS・ホームページの URL は Instagram・X・YouTube・TikTok・Facebook・LINE・note・Threads のものだけ入力できます"

// coachSnsTokenTrim は、文中の URL の末尾に付いた句読点・閉じ括弧（表示側の判定と同じ）。
const coachSnsTokenTrim = "。、）」』】).,;:!?"

// coachSnsHostError は、項目の中の URL（http/https）とドメインらしい文字列が、すべて許可した SNS のものかを確かめる。
// 「Instagram https://…」のような接頭辞つきの値も、中の URL で判定する（表示側はその URL をリンクにするため）。
// URL・ドメインを含まない文字列（アカウント名・@ID・「所属クラブの公式アカウント」など）は従来どおり許可する。
func coachSnsHostError(v string) string {
	// 表示側（snsLabel）は文中の最初の http(s):// をリンクにする。ここでは文中の URL をすべて確かめる。
	for _, m := range coachSnsURLPattern.FindAllString(v, -1) {
		u, err := url.Parse(strings.TrimRight(m, coachSnsTokenTrim))
		if err != nil || u.User != nil || u.Port() != "" || !coachSnsAllowedHosts[strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")] {
			return coachSnsHostErr
		}
	}
	rest := coachSnsURLPattern.ReplaceAllString(v, " ")
	for _, token := range strings.Fields(rest) {
		token = strings.Trim(token, coachSnsTokenTrim+"（「『【(")
		if token == "" || strings.HasPrefix(token, "@") {
			continue
		}
		if strings.Contains(token, "://") {
			return coachSnsHostErr
		}
		u, err := url.Parse("https://" + token)
		if err != nil {
			continue
		}
		host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
		if !coachSnsLooksLikeDomain(host) {
			continue
		}
		if u.User != nil || u.Port() != "" || !coachSnsAllowedHosts[host] {
			return coachSnsHostErr
		}
	}
	return ""
}

// coachSnsURLPattern は、文中の http(s) URL（表示側の snsLabel と同じ形）。
var coachSnsURLPattern = regexp.MustCompile(`(?i)https?://\S+`)

// coachSnsLooksLikeDomain は、scheme の無い文字列のホスト部分がドメインらしいか（最後のラベルが2文字以上の英字）。
// 記録（10.52）や略記（No.1）はドメインとみなさない。
func coachSnsLooksLikeDomain(host string) bool {
	i := strings.LastIndex(host, ".")
	if i <= 0 || i == len(host)-1 {
		return false
	}
	tld := host[i+1:]
	if len(tld) < 2 {
		return false
	}
	for _, r := range tld {
		if r < 'a' || r > 'z' {
			return false
		}
	}
	return true
}

// normalizeCoachHitokoto は、ひとこと専用欄（本体 #649）を確かめる。
// 任意の1行・100文字以内で、空欄のまま保存できる。連絡先らしきものは書けない。
func normalizeCoachHitokoto(raw string) (string, string) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", ""
	}
	if utf8.RuneCountInString(v) > 100 {
		return "", "ひとことは100文字以内で入力してください"
	}
	if strings.ContainsRune(v, '\n') || strings.ContainsRune(v, '\r') {
		return "", "ひとことは1行で入力してください"
	}
	if strings.ContainsRune(v, 0) {
		return "", "ひとことに使用できない文字が含まれています"
	}
	if looksLikeContact(v) {
		return "", "URL・メールアドレス・電話番号・SNS の ID など、連絡先らしきものは書けません"
	}
	return v, ""
}

// coachSelfApplicationsOpen は、プロフィールを入力する自力応募を受け付けるかどうか。
// コーチ登録は招待コード（POST /v1/coach/invite）だけにしたので閉じている（本体 #1202、運営者決定 2026-12-04）。
const coachSelfApplicationsOpen = false

// submitCoachApplication は、自力応募の受け口。本体 #1202 で閉じ、ログイン済みなら検証や DB 書き込みの前に 409 を返す。
// 旧クライアントに 404 ではなく明示的な理由を返すため、ルートは残す。
func (s *Server) submitCoachApplication(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	if !coachSelfApplicationsOpen {
		Error(w, http.StatusConflict, "coach_applications_closed", "コーチ登録は招待コードからのみ受け付けています")
		return
	}
	c, wantedPrices, ok := saveCoachApplication(w, r, s.pool, p.ID)
	if !ok {
		return
	}
	s.notifyCoachApplication(r.Context(), p.ID.String(), c.Name, c.Tier, c.Events,
		desiredPriceLines(wantedPrices, nil), c.AppliedAt)
	JSON(w, http.StatusOK, map[string]any{"application": s.coachProfileJSON(c)})
}

// saveCoachApplication は、自力応募の従来の検証と保存。本体 #1202 で入口を閉じたので本番からは到達しないが、
// 再開に備えて削除しない。テストはこれでコーチの応募（pending）を作る（export_test.go）。
// 失敗したら応答を書いて false を返す。
func saveCoachApplication(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool, profileID uuid.UUID) (db.CoachProfile, map[string]*int64, bool) {
	var req coachApplicationReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return db.CoachProfile{}, nil, false
	}
	name := ""
	if req.Name != nil {
		name = strings.TrimSpace(*req.Name)
	}
	req.BestRecord = strings.TrimSpace(req.BestRecord)
	req.Achievements = strings.TrimSpace(req.Achievements)
	fields := map[string]string{}
	if e := coachPublicTextError("名前", name, 80); e != "" {
		fields["name"] = e
	}
	if !validCoachTier(req.Tier) {
		fields["tier"] = "応募する枠を選んでください"
	}
	events, known := normalizeCoachEvents(req.Events)
	if !known || len(events) == 0 {
		fields["events"] = "担当種目を1つ以上選んでください"
	}
	if e := coachPublicTextError("記録", req.BestRecord, 200); e != "" {
		fields["best_record"] = e
	}
	display, displayError := req.BestRecordDisplay.resolved()
	if displayError != "" {
		fields["best_record_display"] = displayError
	}
	if e := coachPublicTextError("成績や指導経験", req.Achievements, 500); e != "" {
		fields["achievements"] = e
	}
	snsEntries, snsError := normalizeCoachSnsEntries(req.SnsUrls)
	if snsError != "" {
		fields["sns_urls"] = snsError
	}
	hitokoto, hitokotoError := normalizeCoachHitokoto(req.Hitokoto)
	if hitokotoError != "" {
		fields["hitokoto"] = hitokotoError
	}
	if req.Years == nil {
		years := 0
		req.Years = &years
	}
	if *req.Years < 0 || *req.Years > 60 {
		fields["years"] = "競技年数は0〜60年で入力してください"
	}
	wantedPrices := map[string]*int64{
		coachPlanStandard: parseCoachApplicationPrice(fields, "desired_standard_price_yen", req.DesiredStandardPriceYen),
		coachPlanPremium:  parseCoachApplicationPrice(fields, "desired_premium_price_yen", req.DesiredPremiumPriceYen),
	}
	if len(fields) > 0 {
		FieldError(w, fields)
		return db.CoachProfile{}, nil, false
	}
	var c db.CoachProfile
	err := pgx.BeginFunc(r.Context(), pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		var err error
		c, err = q.SubmitCoachApplication(r.Context(), db.SubmitCoachApplicationParams{
			ProfileID:         profileID,
			Name:              name,
			Tier:              req.Tier,
			Events:            events,
			BestRecord:        req.BestRecord,
			BestRecordDisplay: display,
			Achievements:      req.Achievements,
			Years:             int16(*req.Years),
			SnsUrls:           snsEntries,
			Hitokoto:          hitokoto,
		})
		if err != nil {
			return err
		}
		// 希望価格は承認待ちの価格申請として残し、運営の価格申請の一覧で承認する。
		return recordCoachApplicationPrices(r.Context(), q, profileID, wantedPrices)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusConflict, "conflict", "登録が完了しているため、登録内容は変えられません")
		return db.CoachProfile{}, nil, false
	}
	if err != nil {
		MapDBError(w, err)
		return db.CoachProfile{}, nil, false
	}
	return c, wantedPrices, true
}

type coachProfileUpdateReq struct {
	Name       *string  `json:"name"`
	Events     []string `json:"events"`
	BestRecord string   `json:"best_record"`
	// 記録ピルの表示モード（任意、本体 #1191）。省略時は 'best_record'。
	BestRecordDisplay bestRecordDisplay `json:"best_record_display"`
	Achievements      string            `json:"achievements"`
	SnsUrls           []string          `json:"sns_urls"`
	Hitokoto          *string           `json:"hitokoto"`
}

// changedCoachProfileFields は、自己編集で実際に変わった項目の名前を返す。運営者通知の本文に入れる。
func changedCoachProfileFields(before, after db.CoachProfile) []string {
	var out []string
	if before.Name != after.Name {
		out = append(out, "名前")
	}
	if !slices.Equal(before.Events, after.Events) {
		out = append(out, "担当種目")
	}
	if before.BestRecord != after.BestRecord {
		out = append(out, "記録")
	}
	if before.BestRecordDisplay != after.BestRecordDisplay {
		out = append(out, "記録の表示")
	}
	if before.Achievements != after.Achievements {
		out = append(out, "成績や指導経験")
	}
	if !slices.Equal(before.SnsUrls, after.SnsUrls) {
		out = append(out, "SNS・ホームページ")
	}
	if before.Hitokoto != after.Hitokoto {
		out = append(out, "ひとこと")
	}
	return out
}

// updateCoachProfile は、承認済みのコーチが自分のプロフィールを変える（本体 #649）。
// 即時反映で、再審査には回さない。status・applied_at・reviewed_at は変えない。tier と years は対象外。
func (s *Server) updateCoachProfile(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	var req coachProfileUpdateReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	current, err := s.q.GetCoachProfile(r.Context(), p.ID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && current.Status != "approved") {
		Error(w, http.StatusForbidden, "forbidden", "承認されたコーチだけがプロフィールを変更できます")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	name := current.Name
	if req.Name != nil {
		name = strings.TrimSpace(*req.Name)
	}
	hitokotoRaw := current.Hitokoto
	if req.Hitokoto != nil {
		hitokotoRaw = *req.Hitokoto
	}
	req.BestRecord = strings.TrimSpace(req.BestRecord)
	req.Achievements = strings.TrimSpace(req.Achievements)
	fields := map[string]string{}
	if e := coachPublicTextError("名前", name, 80); e != "" {
		fields["name"] = e
	}
	events, known := normalizeCoachEvents(req.Events)
	if !known || len(events) == 0 {
		fields["events"] = "担当種目を1つ以上選んでください"
	}
	if e := coachPublicTextError("記録", req.BestRecord, 200); e != "" {
		fields["best_record"] = e
	}
	display, displayError := req.BestRecordDisplay.resolved()
	if displayError != "" {
		fields["best_record_display"] = displayError
	}
	if e := coachPublicTextError("成績や指導経験", req.Achievements, 500); e != "" {
		fields["achievements"] = e
	}
	// 保存済みの値は、許可外のドメインでもそのまま残せる（本体 #2184、勝手に削除しない）。
	snsEntries, snsError := normalizeCoachSnsEntries(req.SnsUrls, current.SnsUrls...)
	if snsError != "" {
		fields["sns_urls"] = snsError
	}
	hitokoto, hitokotoError := normalizeCoachHitokoto(hitokotoRaw)
	if hitokotoError != "" {
		fields["hitokoto"] = hitokotoError
	}
	if len(fields) > 0 {
		FieldError(w, fields)
		return
	}
	c, err := s.q.UpdateCoachProfile(r.Context(), db.UpdateCoachProfileParams{
		ProfileID:         p.ID,
		Name:              name,
		Events:            events,
		BestRecord:        req.BestRecord,
		BestRecordDisplay: display,
		Achievements:      req.Achievements,
		SnsUrls:           snsEntries,
		Hitokoto:          hitokoto,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusForbidden, "forbidden", "承認されたコーチだけがプロフィールを変更できます")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	if changed := changedCoachProfileFields(current, c); len(changed) > 0 {
		s.notifyCoachProfileUpdate(r.Context(), p.ID.String(), c.Name, changed, c.UpdatedAt)
	}
	// 英語訳は書き込み時に作る。失敗しても保存は成功扱い（fail-open、#824）。
	s.generateCoachProfileTranslationFor(r.Context(), p.ID)
	JSON(w, http.StatusOK, map[string]any{"application": s.coachProfileJSON(c)})
}

func (s *Server) listCoachApplications(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	status := r.URL.Query().Get("status")
	if status == "" {
		status = "pending"
	}
	if !validCoachStatus(status) {
		FieldError(w, map[string]string{"status": "状態が不正です"})
		return
	}
	page, per, offset := s.queryPage(r)
	total, err := s.q.CountCoachApplications(r.Context(), status)
	if err != nil {
		MapDBError(w, err)
		return
	}
	rows, err := s.q.ListCoachApplications(r.Context(), db.ListCoachApplicationsParams{Status: status, Limit: per, Offset: offset})
	if err != nil {
		MapDBError(w, err)
		return
	}
	type application struct {
		db.ListCoachApplicationsRow
		// 評価制度は廃止。除外は行わないため常に false（形状は後方互換のため維持）。
		RatingPaused bool   `json:"rating_paused"`
		PhotoURL     string `json:"photo_url"`
		// 証拠画像の URL（本体 #1413）。運営が管理画面で現在の画像を見るため。未設定は空。
		ProofImageURL string `json:"proof_image_url"`
		// コーチが選んだ写真の URL（並び順のまま、本体 #1456）。運営が管理画面で現在の写真を見るため。無ければ空の配列。
		ProfilePhotoURLs []string `json:"profile_photo_urls"`
		// 応募フォームの希望価格（本体 #1052）。未入力なら null。承認は価格申請の一覧で行う。
		DesiredStandardPriceYen *int32 `json:"desired_standard_price_yen"`
		DesiredPremiumPriceYen  *int32 `json:"desired_premium_price_yen"`
		// 実際に申込みを受け付けているか（本体 #2101）。coachProfileJSON の accepting と同じ判定。
		Accepting bool `json:"accepting"`
	}
	ids := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ProfileID)
	}
	wanted, err := s.q.ListCoachApplyPrices(r.Context(), ids)
	if err != nil {
		MapDBError(w, err)
		return
	}
	out := make([]application, 0, len(rows))
	for _, row := range rows {
		a := application{ListCoachApplicationsRow: row, PhotoURL: s.coachPhotoURL(row.PhotoPublicID), ProofImageURL: s.coachGalleryImageURL(row.ProofImagePublicID), ProfilePhotoURLs: s.coachGalleryImageURLs(row.ProfilePhotoPublicIds),
			Accepting: row.Status == "approved" && row.OnDuty && (!s.stripe.Configured() || row.PayoutsEnabled || row.CountryCode != "JP" || row.IsTest)}
		for _, w := range wanted {
			if w.CoachID != row.ProfileID {
				continue
			}
			price := w.PriceYen
			if w.Plan == coachPlanStandard {
				a.DesiredStandardPriceYen = &price
			} else {
				a.DesiredPremiumPriceYen = &price
			}
		}
		out = append(out, a)
	}
	JSON(w, http.StatusOK, map[string]any{"applications": out, "meta": meta{Page: int(page), PerPage: int(per), Total: total}})
}

// resetCoachRating は、評価で打診の順番から外れたコーチを戻す。それより前の★は外す判定に数えなくなる。
func (s *Server) resetCoachRating(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	// 戻した記録を残すため、変更前の読み取り・変更・履歴を1つのトランザクションにする（本体 #1379）。
	c, err := s.withAdminCoachTx(r, admin.ID, "coach.reset_rating", id, func(q *db.Queries) (db.CoachProfile, error) {
		return q.ResetCoachRating(r.Context(), id)
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	// 待ちの依頼があれば、戻したコーチにも回す。
	s.dispatchQueuedReviews(r.Context())
	JSON(w, http.StatusOK, map[string]any{"application": s.coachProfileJSON(c)})
}

// removeCoachPhoto は、運営がコーチの顔写真を外す。写真は Cloudinary からも消す。コーチはまた別の写真を登録できる。
func (s *Server) removeCoachPhoto(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	old, err := s.q.RemoveCoachPhoto(r.Context(), id)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if old != nil {
		s.deleteUnusedMedia(r.Context(), postMedia{Images: []string{*old}})
	}
	w.WriteHeader(http.StatusNoContent)
}

var coachCountryCodeRe = regexp.MustCompile(`^[A-Z]{2}$`)

type coachCountryReq struct {
	CountryCode string `json:"country_code"`
}

// setCoachCountry は、運営がコーチの国（ISO 3166-1 alpha-2）を設定する（本体 #932）。
// 状態は問わない（承認前の海外コーチにも先に設定できる）。コーチ本人には変更手段を作らない。
func (s *Server) setCoachCountry(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	var req coachCountryReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	code := strings.ToUpper(strings.TrimSpace(req.CountryCode))
	if !coachCountryCodeRe.MatchString(code) {
		JSON(w, http.StatusBadRequest, errorBody{Error: errDetail{
			Code:    "validation_error",
			Message: "入力内容を確認してください",
			Fields:  map[string]string{"country_code": "国コードは英字2文字（例：JP、US）で入力してください"},
		}})
		return
	}
	c, err := s.q.SetCoachCountry(r.Context(), db.SetCoachCountryParams{CountryCode: code, ProfileID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "not_found", "コーチが見つかりません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"application": s.coachProfileJSON(c)})
}

var coachNameKanaRe = regexp.MustCompile(`^[ァ-ヶー・ 　]*$`)

type coachNameKanaReq struct {
	NameKana string `json:"name_kana"`
}

// setCoachNameKana は、運営がコーチ名のカタカナ読みを設定する（本体 #1888）。
// 状態は問わない（承認前のコーチにも先に設定できる）。コーチ本人には変更手段を作らない。
// 空文字は読みなし（解除）として受ける。
func (s *Server) setCoachNameKana(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	var req coachNameKanaReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	kana := strings.TrimSpace(req.NameKana)
	if utf8.RuneCountInString(kana) > 50 || !coachNameKanaRe.MatchString(kana) {
		JSON(w, http.StatusBadRequest, errorBody{Error: errDetail{
			Code:    "validation_error",
			Message: "入力内容を確認してください",
			Fields:  map[string]string{"name_kana": "カタカナ読みはカタカナ・長音・中点・空白の50文字以内で入力してください（空で解除）"},
		}})
		return
	}
	c, err := s.q.SetCoachNameKana(r.Context(), db.SetCoachNameKanaParams{NameKana: kana, ProfileID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "not_found", "コーチが見つかりません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"application": s.coachProfileJSON(c)})
}

type coachBestRecordDisplayReq struct {
	BestRecordDisplay bestRecordDisplay `json:"best_record_display"`
}

// setCoachBestRecordDisplay は、運営がコーチの記録ピルの表示モードを設定する（本体 #1191）。
// 状態は問わない（承認前のコーチにも先に設定できる）。setCoachCountry と同じ形。
func (s *Server) setCoachBestRecordDisplay(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	// null の明示は、setCoachCountry（文字列項目では null が空扱い）と同じく未指定として
	// フィールドエラーにする。型付きで受けると JSON の時点で落ちて形が崩れるため、生の値で受ける。
	var raw map[string]json.RawMessage
	if err := DecodeJSON(r, &raw); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	var req coachBestRecordDisplayReq
	if field, present := raw["best_record_display"]; present && string(field) != "null" {
		if err := json.Unmarshal(field, &req.BestRecordDisplay); err != nil {
			JSON(w, http.StatusBadRequest, errorBody{Error: errDetail{
				Code:    "validation_error",
				Message: "入力内容を確認してください",
				Fields:  map[string]string{"best_record_display": "記録の表示方法が不正です"},
			}})
			return
		}
	}
	// このエンドポイントでは表示モードの指定が必須。未指定・空文字はどちらも 400（setCoachCountry と同じ形）。
	if !req.BestRecordDisplay.set || strings.TrimSpace(req.BestRecordDisplay.value) == "" {
		JSON(w, http.StatusBadRequest, errorBody{Error: errDetail{
			Code:    "validation_error",
			Message: "入力内容を確認してください",
			Fields:  map[string]string{"best_record_display": "記録の表示方法を指定してください"},
		}})
		return
	}
	display, displayError := req.BestRecordDisplay.resolved()
	if displayError != "" {
		JSON(w, http.StatusBadRequest, errorBody{Error: errDetail{
			Code:    "validation_error",
			Message: "入力内容を確認してください",
			Fields:  map[string]string{"best_record_display": displayError},
		}})
		return
	}
	c, err := s.q.SetCoachBestRecordDisplay(r.Context(), db.SetCoachBestRecordDisplayParams{BestRecordDisplay: display, ProfileID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "not_found", "コーチが見つかりません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"application": s.coachProfileJSON(c)})
}

type coachWiseIdentityReq struct {
	Verified *bool `json:"verified"`
}

// setCoachWiseIdentity は、運営が海外コーチの Wise 口座の登録名を確認した印を付ける・外す（本体 #1155）。
// 印は買い手側の「本人確認済み」表示だけに使い、公開ゲートには使わない。運営のみ。コーチ本人には変更手段を作らない。
func (s *Server) setCoachWiseIdentity(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	var req coachWiseIdentityReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	if req.Verified == nil {
		FieldError(w, map[string]string{"verified": "true か false を指定してください"})
		return
	}
	c, err := s.withAdminCoachTx(r, admin.ID, "coach.wise_identity", id, func(q *db.Queries) (db.CoachProfile, error) {
		return q.SetCoachWiseIdentityVerified(r.Context(), db.SetCoachWiseIdentityVerifiedParams{Verified: *req.Verified, ProfileID: id})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "not_found", "コーチが見つかりません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"application": s.coachProfileJSON(c)})
}

func (s *Server) suspendCoach(w http.ResponseWriter, r *http.Request) {
	s.setCoachSuspended(w, r, true)
}

func (s *Server) resumeCoach(w http.ResponseWriter, r *http.Request) {
	s.setCoachSuspended(w, r, false)
}

// setCoachSuspended は、運営が承認済みのコーチを止めるか、止めていたコーチを承認済みに戻す。
// 止めたコーチは一覧から外れ、添削・相談・パーソナル指導・送金先の設定などのコーチの操作が次のリクエストからできなくなる。
// 返事をしていない添削の打診は、コーチをやめたときと同じく断った扱いにする。止めているあいだは報酬を送金しない。
// 本人がやめた扱いにはしないので、自分で応募し直したりやめたりはできない。
func (s *Server) setCoachSuspended(w http.ResponseWriter, r *http.Request, suspend bool) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	defer tx.Rollback(r.Context())
	q := s.q.WithTx(tx)
	// 送金をまとめている途中に止めないよう、送金の処理と順番にする。
	if err := q.LockCoachPayouts(r.Context()); err != nil {
		MapDBError(w, err)
		return
	}
	var c db.CoachProfile
	var requeued []uuid.UUID
	// 履歴の「変更前」を、変更と同じトランザクションで読む（本体 #1379）。無ければ下の ErrNoRows の分岐で 404。
	before, err := q.LockCoachProfile(r.Context(), id)
	if err == nil {
		if suspend {
			c, err = q.SuspendCoach(r.Context(), id)
			if err == nil {
				requeued, err = q.DeclineCoachOpenOffers(r.Context(), id)
			}
		} else {
			c, err = q.ResumeCoach(r.Context(), id)
			if err == nil {
				// 戻したら特集の末尾に入れる（本体 #1203）。止める前から特集なら順番はそのまま。
				c, err = assignFeaturedOnApproval(r.Context(), q, id)
			}
		}
	}
	if errors.Is(err, pgx.ErrNoRows) {
		// ロックを持つトランザクションの接続で読む（プールから別の接続を
		// 取ると、接続が尽きたときに止まる）。
		if _, getErr := q.GetCoachProfile(r.Context(), id); errors.Is(getErr, pgx.ErrNoRows) {
			Error(w, http.StatusNotFound, "not_found", "コーチが見つかりません")
		} else if suspend {
			Error(w, http.StatusConflict, "conflict", "承認済みのコーチだけ止められます")
		} else {
			Error(w, http.StatusConflict, "conflict", "止めているコーチだけ戻せます")
		}
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	action := "coach.resume"
	if suspend {
		action = "coach.suspend"
	}
	if err := recordAdminAction(r.Context(), q, r, admin.ID, action, "coach", id, coachAuditState(before), coachAuditState(c)); err != nil {
		MapDBError(w, err)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		MapDBError(w, err)
		return
	}
	// 断った扱いにした依頼のうち、おまかせのものはほかのコーチに打診し直し、選ばれていた依頼は終わったことを知らせる。
	for _, rid := range requeued {
		if _, err := s.offerReview(r.Context(), rid); err != nil {
			slog.Warn("review offer after coach suspend", "err", err)
		}
		s.notifyNominationEnded(r.Context(), rid, true)
	}
	JSON(w, http.StatusOK, map[string]any{"application": s.coachProfileJSON(c)})
}

// endCoachRegistration は、運営が止めていたコーチを、戻さないまま登録を終えた状態にする。
// 止めている間に留保していた報酬は消さず、次の月次送金で最低額に届かなくても残りを送る（最終精算）。
// 本人確認は運営の手順で先に済ませる。誰がいつ終えたかを残す。
func (s *Server) endCoachRegistration(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	// 口座登録が済んだかを先に Stripe に聞いて記録する（この下でコーチの行をロックするので、その前に）。
	if c, err := s.q.GetCoachProfile(r.Context(), id); err == nil {
		s.refreshPayoutsEnabled(r.Context(), c)
	}
	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	defer tx.Rollback(r.Context())
	q := s.q.WithTx(tx)
	// 送金をまとめている途中に状態を変えないよう、送金の処理と順番にする。
	if err := q.LockCoachPayouts(r.Context()); err != nil {
		MapDBError(w, err)
		return
	}
	coach, err := q.LockCoachProfile(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "not_found", "コーチが見つかりません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	if coach.Status != "suspended" {
		Error(w, http.StatusConflict, "conflict", "止めているコーチだけ登録を終えられます")
		return
	}
	// 本人がやめるときと同じく、利用者とのやりとりが残っているあいだは終えない（終えたあとに報酬が増えないように）。
	blockers, err := q.CoachWithdrawBlockers(r.Context(), id)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if blockers.OpenContract || blockers.OpenReview || blockers.OpenConsultation {
		Error(w, http.StatusConflict, "coaching_in_progress", "進行中のパーソナル指導・添削中の依頼・対応中の追加相談があるあいだは登録を終えられません。先に終了や返金の手続きを済ませてください")
		return
	}
	// 指名先として支払い画面が開いたままの USD 注文（本体 #1989）。
	if blockers.OpenUsdCheckout {
		Error(w, http.StatusConflict, "open_usd_checkout", "このコーチを指名したお申し込みのお支払い画面が開いたままです。お支払い画面の有効期限（最大約30分）が過ぎてから、もう一度お試しください")
		return
	}
	// 終えたあとはコーチが口座を登録し直せないので、残りの報酬を受け取る口座がないままでは終えない。
	for {
		n, err := recordCoachEarningsWith(r.Context(), q)
		if err != nil {
			MapDBError(w, err)
			return
		}
		if n == 0 {
			break
		}
	}
	summary, err := q.GetCoachEarningsSummary(r.Context(), &id)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if summary.UnpaidYen > 0 && !s.payoutsReady(coach) {
		Error(w, http.StatusConflict, "payouts_not_ready", "まだ送金していない報酬がありますが、受け取り口座の登録が済んでいません。止めたまま、口座の扱いを決めてから終えてください")
		return
	}
	c, err := q.EndSuspendedCoach(r.Context(), id)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if err := q.RecordCoachRegistrationEnding(r.Context(), db.RecordCoachRegistrationEndingParams{CoachID: id, EndedBy: &admin.ID}); err != nil {
		MapDBError(w, err)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"application": s.coachProfileJSON(c)})
}

// listCoaches は、依頼する前に見られるコーチ一覧。ログインしなくても見られる。
func (s *Server) listCoaches(w http.ResponseWriter, r *http.Request) {
	out, err := s.publicCoaches(r.Context(), nil)
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"coaches": out})
}

func (s *Server) getPublicCoach(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		publicCoachNotFound(w)
		return
	}
	out, err := s.publicCoaches(r.Context(), &id)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if len(out) == 0 {
		publicCoachNotFound(w)
		return
	}
	if err := s.addPublicCoachDetailFields(r.Context(), out); err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, out[0])
}

// addPublicCoachDetailFields は、公開コーチ詳細だけに出す項目を足す（一覧カードには出さない）。
// 「このコーチの添削で得られるもの」と見本動画（本体 #1086）。固定の4項目は Web が訳つきで並べ、
// ここではコーチの追加項目（原文のまま）と見本動画だけを返す。
// 詳細（GET /v1/coaches/{id}）と特集の一覧（GET /v1/coaching/featured-coaches の coaches）で同じ形にする。
func (s *Server) addPublicCoachDetailFields(ctx context.Context, coaches []map[string]any) error {
	ids := make([]uuid.UUID, 0, len(coaches))
	for _, c := range coaches {
		if id, ok := publicCoachID(c); ok {
			ids = append(ids, id)
		}
	}
	offers, err := s.effectiveCoachOffers(ctx, s.q, ids)
	if err != nil {
		return err
	}
	for _, c := range coaches {
		id, _ := publicCoachID(c)
		c["offer_items"] = offers[id].Items
		c["demo_videos"] = s.demoVideosJSON(offers[id].Videos, false)
		// 追加項目・見本動画を非表示にしているあいだは、公開 API からも出さない（穴調査 5-2-8、本体 #2060）。
		if coachOffersHidden {
			c["offer_items"] = []string{}
			c["demo_videos"] = []any{}
		}
	}
	return nil
}

func publicCoachID(c map[string]any) (uuid.UUID, bool) {
	switch v := c["id"].(type) {
	case uuid.UUID:
		return v, true
	case string:
		id, err := uuid.Parse(v)
		return id, err == nil
	}
	return uuid.UUID{}, false
}

// coachIsPublic は、コーチが公開コーチ詳細に出る条件（承認・公開価格・特集で隠れていない）を満たすか。
// 価格を返す見積りの経路は、これを満たさないコーチに詳細と同じ coach_not_public を返す（穴調査 1-3、本体 #2060）。
func (s *Server) coachIsPublic(ctx context.Context, coachID uuid.UUID) (bool, error) {
	out, err := s.publicCoaches(ctx, &coachID)
	if err != nil {
		return false, err
	}
	return len(out) > 0, nil
}

func publicCoachNotFound(w http.ResponseWriter) {
	Error(w, http.StatusNotFound, "coach_not_public", "このコーチは現在公開されていません。")
}

// hasPublicPrice は公開表示に必要な有効価格（スタンダード／プレミアムいずれか）があるか（本体 #1895）。
func hasPublicPrice(set coachPriceSet) bool {
	return set.StandardSet || set.Premium != nil
}

func (s *Server) publicCoaches(ctx context.Context, coachID *uuid.UUID) ([]map[string]any, error) {
	// 受け取り口座の登録は表示の条件にしない（本体 #1895）。国内コーチも口座未登録で表示し、
	// 受付・購入は指名候補と payoutsReady のゲートで別に止める。
	rows, err := s.q.ListPublicCoaches(ctx, coachID)
	if err != nil {
		return nil, err
	}
	// 特集モードでは特集コーチ以外を一覧にも詳細（直URL）にも出さない（本体 #985）。特集の集合はここで1回だけ読む（本体 #1193）。
	featured, err := s.loadFeaturedSet(ctx)
	if err != nil {
		return nil, err
	}
	rows = slices.DeleteFunc(rows, func(c db.ListPublicCoachesRow) bool { return featured.hidden(c.ProfileID) })
	// 添削を受け付ける種目（100m・200m・400m）を1つも担当していないコーチは、申し込めないので公開面に出さない
	// （点検 2026-12-22 M3。以前は特集・一覧に申込みボタン付きで出て、申込み画面で止まっていた）。
	rows = slices.DeleteFunc(rows, func(c db.ListPublicCoachesRow) bool { return !acceptsReviewEvent(c.Events) })
	// 公開表示には有効価格が要る（規約第5条「価格が承認され」、本体 #1895）。
	// 価格未承認の承認済みコーチは一覧・詳細に出さない（詳細は coach_not_public）。
	coachIDs := make([]uuid.UUID, 0, len(rows))
	for _, c := range rows {
		coachIDs = append(coachIDs, c.ProfileID)
	}
	// 一覧・詳細・特集ページの価格は、コーチのいま有効な価格（本体 #1052）。
	prices, err := s.effectiveCoachPrices(ctx, s.q, coachIDs)
	if err != nil {
		return nil, err
	}
	rows = slices.DeleteFunc(rows, func(c db.ListPublicCoachesRow) bool { return !hasPublicPrice(prices[c.ProfileID]) })
	out := make([]map[string]any, 0, len(rows))
	if len(rows) == 0 {
		return out, nil
	}
	plans, err := s.q.ListPublicCoachingPlans(ctx, db.ListPublicCoachingPlansParams{
		PledgeVersion: coachPledgeListedVersion,
		CoachID:       coachID,
	})
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(plans))
	for _, p := range plans {
		ids = append(ids, p.ID)
	}
	approved, err := s.identity.approvedPlans(ctx, ids)
	if err != nil {
		// Support plan availability is optional here. Keep the coach and
		// video-review list available while the identity service recovers.
		slog.Warn("coaching plan disclosures unavailable")
	}
	plansByCoach := map[uuid.UUID][]map[string]any{}
	for _, p := range plans {
		if !approved[p.ID] {
			continue
		}
		plan := publicCoachingPlanJSON(db.CoachingPlan{
			ID: p.ID, CoachID: p.CoachID, Kind: p.Kind, Title: p.Title, Description: p.Description,
			DurationDays: p.DurationDays, PriceYen: p.PriceYen, Capacity: p.Capacity, Published: p.Published,
			VideoReviews: p.VideoReviews, MenuUpdates: p.MenuUpdates, ReplyFormats: p.ReplyFormats,
			StartOnFirstVideo: p.StartOnFirstVideo,
			CompetitionName:   p.CompetitionName, CompetitionDate: p.CompetitionDate, SupportStartDate: p.SupportStartDate, CallCount: p.CallCount, CallMinutes: p.CallMinutes,
			VenueArea: p.VenueArea, VenueName: p.VenueName, SessionCount: p.SessionCount, SessionMinutes: p.SessionMinutes, TravelFeeYen: p.TravelFeeYen, MaxParticipants: p.MaxParticipants,
			ServiceType: p.ServiceType, AdditionalConsultationPriceYen: p.AdditionalConsultationPriceYen,
		})
		plansByCoach[p.CoachID] = append(plansByCoach[p.CoachID], plan)
	}
	consults, err := s.publicConsultEntries(ctx, coachID)
	if err != nil {
		// 無料相談の入口は付け足しなので、取れなくても一覧と詳細は返す。
		slog.Warn("support consult entries unavailable")
	}
	translations := s.coachTranslationsFor(ctx, rows)
	for _, c := range rows {
		item := s.publicCoachJSON(c, plansByCoach[c.ProfileID], consults[c.ProfileID], translations)
		item["review_price_yen"] = nil
		if prices[c.ProfileID].StandardSet {
			item["review_price_yen"] = prices[c.ProfileID].Standard
		}
		item["prices"] = prices[c.ProfileID].Quotes
		item["standard_available"] = prices[c.ProfileID].StandardSet
		limit := 0
		if c.CapacityLimit != nil {
			limit = int(*c.CapacityLimit)
		}
		item["capacity_full"] = coachonboarding.CapacityFull(coachonboarding.Coach{
			CapacityLimit: limit, ActiveSingles: int(c.ActiveSingles),
		})
		item["premium_price_yen"] = prices[c.ProfileID].Premium
		out = append(out, item)
	}
	return out, nil
}

func (s *Server) publicCoachJSON(c db.ListPublicCoachesRow, plans []map[string]any, consult map[string]any, translations map[uuid.UUID]db.CoachProfileTranslation) map[string]any {
	// translations は hash 一致分だけ入る。無い・古い場合は null（キーは常に出す、#824）。
	var nameEn, hitokotoEn, achievementsEn, bestRecordEn any
	if tr, ok := translations[c.ProfileID]; ok {
		nameEn, hitokotoEn, achievementsEn, bestRecordEn = tr.NameEn, tr.HitokotoEn, tr.AchievementsEn, tr.BestRecordEn
	}
	// 国内コーチは受け取り口座の登録が済むまで受付を開始できないため、口座未登録なら
	// 実 DB 値によらず受付停止中として表示する（本体 #1895。口座失効後に on_duty が残る場合を含む）。
	onDuty := c.OnDuty
	if s.stripe.Configured() && c.CountryCode == "JP" && !c.PayoutsEnabled {
		onDuty = false
	}
	return map[string]any{
		"support_consult": consult,
		"id":              c.ProfileID,
		"name":            c.Name,
		"name_en":         nameEn,
		"hitokoto_en":     hitokotoEn,
		"achievements_en": achievementsEn,
		"best_record_en":  bestRecordEn,
		"photo_url":       s.coachPhotoURL(c.PhotoPublicID),
		"tier":            c.Tier,
		"events":          c.Events,
		"service_types":   nonNilStrings(c.ServiceTypes),
		"best_record":     c.BestRecord,
		// 記録ピルの表示モード（本体 #1191）。キーは常に出す。
		"best_record_display": c.BestRecordDisplay,
		"achievements":        c.Achievements,
		"years":               c.Years,
		"sns_urls":            nonNilStrings(c.SnsUrls),
		"hitokoto":            c.Hitokoto,
		// 1回プランの受付状態と、一覧の国旗に使う国（本体 #932）。
		"on_duty":      onDuty,
		"country_code": c.CountryCode,
		// 名前のカタカナ読み（本体 #1888）。運営だけが設定し、ja 表示で名前の下に出す。未設定は空文字。
		"name_kana": c.NameKana,
		// パーソナル指導のプラン。安い順。
		"plans": nonNilPlans(plans),
		// 買い手側の「本人確認済み」表示の担い手（本体 #1155）。"stripe" / "wise" / null。キーは常に出す。
		"identity_verifier": publicIdentityVerifier(c),
		// 特集ページの証拠リンク・証拠画像（運営のみ設定）とコーチが選んだ写真（本体 #1413）。未設定は空文字・空の配列。
		"proof_url":          derefString(c.ProofUrl),
		"proof_image_url":    s.coachGalleryImageURL(c.ProofImagePublicID),
		"profile_photo_urls": s.coachGalleryImageURLs(c.ProfilePhotoPublicIds),
	}
}

// publicIdentityVerifier は、コーチの本人確認の担い手を返す（本体 #1155）。優先順位は固定：
// Stripe の口座手続きが済んでいれば "stripe"、そうでなく運営が Wise の登録名を確認済みなら "wise"、どちらでもなければ nil。
func publicIdentityVerifier(c db.ListPublicCoachesRow) any {
	if c.StripeAccountID != nil && c.PayoutsEnabled {
		return "stripe"
	}
	if c.WiseIdentityVerifiedAt != nil {
		return "wise"
	}
	return nil
}

func nonNilPlans(p []map[string]any) []map[string]any {
	if p == nil {
		return []map[string]any{}
	}
	return p
}

func (s *Server) approveCoachApplication(w http.ResponseWriter, r *http.Request) {
	s.reviewCoachApplication(w, r, "approved")
}

func (s *Server) rejectCoachApplication(w http.ResponseWriter, r *http.Request) {
	s.reviewCoachApplication(w, r, "rejected")
}

func (s *Server) reviewCoachApplication(w http.ResponseWriter, r *http.Request, status string) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		MapDBError(w, err)
		return
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	// 履歴の「変更前」を、審査と同じトランザクションで読む（本体 #1379）。無ければ下の ErrNoRows の分岐で 404。
	before, err := q.LockCoachProfile(ctx, id)
	var c db.CoachProfile
	if err == nil {
		c, err = q.ReviewCoachApplication(ctx, db.ReviewCoachApplicationParams{Status: status, ProfileID: id})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		_ = tx.Rollback(ctx)
		current, getErr := s.q.GetCoachProfile(ctx, id)
		if errors.Is(getErr, pgx.ErrNoRows) {
			Error(w, http.StatusNotFound, "not_found", "コーチ登録が見つかりません")
			return
		}
		if getErr != nil {
			MapDBError(w, getErr)
			return
		}
		if current.Status == "pending" && current.PhotoPublicID == nil {
			Error(w, http.StatusConflict, "conflict", "顔写真がまだ登録されていないため、承認できません")
			return
		}
		if status == "rejected" && current.Status == "rejected" {
			jobID, err := s.q.GetRejectionNotificationJob(ctx, db.GetRejectionNotificationJobParams{
				RecipientID: id, ReviewedAt: current.ReviewedAt,
			})
			if err == nil {
				s.runNotificationJobs(ctx, []uuid.UUID{jobID})
			} else if !errors.Is(err, pgx.ErrNoRows) {
				MapDBError(w, err)
				return
			}
			JSON(w, http.StatusOK, map[string]any{"application": s.coachProfileJSON(current)})
			return
		}
		Error(w, http.StatusConflict, "conflict", "このコーチ登録は確認済みです")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	if c.Status == "approved" {
		// 承認したら特集の末尾に入れる（本体 #1203）。失敗したら承認ごと取り消す。
		if c, err = assignFeaturedOnApproval(ctx, q, id); err != nil {
			MapDBError(w, err)
			return
		}
	}
	var jobs []uuid.UUID
	if c.Status == "rejected" {
		for _, kind := range []string{coachRejectedJob, coachIdentityEndJob} {
			jobID := uuid.New()
			if err := q.EnqueueNotificationJob(ctx, db.EnqueueNotificationJobParams{
				ID: jobID, Kind: kind, RecipientID: id, ReviewedAt: c.ReviewedAt,
			}); err != nil {
				MapDBError(w, err)
				return
			}
			jobs = append(jobs, jobID)
		}
	}
	action := "coach_application.approve"
	if status == "rejected" {
		action = "coach_application.reject"
	}
	if err := recordAdminAction(ctx, q, r, admin.ID, action, "coach", id, coachAuditState(before), coachAuditState(c)); err != nil {
		MapDBError(w, err)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		MapDBError(w, err)
		return
	}
	if c.Status == "rejected" {
		s.runNotificationJobs(ctx, jobs)
	} else {
		s.notifyCoachApproved(ctx, id)
		// 承認されたときだけ英語訳を作る（pending では外部へ送らない、#824）。失敗しても承認は成功扱い。
		s.generateCoachProfileTranslationFor(ctx, id)
	}
	JSON(w, http.StatusOK, map[string]any{"application": s.coachProfileJSON(c)})
}

// notifyCoachApproved は、審査に通ったことを応募者に知らせる。
func (s *Server) notifyCoachApproved(ctx context.Context, id uuid.UUID) {
	s.notify(ctx, id, notifyCoaching, push.Message{
		Title: "コーチ登録が完了しました",
		URL:   "/coach/apply",
		Tag:   "coach-review",
	}, 24*time.Hour)
}
