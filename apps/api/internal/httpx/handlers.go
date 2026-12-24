package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/jst"
	"github.com/jackc/pgx/v5"
)

func (s *Server) queryPage(r *http.Request) (page, per, offset int32) {
	pageN, _ := strconv.Atoi(r.URL.Query().Get("page"))
	perN, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
	p, pp := ClampPage(pageN, perN)
	return int32(p), int32(pp), int32((p - 1) * pp)
}

func boolPtr(v bool) *bool {
	return &v
}

func likeContains(raw string) *string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var b strings.Builder
	for _, r := range raw {
		if r == '\\' || r == '%' || r == '_' {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	s := b.String()
	return &s
}

func parseUUIDParam(w http.ResponseWriter, r *http.Request, name string) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, name))
	if err != nil {
		Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
		return uuid.Nil, false
	}
	return id, true
}

func (s *Server) requireProfile(w http.ResponseWriter, r *http.Request) (db.Profile, bool) {
	identity, ok := userIdentity(r.Context())
	if !ok {
		Error(w, http.StatusUnauthorized, "unauthorized", "ログインが必要です")
		return db.Profile{}, false
	}
	// ほとんどは作成済みなので、まず読むだけで済ませ、無いときだけ作る。
	p, err := s.q.GetProfileByID(r.Context(), identity.UserID)
	if errors.Is(err, pgx.ErrNoRows) {
		// 初回作成時は登録時の表示言語を初期値にする（R-23）。通知・メールの
		// 言語が同期完了まで日本語になるのを防ぐ。Google OAuth 登録では
		// user_metadata に locale が入らないため、Accept-Language で決める（D-8）。
		locale := identity.SignupLocale
		if locale == "" {
			locale = acceptLanguageLocale(r.Header.Get("Accept-Language"))
		}
		p, err = s.q.EnsureProfileWithLocale(r.Context(), db.EnsureProfileWithLocaleParams{ID: identity.UserID, Locale: locale})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		// 退会済みは汎用の unauthorized と分け、別端末に残ったセッションを
		// フロントが確実に破棄できるようにする（通常の401で誤ログアウトしない）。
		Error(w, http.StatusUnauthorized, "account_deleted", "このアカウントは退会済みです")
		return db.Profile{}, false
	}
	if err != nil {
		MapDBError(w, err)
		return db.Profile{}, false
	}
	return p, true
}

func (s *Server) requireAdmin(w http.ResponseWriter, r *http.Request) (db.Profile, bool) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return db.Profile{}, false
	}
	if !p.IsAdmin {
		Error(w, http.StatusForbidden, "forbidden", "権限がありません")
		return db.Profile{}, false
	}
	if !s.requireStaffMFA(w, r) {
		return db.Profile{}, false
	}
	// 管理者として認証が済んだ新しいログイン（セッション）を運営者へ知らせる（本体 #2183）。
	// 接続元IP は既存の clientIP（偽装した X-Forwarded-For は公開IP 直来では無視）で取り、通知本文にだけ使う（本体 #2340）。
	s.noteAdminLogin(r.Context(), p.ID, clientIP(r))
	// 書き込みと、1件の詳細・書き出しの読み取りなら、この要求の実行者として履歴に残す（本体 #1379、adminAudit）。
	markAdminActor(r, p.ID)
	return p, true
}

func profileJSON(p db.Profile) map[string]any {
	return map[string]any{
		"id": p.ID,
		// 互換用の event は必ず events の先頭。未選択の場合はどちらも null。
		"event":  p.Event,
		"events": p.Events,
		// 表示言語（ja / en）。未訳の箇所は ja で出す。
		"locale":   p.Locale,
		"is_admin": p.IsAdmin,
		// 登録した生まれた年（本体 #1045）。未登録なら null。
		"birth_year": p.BirthYear,
		// 年の情報（birth_year か、旧方式の birth_month）があれば true。false の人はプロフィール画面で年を登録するまで、ほかの画面へ進めない。
		"birth_year_known": birthYearKnown(p),
		// 購入前チェック「未成年の方は保護者に許可を取ってください」を出す相手なら true（API でも同じ判定で検証する）。
		"purchase_notice_required": purchaseNoticeRequired(p, time.Now()),
		// 確実に13歳未満なら true。申込み画面が保護者許可チェックを出す前に理由を表示するために使う（本体 #2090）。
		"under_13_not_allowed":    under13Certain(p, time.Now()),
		"minor_under_16_required": minorUnder16Required(p, time.Now()),
		"created_at":              p.CreatedAt,
		"updated_at":              p.UpdatedAt,
	}
}

// parseBirthYear は、生まれた年（4桁の西暦。数値でも文字列でもよい）を受け取り、1900〜日本時間の今年の範囲かを確かめる。
// 今年−生年≦12 は確実に13歳未満なので登録を拒否する（本体 #1959。規約第3条）。
// 今年−生年=13 は今年13歳になる年で、誕生日を過ぎていれば13歳のため受理する。
func parseBirthYear(raw json.RawMessage, now time.Time) (int32, string) {
	value := strings.TrimSpace(string(raw))
	if value == "" || value == "null" || value == `""` {
		return 0, "生まれた年を入力してください"
	}
	value = strings.TrimSpace(strings.Trim(value, `"`))
	if value == "" {
		return 0, "生まれた年を入力してください"
	}
	if len(value) != 4 {
		return 0, "生まれた年は西暦4桁で入力してください"
	}
	for _, c := range value {
		if c < '0' || c > '9' {
			return 0, "生まれた年は西暦4桁で入力してください"
		}
	}
	year, _ := strconv.Atoi(value)
	if year < 1900 || year > now.In(jst.Zone).Year() {
		return 0, "生まれた年が正しくありません"
	}
	if now.In(jst.Zone).Year()-year <= 12 {
		return 0, "13歳未満の方は登録できません"
	}
	return int32(year), ""
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	mfaRequired, err := s.staffMFARequired(r, p)
	if err != nil {
		MapDBError(w, err)
		return
	}
	overseasConsent, err := hasOverseasConsent(r.Context(), s.q, p.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	coachEmailTarget, coachEmailRequired, err := s.coachEmailMeState(r)
	if err != nil {
		MapDBError(w, err)
		return
	}
	body := profileJSON(p)
	// 管理者で、いまのログインに二段階認証が足りないとき true。
	body["mfa_required"] = mfaRequired
	// 承認済みのコーチで、いまのログインでメールの確認コードを入れていないとき true（本体 #1505）。
	body["coach_email_verification_required"] = coachEmailRequired
	// 承認済みのコーチで、ログインのたびに確認コードが要る人なら true（確認の有無によらない）。/me/security の説明に使う。
	body["coach_email_login_code"] = coachEmailTarget
	// いまの版の説明で、海外の委託先への提供に同意済みなら true。false の人には同意の画面を出す。
	body["overseas_consent"] = overseasConsent
	documentsConsent, err := hasInitialConsentsForResidence(r.Context(), s.q, p.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	body["documents_consent"] = documentsConsent
	JSON(w, http.StatusOK, body)
}

type profileReq struct {
	Event  *string   `json:"event"`
	Events *[]string `json:"events"`
	// 表示言語。空ならそのまま、ja / en 以外は 400。
	Locale string `json:"locale"`
	// 生まれた年（本体 #1045）。年の情報がまだない人は必須、ある人が送ると 409（本人は変えられない）。
	BirthYear json.RawMessage `json:"birth_year"`
}

func (s *Server) updateProfile(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	// 未送信は nil スライスへのポインタ、明示的な null は nil ポインタになる。
	req := profileReq{Events: new([]string)}
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	// 種目は、まだ選んでいない人は必ず選ぶ。選んだ人は、送らなければそのまま。
	const eventsRequired = "種目を1つ以上選んでください"
	var events []string
	switch {
	case req.Events == nil:
		FieldError(w, map[string]string{"events": eventsRequired})
		return
	case *req.Events != nil:
		if len(*req.Events) == 0 {
			FieldError(w, map[string]string{"events": eventsRequired})
			return
		}
		var valid bool
		events, valid = normalizeProfileEvents(*req.Events)
		if !valid {
			FieldError(w, map[string]string{"events": "種目を選んでください"})
			return
		}
	case req.Event != nil:
		if !validEvent(*req.Event) {
			FieldError(w, map[string]string{"event": "種目を選んでください"})
			return
		}
		events = []string{*req.Event}
	case len(p.Events) == 0:
		FieldError(w, map[string]string{"events": eventsRequired})
		return
	}
	// 表示言語は、送らなければそのまま。ja / en 以外は受け付けない。
	var locale *string
	if req.Locale != "" {
		if req.Locale != "ja" && req.Locale != "en" {
			FieldError(w, map[string]string{"locale": "表示言語は日本語か英語で選んでください"})
			return
		}
		locale = &req.Locale
	}
	// 生まれた年は、年の情報がまだない人は必ず登録する。登録済み（旧方式の生まれた年月を含む）の人は変えられない。
	var birthYear *int32
	sentBirthYear := len(req.BirthYear) > 0 && string(req.BirthYear) != "null"
	if birthYearKnown(p) {
		if sentBirthYear {
			Error(w, http.StatusConflict, "conflict", birthYearRegisteredMessage)
			return
		}
	} else {
		year, message := parseBirthYear(req.BirthYear, time.Now())
		if message != "" {
			FieldError(w, map[string]string{"birth_year": message})
			return
		}
		birthYear = &year
	}
	updated, err := s.q.UpdateProfile(r.Context(), db.UpdateProfileParams{
		ID:        p.ID,
		Events:    events,
		Locale:    locale,
		BirthYear: birthYear,
	})
	// 同時に年を登録した別のリクエストが先に通ったときも、行が返らない。
	if birthYear != nil && errors.Is(err, pgx.ErrNoRows) {
		current, getErr := s.q.GetProfileByID(r.Context(), p.ID)
		if getErr == nil && birthYearKnown(current) {
			Error(w, http.StatusConflict, "conflict", birthYearRegisteredMessage)
			return
		}
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, profileJSON(updated))
}

// birthYearRegisteredMessage は、生まれた年を登録済みの人が送り直したときの文面。
const birthYearRegisteredMessage = "生まれた年はすでに登録されています。変更はお問い合わせからお願いします"

type localeReq struct {
	Locale string `json:"locale"`
}

// updateLocale は、表示言語（profiles.locale）だけを変える（本体 #535）。
// マイページの「表示言語」から使う。PATCH /v1/me は種目・生まれた年の条件を伴うため、
// 言語だけを変えたい画面向けに互換のため残す。
func (s *Server) updateLocale(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	var req localeReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	if req.Locale != "ja" && req.Locale != "en" {
		FieldError(w, map[string]string{"locale": "表示言語は日本語か英語で選んでください"})
		return
	}
	updated, err := s.q.UpdateProfileLocale(r.Context(), db.UpdateProfileLocaleParams{
		ID:     p.ID,
		Locale: req.Locale,
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, profileJSON(updated))
}

func (s *Server) listMyPosts(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	sort := "new"
	if r.URL.Query().Get("sort") == "popular" {
		sort = "popular"
	}
	s.listPostsFiltered(w, r, sort, &p.ID, nil)
}

func (s *Server) listPosts(w http.ResponseWriter, r *http.Request) {
	for _, field := range []string{"q", "keyword"} {
		if utf8.RuneCountInString(r.URL.Query().Get(field)) > 100 {
			JSON(w, http.StatusBadRequest, errorBody{Error: errDetail{Code: "validation_error", Message: "入力内容を確認してください", Fields: map[string]string{field: "検索語は100文字以内で入力してください"}}})
			return
		}
	}
	var kind *string
	if value := strings.TrimSpace(r.URL.Query().Get("kind")); value == "injury" {
		// ケガの投稿は、部位のグループ(GET /v1/injury/groups/{part}/posts)から、参加した人だけが読める。
		Error(w, http.StatusForbidden, "not_joined", "ケガの投稿は、部位のグループから読めます")
		return
	} else if value == "recruitment" {
		kind = &value
	}
	if r.URL.Query().Get("pagination") == "cursor" {
		s.listHomePosts(w, r, kind)
		return
	}
	s.listPostsFiltered(w, r, r.URL.Query().Get("sort"), nil, kind)
}

func withMine(r *http.Request, p postDTO) postDTO {
	uid, ok := UserID(r.Context())
	p.Mine = ok && uid == p.authorID
	return p
}

func (s *Server) listPostsFiltered(w http.ResponseWriter, r *http.Request, sort string, author *uuid.UUID, kind *string) {
	page, per, offset := s.queryPage(r)
	popular := sort == "popular"
	keyword, codes := searchArgs(r.URL.Query().Get("q"))
	var part, stage *string
	if kind != nil && *kind == "injury" {
		if v := strings.TrimSpace(r.URL.Query().Get("part")); validInjuryBodyPart(v) {
			part = &v
		}
		if v := strings.TrimSpace(r.URL.Query().Get("stage")); validInjuryStage(v) {
			stage = &v
		}
	}
	// pagination=cursor なら、前のページの最後の投稿から続きを読む。件数を数えず、1件多く読んで続きを判定する。
	byCursor := r.URL.Query().Get("pagination") == "cursor"
	var cursor homeCursor
	var cursorID *uuid.UUID
	var cursorTime *time.Time
	var cursorLikes *int32
	limit := per
	var count int64
	if byCursor {
		scope := listCursorScope(sort, author, kind, part, stage, strings.TrimSpace(r.URL.Query().Get("q")))
		cursor = homeCursor{Version: 1, Scope: scope, AsOf: time.Now().UTC()}
		if raw := r.URL.Query().Get("cursor"); raw != "" {
			var ok bool
			cursor, ok = decodeHomeCursor(raw, scope, time.Now())
			if !ok {
				Error(w, http.StatusBadRequest, "invalid_cursor", "一覧を更新して、もう一度お試しください")
				return
			}
			cursorID, cursorTime, cursorLikes = &cursor.ID, &cursor.Time, &cursor.Likes
		}
		offset, limit = 0, per+1
	} else {
		var err error
		count, err = s.q.CountPosts(r.Context(), db.CountPostsParams{
			AuthorID:        author,
			Kind:            kind,
			Part:            part,
			Stage:           stage,
			PopularWindow:   boolPtr(popular && author == nil),
			Keyword:         keyword,
			PrefectureCodes: codes,
		})
		if err != nil {
			MapDBError(w, err)
			return
		}
	}
	var items []postDTO
	var last db.ListPostsNewRow
	hasMore := false
	if popular {
		rows, err := s.q.ListPostsPopular(r.Context(), db.ListPostsPopularParams{
			AuthorID:        author,
			Kind:            kind,
			Part:            part,
			Stage:           stage,
			PopularWindow:   boolPtr(author == nil),
			Keyword:         keyword,
			PrefectureCodes: codes,
			CursorID:        cursorID,
			CursorTime:      cursorTime,
			CursorLikes:     cursorLikes,
			LimitN:          limit,
			OffsetN:         offset,
		})
		if err != nil {
			MapDBError(w, err)
			return
		}
		if hasMore = byCursor && len(rows) > int(per); hasMore {
			rows = rows[:per]
			last = db.ListPostsNewRow(rows[len(rows)-1])
		}
		ids := idsFromPopular(rows)
		liked := s.likedSet(r.Context(), ids)
		saved := s.savedSet(r.Context(), ids)
		items = make([]postDTO, 0, len(rows))
		for _, row := range rows {
			item := withMine(r, s.present(postFromPopular(row, liked[row.ID], true)))
			item.SavedByMe = saved[row.ID]
			items = append(items, item)
		}
	} else {
		rows, err := s.q.ListPostsNew(r.Context(), db.ListPostsNewParams{
			AuthorID:        author,
			Kind:            kind,
			Part:            part,
			Stage:           stage,
			Keyword:         keyword,
			PrefectureCodes: codes,
			CursorID:        cursorID,
			CursorTime:      cursorTime,
			LimitN:          limit,
			OffsetN:         offset,
		})
		if err != nil {
			MapDBError(w, err)
			return
		}
		if hasMore = byCursor && len(rows) > int(per); hasMore {
			rows = rows[:per]
			last = rows[len(rows)-1]
		}
		ids := idsFromNew(rows)
		liked := s.likedSet(r.Context(), ids)
		saved := s.savedSet(r.Context(), ids)
		items = make([]postDTO, 0, len(rows))
		for _, row := range rows {
			item := withMine(r, s.present(postFromList(row, liked[row.ID], true)))
			item.SavedByMe = saved[row.ID]
			items = append(items, item)
		}
	}
	s.attachPostTranslations(r.Context(), items)
	if err := s.attachRecruitmentCovers(r.Context(), items); err != nil {
		MapDBError(w, err)
		return
	}
	if err := s.attachPracticeSummaries(r.Context(), items); err != nil {
		MapDBError(w, err)
		return
	}
	if err := s.attachInjurySummaries(r.Context(), items); err != nil {
		MapDBError(w, err)
		return
	}
	if author != nil && !s.cfg.InjuryEnabled {
		items = filterClosedInjuryPosts(items)
	}
	if byCursor {
		next := ""
		if hasMore {
			cursor.Time, cursor.ID, cursor.Likes = last.CreatedAt, last.ID, last.LikeCount
			next = encodeHomeCursor(cursor)
		}
		JSON(w, http.StatusOK, map[string]any{"posts": items, "meta": map[string]any{"page": page, "per_page": per, "total": 0, "has_more": hasMore, "next_cursor": next}})
		return
	}
	JSON(w, http.StatusOK, map[string]any{"posts": items, "meta": meta{Page: int(page), PerPage: int(per), Total: count}})
}

// listCursorScope は、絞り込みの条件ごとにカーソルを分ける。別の一覧のカーソルは使えない。
func listCursorScope(sort string, author *uuid.UUID, kind, part, stage *string, q string) string {
	value := func(v *string) string {
		if v == nil {
			return ""
		}
		return *v
	}
	who := ""
	if author != nil {
		who = author.String()
	}
	return homeCursorScope("list:"+sort, who+"\x00"+value(kind)+"\x00"+value(part)+"\x00"+value(stage), q)
}

func idsFromNew(rows []db.ListPostsNewRow) []uuid.UUID {
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	return ids
}

func idsFromPopular(rows []db.ListPostsPopularRow) []uuid.UUID {
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	return ids
}

func (s *Server) likedSet(ctx context.Context, ids []uuid.UUID) map[uuid.UUID]bool {
	out := map[uuid.UUID]bool{}
	uid, ok := UserID(ctx)
	if !ok || len(ids) == 0 {
		return out
	}
	rows, err := s.q.ListLikedPostIDs(ctx, db.ListLikedPostIDsParams{UserID: uid, PostIds: ids})
	if err != nil {
		return out
	}
	for _, id := range rows {
		out[id] = true
	}
	return out
}

func (s *Server) savedSet(ctx context.Context, ids []uuid.UUID) map[uuid.UUID]bool {
	out := map[uuid.UUID]bool{}
	uid, ok := UserID(ctx)
	if !ok || len(ids) == 0 {
		return out
	}
	rows, err := s.q.ListSavedPostIDs(ctx, db.ListSavedPostIDsParams{UserID: uid, PostIds: ids})
	if err != nil {
		return out
	}
	for _, id := range rows {
		out[id] = true
	}
	return out
}

func (s *Server) getPost(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	row, ok := s.getReadablePost(w, r, id)
	if !ok {
		return
	}
	liked := false
	saved := false
	if uid, ok := UserID(r.Context()); ok {
		ok2, err := s.q.LikedByUser(r.Context(), db.LikedByUserParams{PostID: id, UserID: uid})
		if err == nil {
			liked = ok2
		}
		ok2, err = s.q.SavedByUser(r.Context(), db.SavedByUserParams{PostID: id, UserID: uid})
		if err == nil {
			saved = ok2
		}
	}
	item := withMine(r, s.present(postFromGet(row, liked)))
	translatedItems := []postDTO{item}
	s.attachPostTranslations(r.Context(), translatedItems)
	item = translatedItems[0]
	item, err := s.attachRecruitment(r.Context(), item)
	if err != nil {
		MapDBError(w, err)
		return
	}
	item, err = s.attachPractice(r.Context(), item)
	if err != nil {
		MapDBError(w, err)
		return
	}
	item, err = s.attachInjury(r.Context(), item)
	if err != nil {
		MapDBError(w, err)
		return
	}
	item, err = s.attachPracticeViewer(r, item)
	if err != nil {
		MapDBError(w, err)
		return
	}
	item.SavedByMe = saved
	JSON(w, http.StatusOK, item)
}

type postReq struct {
	Title               string   `json:"title"`
	Body                string   `json:"body"`
	Kind                string   `json:"kind"`
	YouTubeVideoID      string   `json:"youtube_video_id"`
	YouTubeThumbnailURL string   `json:"youtube_thumbnail_url"`
	VideoPublicID       string   `json:"video_public_id"`
	ImagePublicID       string   `json:"image_public_id"`
	Prefectures         []string `json:"prefectures"`
	Venue               string   `json:"venue"`
	Schedule            string   `json:"schedule"`
	GenderRatio         string   `json:"gender_ratio"`
	AverageAge          string   `json:"average_age"`
	RecruitAge          string   `json:"recruit_age"`
	Links               []string `json:"links"`
	ImagePublicIDs      []string `json:"image_public_ids"`
	StartsAt            string   `json:"starts_at"`
	Event               string   `json:"event"`
	EventOther          string   `json:"event_other"`
	Capacity            int      `json:"capacity"`
	Prefecture          string   `json:"prefecture"`
	BodyPart            string   `json:"body_part"`
	// RequestKey は投稿の意図ごとに Web が作る UUID(#382)。再試行では同じ値を送る。
	// 送られなければ従来どおり毎回新しく作る。
	RequestKey *uuid.UUID `json:"request_key"`
}

func (s *Server) parsePostReq(w http.ResponseWriter, r *http.Request, forceKind string) (db.CreatePostParams, recruitmentInput, practiceInput, injuryInput, bool) {
	return s.parsePostReqTitle(w, r, forceKind, false)
}

// parsePostReqTitle は parsePostReq と同じで、titleOptional が true ならタイトルが空でもよい。
// 文章投稿と自分の動画投稿はタイトル欄を持たず、詳細で投稿できる。
func (s *Server) parsePostReqTitle(w http.ResponseWriter, r *http.Request, forceKind string, titleOptional bool) (db.CreatePostParams, recruitmentInput, practiceInput, injuryInput, bool) {
	var req postReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return db.CreatePostParams{}, recruitmentInput{}, practiceInput{}, injuryInput{}, false
	}
	if forceKind != "" {
		req.Kind = forceKind
	}
	kind := strings.TrimSpace(req.Kind)
	if kind == "" {
		kind = "text"
	}
	fields := map[string]string{}
	if kind != "practice" {
		titleError := Title(req.Title)
		if titleOptional || kind == "text" || kind == "video" {
			titleError = OptionalTitle(req.Title)
		}
		if titleError != "" {
			fields["title"] = titleError
		}
	}
	if e := PostBody(req.Body); e != "" {
		fields["body"] = e
	}
	if e := Kind(kind); e != "" {
		fields["kind"] = e
	}
	var youtubeID, youtubeThumb, publicID *string
	var recruitment recruitmentInput
	var practice practiceInput
	var injury injuryInput
	switch kind {
	case "text":
		if strings.TrimSpace(req.YouTubeVideoID) != "" || strings.TrimSpace(req.YouTubeThumbnailURL) != "" || strings.TrimSpace(req.VideoPublicID) != "" {
			fields["kind"] = "文字の投稿に動画情報は付けられません"
		}
		imageID := strings.TrimSpace(req.ImagePublicID)
		if !titleOptional && strings.TrimSpace(req.Body) == "" && imageID == "" {
			fields["body"] = "詳細か写真を入力してください"
		}
		if imageID != "" {
			if e := ImagePublicID(imageID); e != "" {
				fields["image_public_id"] = e
			}
			publicID = &imageID
		}
	case "youtube":
		id := strings.TrimSpace(req.YouTubeVideoID)
		thumb := strings.TrimSpace(req.YouTubeThumbnailURL)
		if e := YouTubeVideoID(id); e != "" {
			fields["youtube_video_id"] = e
		}
		if e := YouTubeThumbnailURL(thumb); e != "" {
			fields["youtube_thumbnail_url"] = e
		}
		if strings.TrimSpace(req.VideoPublicID) != "" {
			fields["video_public_id"] = "自分の動画とは同時に指定できません"
		}
		if strings.TrimSpace(req.ImagePublicID) != "" {
			fields["image_public_id"] = "写真は文章の投稿に付けてください"
		}
		youtubeID = &id
		youtubeThumb = &thumb
	case "video":
		id := strings.TrimSpace(req.VideoPublicID)
		if e := VideoPublicID(id); e != "" {
			fields["video_public_id"] = e
		}
		if strings.TrimSpace(req.YouTubeVideoID) != "" || strings.TrimSpace(req.YouTubeThumbnailURL) != "" {
			fields["youtube_video_id"] = "YouTubeとは同時に指定できません"
		}
		if strings.TrimSpace(req.ImagePublicID) != "" {
			fields["image_public_id"] = "写真は文章の投稿に付けてください"
		}
		publicID = &id
	case "recruitment":
		if strings.TrimSpace(req.YouTubeVideoID) != "" || strings.TrimSpace(req.YouTubeThumbnailURL) != "" || strings.TrimSpace(req.VideoPublicID) != "" {
			fields["kind"] = "募集の投稿に動画情報は付けられません"
		}
		if strings.TrimSpace(req.ImagePublicID) != "" {
			fields["image_public_id"] = "写真はまとめて指定してください"
		}
		if strings.TrimSpace(req.Title) == "" {
			fields["title"] = "チーム名を入力してください"
		}
		if strings.TrimSpace(req.Body) == "" {
			fields["body"] = "詳細を入力してください"
		}
		parsed, fieldErrs := normalizeRecruitment(req)
		for key, value := range fieldErrs {
			fields[key] = value
		}
		recruitment = parsed
	case "practice":
		if strings.TrimSpace(req.YouTubeVideoID) != "" || strings.TrimSpace(req.YouTubeThumbnailURL) != "" || strings.TrimSpace(req.VideoPublicID) != "" {
			fields["kind"] = "練習相手の募集に動画情報は付けられません"
		}
		if strings.TrimSpace(req.ImagePublicID) != "" || len(req.ImagePublicIDs) > 0 {
			fields["image_public_id"] = "この募集に写真は付けられません"
		}
		body, bodyErr := textLimit(req.Body, 2000, "詳細を入力してください", "詳細は2000文字以内で入力してください", true)
		if bodyErr != "" {
			fields["body"] = bodyErr
		} else {
			req.Body = body
		}
		parsed, fieldErrs := normalizePractice(req)
		for key, value := range fieldErrs {
			fields[key] = value
		}
		practice = parsed
	case "injury":
		if strings.TrimSpace(req.YouTubeVideoID) != "" || strings.TrimSpace(req.YouTubeThumbnailURL) != "" || strings.TrimSpace(req.VideoPublicID) != "" {
			fields["kind"] = "ケガの投稿に動画情報は付けられません"
		}
		if strings.TrimSpace(req.ImagePublicID) != "" || len(req.ImagePublicIDs) > 0 {
			fields["image_public_id"] = "ケガの投稿に写真は付けられません"
		}
		body, bodyErr := textLimit(req.Body, 5000, "いまの気持ちや状況を入力してください", "詳細は5000文字以内で入力してください", true)
		if bodyErr != "" {
			fields["body"] = bodyErr
		} else {
			req.Body = body
		}
		parsed, fieldErrs := normalizeInjury(req)
		for key, value := range fieldErrs {
			fields[key] = value
		}
		injury = parsed
	}
	if len(fields) > 0 {
		FieldError(w, fields)
		return db.CreatePostParams{}, recruitmentInput{}, practiceInput{}, injuryInput{}, false
	}
	var requestKey *uuid.UUID
	if req.RequestKey != nil && *req.RequestKey != uuid.Nil {
		requestKey = req.RequestKey
	}
	title := strings.TrimSpace(req.Title)
	if kind == "practice" {
		title = practiceTitle(practice.Event, practice.EventOther, practice.StartsAt)
	}
	return db.CreatePostParams{
		Title:               title,
		Body:                strings.TrimSpace(req.Body),
		Kind:                kind,
		YoutubeVideoID:      youtubeID,
		YoutubeThumbnailUrl: youtubeThumb,
		CloudinaryPublicID:  publicID,
		RequestKey:          requestKey,
	}, recruitment, practice, injury, true
}

func (s *Server) createPost(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	params, recruitment, practice, injury, ok := s.parsePostReq(w, r, "")
	if !ok {
		return
	}
	if s.replayPost(w, r, p.ID, params.RequestKey) {
		return
	}
	if params.Kind == "recruitment" {
		s.createRecruitment(w, r, p, params, recruitment)
		return
	}
	if params.Kind == "practice" {
		s.createPractice(w, r, p, params, practice)
		return
	}
	if params.Kind == "injury" {
		// ケガの投稿は、部位のグループ(POST /v1/injury/groups/{part}/posts)から書く。
		_ = injury
		FieldError(w, map[string]string{"kind": "ケガの投稿は、部位のグループから書いてください"})
		return
	}
	params.ID = uuid.New()
	params.AuthorID = p.ID
	if params.Kind == "video" {
		publicID := ""
		if params.CloudinaryPublicID != nil {
			publicID = *params.CloudinaryPublicID
		}
		if !s.uploadIssuedToMe(w, r, p.ID, publicID, "video_public_id", "動画") {
			return
		}
		if err := s.cloud.Ready(r.Context(), publicID); err != nil {
			s.purgeRejectedUpload(err, "video", publicID)
			writeVideoReadyError(w, err)
			return
		}
	}
	if params.Kind == "text" && params.CloudinaryPublicID != nil {
		if !s.uploadIssuedToMe(w, r, p.ID, *params.CloudinaryPublicID, "cloudinary_public_id", "写真") {
			return
		}
		if err := s.cloud.ImageReady(r.Context(), *params.CloudinaryPublicID); err != nil {
			s.purgeRejectedUpload(err, "image", *params.CloudinaryPublicID)
			writeAssetReadyError(w, err, "写真")
			return
		}
	}
	row, err := s.q.CreatePost(r.Context(), params)
	if err != nil {
		s.writeCreatePostError(w, r, err, params)
		return
	}
	s.generatePostTranslation(r.Context(), row.ID, params.Kind, params.Title, params.Body)
	full, err := s.q.GetPost(r.Context(), row.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	items := []postDTO{withMine(r, s.present(postFromGet(full, false)))}
	s.attachPostTranslations(r.Context(), items)
	JSON(w, http.StatusCreated, items[0])
}

func (s *Server) updatePost(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	existing, err := s.q.GetPost(r.Context(), id)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if existing.AuthorID != p.ID {
		Error(w, http.StatusForbidden, "forbidden", "編集できません")
		return
	}
	if existing.Kind == "recruitment" {
		s.updateRecruitment(w, r, p, id)
		return
	}
	if existing.Kind == "practice" {
		s.updatePractice(w, r, p, id)
		return
	}
	if existing.Kind == "injury" {
		if !s.cfg.InjuryEnabled {
			Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
			return
		}
		s.updateInjury(w, r, p, id)
		return
	}
	// 文章・自分の動画・YouTube・Instagram の投稿は、タイトルを書かなくてもよい。
	params, _, _, _, ok := s.parsePostReqTitle(w, r, "", existing.Kind == "text" || existing.Kind == "video" || existing.Kind == "youtube" || existing.Kind == "instagram")
	if !ok {
		return
	}
	if existing.Kind == "text" && existing.CloudinaryPublicID == nil && strings.TrimSpace(params.Body) == "" {
		FieldError(w, map[string]string{"body": "詳細を入力してください"})
		return
	}
	_, err = s.q.UpdatePost(r.Context(), db.UpdatePostParams{
		ID:       id,
		AuthorID: p.ID,
		Title:    params.Title,
		Body:     params.Body,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusForbidden, "forbidden", "編集できません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	s.generatePostTranslation(r.Context(), id, existing.Kind, params.Title, params.Body)
	full, err := s.q.GetPost(r.Context(), id)
	if err != nil {
		MapDBError(w, err)
		return
	}
	items := []postDTO{withMine(r, s.present(postFromGet(full, false)))}
	s.attachPostTranslations(r.Context(), items)
	JSON(w, http.StatusOK, items[0])
}

func (s *Server) deletePost(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	media := s.postMediaOf(r.Context(), id)
	n, err := s.q.SoftDeletePost(r.Context(), db.SoftDeletePostParams{ID: id, AuthorID: p.ID})
	if err != nil {
		MapDBError(w, err)
		return
	}
	if n == 0 {
		Error(w, http.StatusForbidden, "forbidden", "削除できません")
		return
	}
	s.purgeMedia(media)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listSaves(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("pagination") == "cursor" {
		s.listSavedPostsCursor(w, r)
		return
	}
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	page, per, offset := s.queryPage(r)
	keyword, codes := searchArgs(r.URL.Query().Get("q"))
	count, err := s.q.CountSavedPosts(r.Context(), db.CountSavedPostsParams{UserID: p.ID, Keyword: keyword, PrefectureCodes: codes})
	if err != nil {
		MapDBError(w, err)
		return
	}
	rows, err := s.q.ListSavedPosts(r.Context(), db.ListSavedPostsParams{
		UserID:          p.ID,
		Keyword:         keyword,
		PrefectureCodes: codes,
		LimitN:          per,
		OffsetN:         offset,
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	ids := make([]uuid.UUID, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	liked := s.likedSet(r.Context(), ids)
	items := make([]postDTO, 0, len(rows))
	for _, row := range rows {
		item := withMine(r, s.present(postFromList(db.ListPostsNewRow(row), liked[row.ID], true)))
		item.SavedByMe = true
		items = append(items, item)
	}
	s.attachPostTranslations(r.Context(), items)
	if err := s.attachRecruitmentCovers(r.Context(), items); err != nil {
		MapDBError(w, err)
		return
	}
	if err := s.attachPracticeSummaries(r.Context(), items); err != nil {
		MapDBError(w, err)
		return
	}
	if err := s.attachInjurySummaries(r.Context(), items); err != nil {
		MapDBError(w, err)
		return
	}
	if !s.cfg.InjuryEnabled {
		items = filterClosedInjuryPosts(items)
	}
	JSON(w, http.StatusOK, map[string]any{"posts": items, "meta": meta{Page: int(page), PerPage: int(per), Total: count}})
}

func (s *Server) savePost(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	post, ok := s.getReadablePost(w, r, id)
	if !ok {
		return
	}
	if !s.communityInteractionAllowed(post.Kind) {
		Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
		return
	}
	if _, err := s.q.InsertSave(r.Context(), db.InsertSaveParams{PostID: id, UserID: p.ID}); err != nil {
		MapDBError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) unsavePost(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	if _, err := s.q.DeleteSave(r.Context(), db.DeleteSaveParams{PostID: id, UserID: p.ID}); err != nil {
		MapDBError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) likePost(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	post, ok := s.getReadablePost(w, r, id)
	if !ok {
		return
	}
	if !s.communityInteractionAllowed(post.Kind) {
		Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
		return
	}
	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	defer tx.Rollback(r.Context())
	q := s.q.WithTx(tx)
	n, err := q.InsertLike(r.Context(), db.InsertLikeParams{PostID: id, UserID: p.ID})
	if err != nil {
		MapDBError(w, err)
		return
	}
	// 新しくいいねが入ったときだけ、投稿者へ post_like を通知する(本体 #608)。
	// 再押しと自分の投稿への自分のいいねは通知しない。設定はコメントと同じ comment に従う。
	var jobs []uuid.UUID
	var pushes []postPush
	if n > 0 {
		if err := q.IncrementLikeCount(r.Context(), id); err != nil {
			MapDBError(w, err)
			return
		}
		if post.AuthorID != p.ID {
			if err := enqueuePostNotification(r.Context(), q, &jobs, post.AuthorID, "post_like", id, nil, nil); err != nil {
				MapDBError(w, err)
				return
			}
			pushes = append(pushes, postPush{post.AuthorID, notifyComment, postPushMessage("いいねがありました", id)})
		}
	}
	if err := tx.Commit(r.Context()); err != nil {
		MapDBError(w, err)
		return
	}
	s.runNotificationJobs(r.Context(), jobs)
	s.sendPostPushes(r.Context(), pushes)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) unlikePost(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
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
	n, err := q.DeleteLike(r.Context(), db.DeleteLikeParams{PostID: id, UserID: p.ID})
	if err != nil {
		MapDBError(w, err)
		return
	}
	if n > 0 {
		if err := q.DecrementLikeCount(r.Context(), id); err != nil {
			MapDBError(w, err)
			return
		}
	}
	if err := tx.Commit(r.Context()); err != nil {
		MapDBError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func commentJSON(r *http.Request, id, postID, authorID uuid.UUID, body string, created, updated interface{}, parentID, replyToID *uuid.UUID) map[string]any {
	uid, ok := UserID(r.Context())
	return map[string]any{
		"id":          id,
		"post_id":     postID,
		"body":        body,
		"mine":        ok && uid == authorID,
		"parent_id":   parentID,
		"reply_to_id": replyToID,
		"created_at":  created,
		"updated_at":  updated,
	}
}

// replyToName は返信先コメントの投稿者を表示用の名前にする。
// 投稿者は「投稿者」、閲覧者本人は「あなた」、それ以外は「匿名」。
// コメントは匿名の場なので、識別名は出さない。
func replyToName(viewer uuid.UUID, viewerOK bool, postAuthor, target uuid.UUID) string {
	switch {
	case viewerOK && target == viewer:
		return "あなた"
	case target == postAuthor:
		return "投稿者"
	default:
		return "匿名"
	}
}

func (s *Server) listComments(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	post, ok := s.getReadablePost(w, r, id)
	if !ok {
		return
	}
	page, per, offset := s.queryPage(r)
	total, err := s.q.CountComments(r.Context(), id)
	if err != nil {
		MapDBError(w, err)
		return
	}
	rows, err := s.q.ListComments(r.Context(), db.ListCommentsParams{PostID: id, Limit: per, Offset: offset})
	if err != nil {
		MapDBError(w, err)
		return
	}
	viewer, viewerOK := UserID(r.Context())
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		c := commentJSON(r, row.ID, row.PostID, row.AuthorID, row.Body, row.CreatedAt, row.UpdatedAt, row.ParentID, row.ReplyToID)
		c["author_name"] = replyToName(viewer, viewerOK, post.AuthorID, row.AuthorID)
		if row.ReplyToID != nil {
			if row.ReplyToRemoved || row.ReplyToAuthorID == nil {
				c["reply_to_name"] = nil
				c["reply_to_removed"] = true
			} else {
				c["reply_to_name"] = replyToName(viewer, viewerOK, post.AuthorID, *row.ReplyToAuthorID)
				c["reply_to_removed"] = false
			}
		}
		out = append(out, c)
	}
	JSON(w, http.StatusOK, map[string]any{"comments": out, "meta": meta{Page: int(page), PerPage: int(per), Total: total}})
}

type commentReq struct {
	Body      string     `json:"body"`
	ReplyToID *uuid.UUID `json:"reply_to_id"`
}

func (s *Server) createComment(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	postID, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	post, ok := s.getReadablePost(w, r, postID)
	if !ok {
		return
	}
	// コミュニティ閉鎖中は、大会実況（kind=meet）とケガ有効時のケガ投稿以外への
	// コメント作成を無いものとして扱う（本体 #1962）。
	if !s.communityInteractionAllowed(post.Kind) {
		Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
		return
	}
	allowed, err := s.practiceCommentAllowed(r.Context(), post, p.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if !allowed {
		Error(w, http.StatusForbidden, "forbidden", "募集が終了したためコメントできません")
		return
	}
	var req commentReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	if e := Body(req.Body, 2000); e != "" {
		FieldError(w, map[string]string{"body": e})
		return
	}
	if e := meetCommentContactError(post.Kind, req.Body); e != "" {
		FieldError(w, map[string]string{"body": e})
		return
	}
	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	defer tx.Rollback(r.Context())
	q := s.q.WithTx(tx)
	// 返信は1階層に固定する。親は常に最上位コメント、宛先は返信先のコメント。
	var parentID *uuid.UUID
	var replyAuthor *uuid.UUID
	if req.ReplyToID != nil {
		target, err := q.GetComment(r.Context(), *req.ReplyToID)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && target.PostID != postID) {
			Error(w, http.StatusBadRequest, "validation_error", "返信先のコメントが見つかりません")
			return
		}
		if err != nil {
			MapDBError(w, err)
			return
		}
		parentID = target.ParentID
		if parentID == nil {
			parentID = &target.ID
		}
		replyAuthor = &target.AuthorID
	}
	c, err := q.CreateComment(r.Context(), db.CreateCommentParams{
		ID:        uuid.New(),
		PostID:    postID,
		AuthorID:  p.ID,
		Body:      strings.TrimSpace(req.Body),
		ParentID:  parentID,
		ReplyToID: req.ReplyToID,
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	if err := q.IncrementCommentCount(r.Context(), postID); err != nil {
		MapDBError(w, err)
		return
	}
	// 返信先のコメント主には comment_reply、投稿者には comment を通知する。
	// 同一人物が両方に当たる場合は comment_reply だけにして二重通知を避ける。
	var jobs []uuid.UUID
	var pushes []postPush
	if replyAuthor != nil && *replyAuthor != p.ID {
		if err := enqueuePostNotification(r.Context(), q, &jobs, *replyAuthor, "comment_reply", postID, &c.ID, nil); err != nil {
			MapDBError(w, err)
			return
		}
		pushes = append(pushes, postPush{*replyAuthor, notifyComment, postPushMessage("あなたのコメントに返信がありました", postID)})
	}
	if post.AuthorID != p.ID && (replyAuthor == nil || *replyAuthor != post.AuthorID) {
		if err := enqueuePostNotification(r.Context(), q, &jobs, post.AuthorID, "comment", postID, &c.ID, nil); err != nil {
			MapDBError(w, err)
			return
		}
		pushes = append(pushes, postPush{post.AuthorID, notifyComment, postPushMessage("コメントがありました", postID)})
	}
	if err := tx.Commit(r.Context()); err != nil {
		MapDBError(w, err)
		return
	}
	s.runNotificationJobs(r.Context(), jobs)
	s.sendPostPushes(r.Context(), pushes)
	JSON(w, http.StatusCreated, commentJSON(r, c.ID, c.PostID, c.AuthorID, c.Body, c.CreatedAt, c.UpdatedAt, c.ParentID, c.ReplyToID))
}

// meetCommentContactError は、大会実況スレッド（kind=meet）へのコメントに連絡先らしきもの（URL・メール・電話番号・
// SNS の ID）があれば、本文の欄に出すエラー文を返す（本体 #2193）。判定は添削回答と同じ looksLikeContact で、
// 応援の言葉や記録（「10.52」「ラップ 12.1 12.3」など）は止めない。コミュニティの投稿・ケガ投稿へのコメントは対象外。
// 表示は文字のみで自動リンクしない現行仕様はそのまま。
func meetCommentContactError(kind, body string) string {
	if kind == "meet" && looksLikeContact(body) {
		return "URL・メールアドレス・電話番号・SNS の ID など、連絡先らしきものは書けません"
	}
	return ""
}

func (s *Server) updateComment(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	var req commentReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	if e := Body(req.Body, 2000); e != "" {
		FieldError(w, map[string]string{"body": e})
		return
	}
	// 実況コメントは編集でも連絡先チェックを通す（本体 #2193）。自分のコメントでなければ下の更新が 403 にする。
	var kind string
	err := s.pool.QueryRow(r.Context(), `SELECT p.kind FROM comments c JOIN posts p ON p.id = c.post_id WHERE c.id = $1`, id).Scan(&kind)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		MapDBError(w, err)
		return
	}
	if e := meetCommentContactError(kind, req.Body); e != "" {
		FieldError(w, map[string]string{"body": e})
		return
	}
	c, err := s.q.UpdateComment(r.Context(), db.UpdateCommentParams{
		ID:       id,
		AuthorID: p.ID,
		Body:     strings.TrimSpace(req.Body),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusForbidden, "forbidden", "編集できません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, commentJSON(r, c.ID, c.PostID, c.AuthorID, c.Body, c.CreatedAt, c.UpdatedAt, c.ParentID, c.ReplyToID))
}

func (s *Server) deleteComment(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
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
	c, err := q.GetComment(r.Context(), id)
	if err != nil {
		MapDBError(w, err)
		return
	}
	n, err := q.SoftDeleteComment(r.Context(), db.SoftDeleteCommentParams{ID: id, AuthorID: p.ID})
	if err != nil {
		MapDBError(w, err)
		return
	}
	if n == 0 {
		Error(w, http.StatusForbidden, "forbidden", "削除できません")
		return
	}
	if err := q.DecrementCommentCount(r.Context(), c.PostID); err != nil {
		MapDBError(w, err)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		MapDBError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type reportReq struct {
	TargetType string `json:"target_type"`
	TargetID   string `json:"target_id"`
	Reason     string `json:"reason"`
	Detail     string `json:"detail"`
}

func (s *Server) createReport(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	var req reportReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	fields := map[string]string{}
	if e := TargetType(req.TargetType); e != "" {
		fields["target_type"] = e
	}
	tid, err := uuid.Parse(req.TargetID)
	if err != nil {
		fields["target_id"] = "IDが不正です"
	}
	reviewSafety := req.TargetType == "review_response" && (req.Reason == "child_safety" || req.Reason == "off_platform_contact")
	if e := ReportReason(req.Reason); !reviewSafety && e != "" {
		fields["reason"] = e
	}
	if e := ReportDetail(req.Detail); e != "" {
		fields["detail"] = e
	}
	if len(fields) > 0 {
		FieldError(w, fields)
		return
	}
	if req.TargetType == "coaching_consultation" {
		s.reportConsultation(w, r, p.ID, tid, req.Reason, req.Detail, false)
		return
	}
	// 投稿とコメントは、本人が読めるものだけ通報できる(ない ID や消えたもので運営の一覧を埋めさせない)。
	if req.TargetType == "post" {
		if _, ok := s.getReadablePost(w, r, tid); !ok {
			return
		}
	}
	if req.TargetType == "comment" {
		c, err := s.q.GetComment(r.Context(), tid)
		if err != nil {
			MapDBError(w, err)
			return
		}
		if _, ok := s.getReadablePost(w, r, c.PostID); !ok {
			return
		}
	}
	if req.TargetType == "injury_note" {
		public, err := s.q.InjuryNoteIsPublic(r.Context(), tid)
		if err != nil {
			MapDBError(w, err)
			return
		}
		if !public {
			Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
			return
		}
	}
	if req.TargetType == "practice_rating" {
		reportable, err := s.q.PracticeRatingReportable(r.Context(), tid)
		if err != nil {
			MapDBError(w, err)
			return
		}
		if !reportable {
			Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
			return
		}
	}
	var retentionLock uuid.UUID
	if req.TargetType == "review_response" {
		ok, err := s.q.ReviewResponseReportable(r.Context(), db.ReviewResponseReportableParams{RequestID: tid, RequesterID: p.ID})
		if err != nil {
			MapDBError(w, err)
			return
		}
		if !ok {
			Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
			return
		}
		retentionLock = tid
	}
	minorContract := false
	if req.TargetType == "coaching_message" {
		m, err := s.q.GetCoachingMessageContract(r.Context(), tid)
		// 自分の契約のやりとり欄の、相手が送った1通だけ通報できる。
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && ((m.RequesterID != p.ID && m.CoachID != p.ID) || (m.SenderID != nil && *m.SenderID == p.ID))) {
			Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
			return
		}
		if err != nil {
			MapDBError(w, err)
			return
		}
		minorContract = m.Minor
		retentionLock = m.ContractID
	}
	params := db.CreateReportParams{
		ID:         uuid.New(),
		ReporterID: p.ID,
		TargetType: req.TargetType,
		TargetID:   tid,
		Reason:     req.Reason,
		Detail:     strings.TrimSpace(req.Detail),
	}
	ctx := r.Context()
	var row db.CreateReportRow
	err = s.txRaw(ctx, func(q *db.Queries, tx pgx.Tx) error {
		if err := checkReportLimit(ctx, tx, p.ID, false); err != nil {
			return err
		}
		if retentionLock != uuid.Nil {
			if err := q.LockConsultationRoot(ctx, retentionLock); err != nil {
				return err
			}
		}
		var err error
		row, err = q.CreateReport(ctx, params)
		return err
	})
	if errors.Is(err, errContactReportLimit) {
		writeContactReportLimit(w, "report")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	if minorContract {
		s.notifyAdminsMinorReport(r.Context())
	}
	s.notifyReportOperator(r.Context(), row.ID, row.TargetType, row.Reason, false, minorContract, row.CreatedAt)
	JSON(w, http.StatusCreated, row)
}

func (s *Server) myReports(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	postID, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	rows, err := s.q.ListMyReportedTargets(r.Context(), db.ListMyReportedTargetsParams{ReporterID: p.ID, PostID: postID})
	if err != nil {
		MapDBError(w, err)
		return
	}
	post := false
	commentIDs := []uuid.UUID{}
	for _, row := range rows {
		if row.TargetType == "post" {
			post = true
		} else {
			commentIDs = append(commentIDs, row.TargetID)
		}
	}
	JSON(w, http.StatusOK, map[string]any{"post": post, "comment_ids": commentIDs})
}

func (s *Server) listReports(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	page, per, offset := s.queryPage(r)
	total, err := s.q.CountReports(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	openTotal, err := s.q.CountOpenReports(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	rows, err := s.q.ListAdminReports(r.Context(), db.ListAdminReportsParams{Limit: per, Offset: offset})
	if err != nil {
		MapDBError(w, err)
		return
	}
	if rows == nil {
		rows = []db.ListAdminReportsRow{}
	}
	JSON(w, http.StatusOK, map[string]any{"reports": rows, "open_total": openTotal, "meta": meta{Page: int(page), PerPage: int(per), Total: total}})
}

func (s *Server) hidePost(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	n, err := s.q.HidePost(r.Context(), id)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if n == 0 {
		Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type inquiryReq struct {
	Category string `json:"category"`
	Subject  string `json:"subject"`
	Body     string `json:"body"`
	Source   string `json:"source"`
	Email    string `json:"email"`
}

func inquirySource(v string) string {
	if v == "" {
		return "contact"
	}
	return v
}

func (s *Server) createInquiry(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	var req inquiryReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	fields := map[string]string{}
	if e := InquiryCategory(req.Category); e != "" {
		fields["category"] = e
	}
	if e := InquirySubject(req.Subject); e != "" {
		fields["subject"] = e
	}
	if e := Body(req.Body, 2000); e != "" {
		fields["body"] = e
	}
	if e := InquirySource(inquirySource(req.Source)); e != "" {
		fields["source"] = e
	}
	source := inquirySource(req.Source)
	var email *string
	if source == "contact" {
		if e := ContactEmail(req.Email); e != "" {
			fields["email"] = e
		} else {
			v := strings.TrimSpace(req.Email)
			email = &v
		}
	}
	if len(fields) > 0 {
		FieldError(w, fields)
		return
	}
	var row db.CreateInquiryRow
	err := s.txRaw(r.Context(), func(q *db.Queries, tx pgx.Tx) error {
		if err := checkInquiryLimit(r.Context(), tx, p.ID, source); err != nil {
			return err
		}
		var err error
		row, err = q.CreateInquiry(r.Context(), db.CreateInquiryParams{
			ID:           uuid.New(),
			UserID:       p.ID,
			Category:     req.Category,
			Subject:      strings.TrimSpace(req.Subject),
			Body:         strings.TrimSpace(req.Body),
			Source:       source,
			ContactEmail: email,
		})
		return err
	})
	if errors.Is(err, errContactReportLimit) {
		writeContactReportLimit(w, "inquiry")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	s.notifyInquiry(r.Context(), row.ID.String(), source, row.Category, row.CreatedAt)
	JSON(w, http.StatusCreated, row)
}

func (s *Server) listMyInquiries(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	page, per, offset := s.queryPage(r)
	total, err := s.q.CountMyInquiries(r.Context(), p.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	rows, err := s.q.ListMyInquiries(r.Context(), db.ListMyInquiriesParams{
		UserID: p.ID,
		Limit:  per,
		Offset: offset,
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	if rows == nil {
		rows = []db.ListMyInquiriesRow{}
	}
	JSON(w, http.StatusOK, map[string]any{
		"inquiries": rows,
		"meta":      meta{Page: int(page), PerPage: int(per), Total: total},
	})
}

func (s *Server) listInquiries(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	source := inquirySource(r.URL.Query().Get("source"))
	if e := InquirySource(source); e != "" {
		FieldError(w, map[string]string{"source": e})
		return
	}
	page, per, offset := s.queryPage(r)
	total, err := s.q.CountAdminInquiries(r.Context(), source)
	if err != nil {
		MapDBError(w, err)
		return
	}
	rows, err := s.q.ListAdminInquiries(r.Context(), db.ListAdminInquiriesParams{Source: source, Limit: per, Offset: offset})
	if err != nil {
		MapDBError(w, err)
		return
	}
	if rows == nil {
		rows = []db.ListAdminInquiriesRow{}
	}
	if source == "feedback" || source == "contact" {
		// 表示ページにかかわらず、このタブ全体を既読にする。更新に失敗しても一覧は返すが、
		// 失敗を握り潰すと赤い印が消えないまま気づけない（#2460）のでログに残す。
		if err := s.q.MarkAdminInquiriesSeen(r.Context(), source); err != nil {
			slog.Warn("mark admin inquiries seen", "event", "admin_inquiries_seen_failed", "source", source, "err", err)
		}
	}
	JSON(w, http.StatusOK, map[string]any{
		"inquiries": rows,
		"meta":      meta{Page: int(page), PerPage: int(per), Total: total},
	})
}

// respondInquiry は、問い合わせ（特商法の開示請求を含む）への応答を記録する。
// 請求と応答の日時の証跡のため、応答の内容・応答者・応答日時を残す。再応答は上書きする。
func (s *Server) respondInquiry(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	var req struct {
		Response string `json:"response"`
	}
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	body := strings.TrimSpace(req.Response)
	if e := Body(body, 2000); e != "" {
		FieldError(w, map[string]string{"response": e})
		return
	}
	row, err := s.q.RecordInquiryResponse(r.Context(), db.RecordInquiryResponseParams{
		ID:           id,
		ResponseBody: &body,
		ResponderID:  &admin.ID,
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, row)
}

func (s *Server) hideComment(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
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
	c, err := q.GetComment(r.Context(), id)
	if err != nil {
		MapDBError(w, err)
		return
	}
	n, err := q.HideComment(r.Context(), id)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if n == 0 {
		Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
		return
	}
	if err := q.DecrementCommentCount(r.Context(), c.PostID); err != nil {
		MapDBError(w, err)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		MapDBError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
