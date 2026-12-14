package mail

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
)

// 販促メール（A21）。取引メール（購入確認等）と販促メールを区別し、
// 販促メールだけにフッター（送信者表示・郵便住所・配信停止案内）を
// 付け、配信停止リストで即時抑制します。住所・連絡先は
// apps/web/lib/us-legal.ts の promotionalPostalAddress /
// supportEmailAddress と同じ値を保ちます（CAN-SPAM 表示）。
const (
	PromotionalPostalAddress = "TrackTalk, 1-4-15 Hosoda, Katsushika-ku, Tokyo, Japan"
	SupportEmailAddress      = "tracktalk.office@gmail.com"
)

// ErrSuppressed は配信停止中の宛先への販促送信を止めたことを示します。
var ErrSuppressed = errors.New("promotional email suppressed")

// RecipientHash は停止リストの最小項目である宛先ハッシュです。
// メールアドレス原文は停止リストに保持しません。
func RecipientHash(email string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(email))))
	return hex.EncodeToString(sum[:])
}

// PromotionalFooter は販促メールのフッターです（us-legal.ts の
// promotionalEmailFooter と同じ構成）。
func PromotionalFooter(unsubscribeURL string) string {
	return strings.Join([]string{
		"TrackTalk",
		PromotionalPostalAddress,
		"Questions: " + SupportEmailAddress,
		"Unsubscribe: " + unsubscribeURL,
	}, "\n")
}

// SuppressionChecker は宛先ハッシュが配信停止中かを返します。
// 確認できない場合はエラーを返し、送信側は送りません（fail-closed）。
type SuppressionChecker func(ctx context.Context, recipientHash string) (bool, error)

// SendPromotional は販促メールを1通送ります。配信停止中・停止確認
// 不能・配信停止URLなしのいずれでも送りません。フッターは本文末尾に
// 必ず付けます。取引メールは通常の Send を使い、ここを通しません。
func (c Client) SendPromotional(ctx context.Context, m Message, unsubscribeURL string, checker SuppressionChecker, idempotencyKey string) error {
	if strings.TrimSpace(unsubscribeURL) == "" {
		return errors.New("promotional email requires an unsubscribe URL")
	}
	if checker == nil {
		return errors.New("promotional email requires a suppression checker")
	}
	suppressed, err := checker(ctx, RecipientHash(m.To))
	if err != nil {
		return err
	}
	if suppressed {
		return ErrSuppressed
	}
	m.Text = strings.TrimRight(m.Text, "\n") + "\n\n--\n" + PromotionalFooter(unsubscribeURL) + "\n"
	return c.Send(ctx, m, idempotencyKey)
}
