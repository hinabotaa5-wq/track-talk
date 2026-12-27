package httpx

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/mail"
	"github.com/jackc/pgx/v5"
)

// errMailInFlight は、同じ冪等キーのメールを別の処理が送っている最中（claim から10分以内・未送信）であること。
// 呼び出し側の再試行に任せる（送ったかどうか分からないまま二重に送らない）。
// mailRecordTimeout は、送信の前後で送信記録を書くときの上限。呼び出し元の取り消しとは切り離す。
const mailRecordTimeout = 3 * time.Second

var errMailInFlight = errors.New("mail: same idempotency key is being sent")

// sendMailOnce は、冪等キー付きのメールを送信経路（Gmail SMTP／Resend）によらず1回だけ送る（本体 #1998）。
// 冪等は7日間だけ。7日を超えて一度だけにしたいメールは、期間や状態をキーに含めるか、送信済み状態を本体側に残すこと。
//
//  1. キーを mail_sends に claim する。
//  2. 送信済みなら送らずに成功を返す。claim から10分以内の未送信（送信中）なら errMailInFlight。10分を過ぎた claim は奪い直す。
//  3. 送れたら sent_at を付ける。送れなければ自分の claim を消し、次の再試行で送れるようにする。
//
// 記録は呼び出し側の DB トランザクションの外（pool から直接）で書く。呼び出し側がロールバックしても
// 送った記録が消えず、再試行で二重に送らないようにするため。キーが空の送信（毎回別に送るもの）はそのまま送る。
func (s *Server) sendMailOnce(ctx context.Context, m mail.Message, key string) error {
	if key == "" || s.pool == nil {
		return s.mail.Send(ctx, m, key)
	}
	if !s.mail.Configured() {
		// 未設定なら claim せずに従来どおりのエラーを返す（記録を残すと設定後に送れなくなる）。
		return s.mail.Send(ctx, m, key)
	}
	q := db.New(s.pool)
	claimedAt, err := q.ClaimMailSend(ctx, key)
	if errors.Is(err, pgx.ErrNoRows) {
		row, err := q.GetMailSend(ctx, key)
		if err != nil {
			return err
		}
		if row.SentAt != nil {
			return nil
		}
		return errMailInFlight
	}
	if err != nil {
		return err
	}
	if err := s.mail.Send(ctx, m, key); err != nil {
		// 消せなくても10分で奪い直せるので、送信の失敗をそのまま返す。
		releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mailRecordTimeout)
		defer cancel()
		_ = q.ReleaseMailClaim(releaseCtx, db.ReleaseMailClaimParams{IdempotencyKey: key, ClaimedAt: claimedAt})
		return err
	}
	markCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mailRecordTimeout)
	defer cancel()
	// 送った後に記録できなかったときは送信自体は成功として返す（失敗にすると呼び出し側がもう一度送る）。
	// claim は残るので、10分のあいだは同じキーの再送も止まる。
	if err := q.MarkMailSent(markCtx, key); err != nil {
		slog.Warn("mail sent but send record not marked", "err", err)
	}
	return nil
}
