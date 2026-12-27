package httpx

import (
	"crypto/subtle"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/jst"
	"github.com/hinata/track-talk/apps/api/internal/mail"
)

// 身元情報の閲覧通知（#431 作業1、運営者決定 2026-11-11）。
// 金庫サービスが閲覧記録のID、対象コーチの識別子、表示時刻だけをここへ渡し、
// 本体の既存のメール送信で運営者へ通知する。金庫側にはメール送信設定を置かない。
// 宛先は運営者通知と同じ設定値（OPERATOR_NOTICE_EMAIL、本体 #2180）。
// ここは身元情報の値を受け取らない（未知の項目は 400 で拒否する）ので、メール・ログ・エラーにも値は出ない。
const (
	identityViewNoticeSubject = "身元情報の閲覧通知"
	// 表示時刻として受け付ける幅。画面の時計ずれと再送を見込み、明らかに古い・未来の時刻は受け付けない。
	identityViewNoticePast   = time.Hour
	identityViewNoticeFuture = 5 * time.Minute
)

func identityViewNoticeMail(to string, coach uuid.UUID, viewedAt time.Time) mail.Message {
	return mail.Message{
		To:      to,
		Subject: identityViewNoticeSubject,
		Text: fmt.Sprintf("管理画面でコーチの身元情報が表示されました。対象コーチID：%s／時刻：%s。このメールに身元情報の値は含まれていません。心当たりがない場合はアカウント乗っ取り対応ランブックに従ってください。",
			coach, viewedAt.In(jst.Zone).Format("2006-01-02 15:04:05 JST")),
	}
}

// notifyIdentityView は金庫サービスだけが呼ぶ。ブラウザ経由に依存せず、
// access_log のIDで冪等に運営者へ通知する。身元情報の値は受け取らない。
func (s *Server) notifyIdentityView(w http.ResponseWriter, r *http.Request) {
	if len(s.cfg.IdentityNoticeToken) < 32 {
		Error(w, http.StatusServiceUnavailable, "mail_unavailable", "通知を送れませんでした")
		return
	}
	got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if subtle.ConstantTimeCompare([]byte(got), []byte(s.cfg.IdentityNoticeToken)) != 1 {
		Error(w, http.StatusUnauthorized, "unauthorized", "認証が必要です")
		return
	}
	var in struct {
		AccessLogID int64     `json:"access_log_id"`
		CoachID     uuid.UUID `json:"coach_id"`
		ViewedAt    time.Time `json:"viewed_at"`
	}
	if err := DecodeJSON(r, &in); err != nil || in.AccessLogID <= 0 || in.CoachID == uuid.Nil {
		Error(w, http.StatusBadRequest, "bad_request", "リクエストが不正です")
		return
	}
	now := time.Now()
	if in.ViewedAt.IsZero() || in.ViewedAt.Before(now.Add(-identityViewNoticePast)) || in.ViewedAt.After(now.Add(identityViewNoticeFuture)) {
		FieldError(w, map[string]string{"viewed_at": "表示時刻を確認してください"})
		return
	}
	key := fmt.Sprintf("identity-view-log-%d", in.AccessLogID)
	to, err := s.operatorNoticeRecipient()
	if err != nil {
		slog.Warn("identity view notice mail failed", "access_log_id", in.AccessLogID, "coach_id", in.CoachID, "err", err)
		Error(w, http.StatusServiceUnavailable, "mail_unavailable", "通知を送れませんでした")
		return
	}
	if err := s.sendMailOnce(r.Context(), identityViewNoticeMail(to, in.CoachID, in.ViewedAt), key); err != nil {
		slog.Warn("identity view notice mail failed", "access_log_id", in.AccessLogID, "coach_id", in.CoachID, "err", err)
		Error(w, http.StatusServiceUnavailable, "mail_unavailable", "通知を送れませんでした")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
