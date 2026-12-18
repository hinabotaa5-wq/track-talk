package httpx

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/push"
	"github.com/jackc/pgx/v5"
)

// 運営から全員へのお知らせ。管理者画面から、全員のベルと、通知をオンにした人の端末へ送る(本人の設定に従う)。
// プッシュは届いたら取り消せないので、自分への試し送信、送る人数の確認、「送信」の入力、
// 同じ id・同じ文面の二重送信の拒否で、送り間違いを防ぐ。
const (
	announcementTitleMax = 40
	announcementBodyMax  = 200
	// 英語欄は任意（英語化 R-11）。空なら英語表示の利用者にも日本語が届くため、
	// 管理画面で空欄警告を出す。長さは英語の方が長くなる分だけ広く取る。
	announcementTitleEnMax = 80
	announcementBodyEnMax  = 400
	announcementURLMax     = 200
	// 届かないまま3日たったら、もう出さない。
	announcementTTL = 72 * time.Hour
	// 送り終えるまでの上限。管理者画面の接続が切れても、ここまでは送り続ける。
	announcementSendTimeout = 30 * time.Minute
	// 送信のときに入力してもらう言葉。画面だけでなく API でも確かめる。
	announcementConfirmWord = "送信"
)

type announcementReq struct {
	Push    bool   `json:"push"`
	ID      string `json:"id"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	TitleEn string `json:"title_en"`
	BodyEn  string `json:"body_en"`
	URL     string `json:"url"`
	Confirm string `json:"confirm"`
}

type announcementInput struct {
	title, body, titleEn, bodyEn, url string
}

// announcementPath は、タップしたときに開くサイト内のパスか。外のサイトへは飛ばさない。
func announcementPath(v string) bool {
	if !strings.HasPrefix(v, "/") || strings.HasPrefix(v, "//") || strings.ContainsAny(v, "\\ \t\r\n") || len(v) > announcementURLMax {
		return false
	}
	u, err := url.Parse(v)
	return err == nil && u.Scheme == "" && u.Host == ""
}

func validateAnnouncement(req announcementReq) (announcementInput, map[string]string) {
	in := announcementInput{
		title:   strings.TrimSpace(req.Title),
		body:    strings.TrimSpace(req.Body),
		titleEn: strings.TrimSpace(req.TitleEn),
		bodyEn:  strings.TrimSpace(req.BodyEn),
		url:     strings.TrimSpace(req.URL),
	}

	fields := map[string]string{}
	if n := utf8.RuneCountInString(in.title); n < 1 || n > announcementTitleMax {
		fields["title"] = "見出しは1〜40文字で入力してください"
	}
	if n := utf8.RuneCountInString(in.body); n < 1 || n > announcementBodyMax {
		fields["body"] = "本文は1〜200文字で入力してください"
	}
	if n := utf8.RuneCountInString(in.titleEn); n > announcementTitleEnMax {
		fields["title_en"] = "英語の見出しは80文字以内で入力してください"
	}
	if n := utf8.RuneCountInString(in.bodyEn); n > announcementBodyEnMax {
		fields["body_en"] = "英語の本文は400文字以内で入力してください"
	}
	if !announcementPath(in.url) {
		fields["url"] = "開くページは / から始まるサイト内のパスで入力してください"
	}
	return in, fields
}

func announcementMessage(id string, in announcementInput) push.Message {
	return push.Message{Title: in.title, Body: in.body, URL: in.url, Tag: "announcement-" + id}
}

// announcementMessageFor は受信者の表示言語で見出し・本文を選ぶ（R-11）。
// 英語欄が空の項目は日本語のまま（管理画面の空欄警告で気づける形）。
func announcementMessageFor(id string, in announcementInput, locale string) push.Message {
	msg := announcementMessage(id, in)
	if normalizeLocale(locale) == "en" {
		if in.titleEn != "" {
			msg.Title = in.titleEn
		}
		if in.bodyEn != "" {
			msg.Body = in.bodyEn
		}
	}
	return msg
}

func optionalAnnouncementText(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

func sameOptionalText(stored *string, v string) bool {
	if stored == nil {
		return v == ""
	}
	return *stored == v
}

// adminAnnouncementRecipients は、送る前に確認画面へ出す人数を返す。
func (s *Server) adminAnnouncementRecipients(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	c, _ := findNotificationCategory(notifyAnnouncement)
	row, err := s.q.CountAnnouncementRecipients(r.Context(), c.PushDefault)
	if err != nil {
		MapDBError(w, err)
		return
	}
	pushCount := row.Push
	if !s.push.Configured() {
		pushCount = 0
	}
	JSON(w, http.StatusOK, map[string]any{"in_app": row.InApp, "push": pushCount, "push_configured": s.push.Configured()})
}

func (s *Server) adminListAnnouncements(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	rows, err := s.q.ListAnnouncements(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	if rows == nil {
		rows = []db.Announcement{}
	}
	JSON(w, http.StatusOK, map[string]any{"announcements": rows})
}

// adminTestAnnouncement は、送る前の見え方を確かめるため、管理者自身のベルと端末にだけ送る。
func (s *Server) adminTestAnnouncement(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	var req announcementReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	in, fields := validateAnnouncement(req)
	if len(fields) > 0 {
		FieldError(w, fields)
		return
	}
	testMsg := announcementMessageFor("test", in, s.recipientLocale(r.Context(), p.ID))
	if err := s.q.InsertMessageNotification(r.Context(), db.InsertMessageNotificationParams{
		ID:          uuid.New(),
		RecipientID: p.ID,
		Title:       &testMsg.Title,
		Body:        &testMsg.Body,
		Url:         &in.url,
	}); err != nil {
		MapDBError(w, err)
		return
	}
	sent := 0
	if req.Push && s.push.Configured() {
		n, err := s.sendPush(r.Context(), p.ID, testMsg, 10*time.Minute)
		if err != nil {
			MapDBError(w, err)
			return
		}
		sent = n
	}
	JSON(w, http.StatusOK, map[string]any{"push_sent": sent})
}

// adminSendAnnouncement は全員へ送る。ベルに入れ終えてからプッシュを送り、送った人数を返す。
func (s *Server) adminSendAnnouncement(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	var req announcementReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	id, err := uuid.Parse(req.ID)
	if err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "送信の id が不正です")
		return
	}
	in, fields := validateAnnouncement(req)
	if strings.TrimSpace(req.Confirm) != announcementConfirmWord {
		fields["confirm"] = "確認のため「送信」と入力してください"
	}
	if len(fields) > 0 {
		FieldError(w, fields)
		return
	}

	// 同じ id が送り済み・送信中なら、終わっていない同じ内容は未送信分だけ送り直す（本体 #421 F11）。
	// 取り消したもの・内容が違うもの・送り終えたものは、従来どおり送らない。
	var inApp int64
	resumePush := int32(0)
	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	defer tx.Rollback(r.Context())
	q := s.q.WithTx(tx)
	if _, err := q.CreateAnnouncement(r.Context(), db.CreateAnnouncementParams{
		ID:       id,
		SenderID: &p.ID,
		Title:    in.title,
		Body:     in.body,
		Url:      in.url,
		TitleEn:  optionalAnnouncementText(in.titleEn),
		BodyEn:   optionalAnnouncementText(in.bodyEn),
	}); err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			MapDBError(w, err)
			return
		}
		existing, gerr := s.q.GetAnnouncement(r.Context(), id)
		if gerr != nil {
			MapDBError(w, gerr)
			return
		}
		if !req.Push || retiredNewCoachAnnouncement(existing) || existing.CanceledAt != nil ||
			existing.Title != in.title || existing.Body != in.body || existing.Url != in.url || existing.FinishedAt != nil ||
			!sameOptionalText(existing.TitleEn, in.titleEn) || !sameOptionalText(existing.BodyEn, in.bodyEn) {
			Error(w, http.StatusConflict, "conflict", "このお知らせはもう送りました")
			return
		}
		resumePush = existing.PushRecipients
		if n, err := s.q.CountAnnouncementNotifications(r.Context(), &id); err != nil {
			MapDBError(w, err)
			return
		} else {
			inApp = n
		}
		// 送り直しも運営の操作として、送る前に対象つきで残す（本体 #1420）。書けなければ送らない。
		before := map[string]any{"in_app_count": inApp, "push_recipients": existing.PushRecipients}
		if err := recordAdminAction(r.Context(), s.q, r, p.ID, "announcement.resend", "announcement", id, before, map[string]any{"push": req.Push}); err != nil {
			MapDBError(w, err)
			return
		}
	} else {
		// 新しく送るお知らせは、同じ文面を24時間以内に自分へ試し送信していなければ送らない（穴調査 8-4）。
		// 画面の文言で促すだけだったのを API でも強制する。送り直し（上の分岐）は作成時に確かめ済み。
		testMsg := announcementMessageFor("test", in, s.recipientLocale(r.Context(), p.ID))
		tested, terr := q.HasRecentAnnouncementTest(r.Context(), db.HasRecentAnnouncementTestParams{
			RecipientID: p.ID, Title: &testMsg.Title, Body: &testMsg.Body, Url: &in.url,
		})
		if terr != nil {
			MapDBError(w, terr)
			return
		}
		if !tested {
			Error(w, http.StatusConflict, "test_required", "先に同じ文面を自分に試し送信してください")
			return
		}
		if n, err := s.q.RecentSameAnnouncement(r.Context(), db.RecentSameAnnouncementParams{Title: in.title, Body: in.body}); err != nil {
			MapDBError(w, err)
			return
		} else if n > 0 {
			Error(w, http.StatusConflict, "conflict", "同じ内容のお知らせを1時間以内に送っています")
			return
		}
		var err error
		inApp, err = q.InsertAnnouncementNotifications(r.Context(), id)
		if err != nil {
			MapDBError(w, err)
			return
		}
		if err := q.SetAnnouncementInAppCount(r.Context(), db.SetAnnouncementInAppCountParams{ID: id, InAppCount: int32(inApp)}); err != nil {
			MapDBError(w, err)
			return
		}
		// 作ったお知らせを対象に、ベルへ入れたのと同じトランザクションで残す（本体 #1420）。
		// 書けなければベルにも入れず、プッシュも送らない。本文・題名は残さない（announcements の行で引ける）。
		if err := recordAdminAction(r.Context(), q, r, p.ID, "announcement.send", "announcement", id, nil, map[string]any{"in_app_count": inApp, "push": req.Push}); err != nil {
			MapDBError(w, err)
			return
		}
		// Atomically finish bell-only announcements so a retry can never enable push.
		if !req.Push {
			if err := q.FinishAnnouncement(r.Context(), db.FinishAnnouncementParams{ID: id}); err != nil {
				MapDBError(w, err)
				return
			}
		}
		if err := tx.Commit(r.Context()); err != nil {
			MapDBError(w, err)
			return
		}
	}

	if !req.Push {
		JSON(w, http.StatusOK, map[string]any{"id": id, "in_app": inApp, "push_recipients": 0})
		return
	}
	// ベルに入れたあとは、管理者画面の接続が切れても最後まで送る。Cloud Run は返事のあとに CPU を絞るので、
	// 裏ではなく、このリクエストの中で送り切る。プッシュは待ちに入れて送り、
	// 途中で止まっても同じ id の送り直しで未送信分だけ送る。
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), announcementSendTimeout)
	defer cancel()
	recipients := 0
	if req.Push && s.push.Configured() {
		c, _ := findNotificationCategory(notifyAnnouncement)
		ids, err := s.q.ListPushRecipients(ctx, db.ListPushRecipientsParams{Category: notifyAnnouncement, Exclude: []uuid.UUID{}, PushDefault: c.PushDefault})
		if err != nil {
			slog.Warn("announcement: push recipients", "err", err)
		} else {
			prefix := "announcement:" + id.String() + ":"
			expiresAt := s.now().Add(announcementTTL)
			for _, rid := range ids {
				locale := "ja"
				if in.titleEn != "" || in.bodyEn != "" {
					locale = s.recipientLocale(ctx, rid)
				}
				msg := announcementMessageFor(id.String(), in, locale)
				s.enqueuePushOutbox(ctx, rid, notifyAnnouncement, msg, announcementTTL, expiresAt, prefix+rid.String())
			}
			s.drainPushOutbox(ctx)
			if counts, err := s.q.CountPushOutboxByPrefix(ctx, prefix+"%"); err != nil {
				slog.Warn("announcement: count", "err", err)
			} else {
				recipients = int(counts.Sent)
				if counts.Pending == 0 {
					if err := s.q.FinishAnnouncement(ctx, db.FinishAnnouncementParams{ID: id, PushRecipients: int32(counts.Sent)}); err != nil {
						slog.Warn("announcement: finish", "err", err)
					}
				}
			}
		}
	} else {
		// プッシュ未設定のまま送ったお知らせは、ベルだけ入って終わり。再開時は何も足さない。
		if err := s.q.FinishAnnouncement(ctx, db.FinishAnnouncementParams{ID: id, PushRecipients: resumePush}); err != nil {
			slog.Warn("announcement: finish", "err", err)
		}
	}
	JSON(w, http.StatusOK, map[string]any{"id": id, "in_app": inApp, "push_recipients": recipients})
}

// adminCancelAnnouncement は、送ったお知らせをベルから消す。届いたプッシュは取り消せない。
func (s *Server) adminCancelAnnouncement(w http.ResponseWriter, r *http.Request) {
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
	if _, err := q.CancelAnnouncement(r.Context(), id); err != nil {
		MapDBError(w, err)
		return
	}
	deleted, err := q.DeleteAnnouncementNotifications(r.Context(), &id)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"deleted": deleted})
}
