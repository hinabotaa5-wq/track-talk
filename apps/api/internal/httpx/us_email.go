package httpx

import (
	"context"
	"log/slog"

	"github.com/hinata/track-talk/apps/api/internal/mail"
)

// A11: 米国向けメールの送信側。文面は mail.USEmail（us-copy.ts usEmail の写し）。
// 言語は注文時の表示言語（commerce_us_checkouts.language、ブラウザ自動判定）か
// 受信者の profiles.locale を呼び出し側が渡す。手動セレクタは追加しない。
// announcement は生成のみで、ここから一斉送信はしない（外部送信は運営判断）。
// 送信失敗は注文確定を巻き戻さず、ログに残す（冪等キーと送信記録 mail_sends で、再送時の二重送信を防ぐ。本体 #1998）。
func (s *Server) sendUSEmail(ctx context.Context, to string, kind mail.USEmailKind, locale, idempotencyKey string) {
	msg, ok := mail.USMessage(to, kind, locale)
	if !ok {
		return
	}
	if !s.mail.Configured() {
		slog.Warn("us email: mail not configured", "kind", string(kind))
		return
	}
	if err := s.sendMailOnce(ctx, msg, idempotencyKey); err != nil {
		slog.Error("us email: send failed", "kind", string(kind), "err", err)
	}
}
