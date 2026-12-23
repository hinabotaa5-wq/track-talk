package httpx

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/hinata/track-talk/apps/api/internal/jst"
	"github.com/hinata/track-talk/apps/api/internal/mail"
)

// 管理者ログインの運営者通知（本体 #2183）。
// 管理画面の API（requireAdmin）を、二段階認証まで済ませた管理者が新しいログイン（JWT の session_id）で初めて使ったときに、
// 既存の運営者通知の経路（notifyOperatorNotice）で1通知らせる。不正なセッション利用に、記録の閲覧以外で気づけるようにする。
// - 同じ管理者の短時間の再ログインはまとめる：直近30分にその管理者の通知を送っていれば、新しいセッションでも送らない。
// - 同じセッションは1回だけ（冪等キーに session_id、プロセス内でも確かめ済みを覚えて DB を毎回引かない）。
// - メールには管理者ID・時刻・接続元IP・国だけを入れ、トークン・セッションID など認証やセッションの情報は入れない（本体 #2340）。
// - 接続元IP は運営者宛てのこのメール本文にだけ入れ、DB（mail_sends の冪等キーを含む）・ログ・外部（国判定 API 等）へは出さない。
// - 接続元IP は既存の clientIP（信頼できる前段のときだけ X-Forwarded-For の末尾）で取り、IP として解釈できない値は「不明」にする。
// - この通知は運営者本人の管理画面ログインの安全通知として、プライバシーポリシーの文面を変えずに入れている。
// - 運営者以外の人を管理者にする場合は、この通知の IP 表示についてプライバシーポリシー等の開示を必ず見直すこと。
// - 一般利用者（管理者でない人）は requireAdmin の手前で断られるので通知しない。
const (
	adminLoginNoticeSubject = "管理画面へのログインがありました"
	adminLoginNoticeWindow  = 30 * time.Minute
	// adminLoginSeenTTL は、確かめ済みのセッションをメモリに覚えておく長さ。過ぎたら捨てる（メモリを増やし続けない）。
	adminLoginSeenTTL = 24 * time.Hour
)

// adminLoginSeen は、通知を確かめ済みのセッション（管理者ID＋セッション）と確かめた時刻。ゼロ値のまま使える。
type adminLoginSeen struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

// first は key を初めて見たなら記録して true を返す。古い記録はここで捨てる。
func (a *adminLoginSeen) first(key string, now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.seen == nil {
		a.seen = map[string]time.Time{}
	}
	for k, at := range a.seen {
		if now.Sub(at) > adminLoginSeenTTL {
			delete(a.seen, k)
		}
	}
	if _, ok := a.seen[key]; ok {
		return false
	}
	a.seen[key] = now
	return true
}

func adminLoginNoticeKeyPrefix(admin uuid.UUID) string {
	return "admin-login-" + admin.String() + "-"
}

// adminLoginUnknown は、接続元IP・国が分からないときの表示。
const adminLoginUnknown = "不明"

// adminLoginIP は、通知に載せる接続元IP の表示。IP として解釈できた値だけを正規の表記で返し、
// 空・解釈できない値は「不明」にする（検証を通らない文字列や改行をメール本文に入れない）。
func adminLoginIP(raw string) (net.IP, string) {
	ip := net.ParseIP(raw)
	if ip == nil {
		return nil, adminLoginUnknown
	}
	return ip, ip.String()
}

// adminLoginCountry は、接続元IP の国の表示。判定はここ1か所に閉じる。
// 現行は国の判定手段（GeoIP のデータベース・前段の国ヘッダー）が無く、IP を外部の判定 API へ送ることも、
// Accept-Language 等から推測することもしないため、常に「不明」を返す。将来判定手段を入れるときはここだけを差し替える。
func adminLoginCountry(net.IP) string {
	return adminLoginUnknown
}

func adminLoginNoticeMail(admin uuid.UUID, at time.Time, rawIP string) mail.Message {
	ip, ipText := adminLoginIP(rawIP)
	return mail.Message{
		Subject: adminLoginNoticeSubject,
		Text: fmt.Sprintf("管理画面に新しいログインがありました。管理者ID：%s／時刻：%s\n"+
			"接続元IP：%s／国：%s\n"+
			"心当たりがない場合は、アカウント乗っ取り対応ランブックに従ってセッションを無効にしてください。\n"+
			"このメールに認証情報・セッション情報は含まれていません。",
			admin, at.In(jst.Zone).Format("2006-01-02 15:04:05 JST"), ipText, adminLoginCountry(ip)),
	}
}

// noteAdminLogin は、管理者の新しいログインを運営者へ知らせる。失敗しても管理画面の操作は止めない
// （送信失敗は notifyOperatorNotice が ERROR ログに残す）。ip は呼び出し元が clientIP(r) で取った接続元で、
// メール本文にだけ使う（冪等キー・ログには入れない）。
func (s *Server) noteAdminLogin(ctx context.Context, admin uuid.UUID, ip string) {
	if s.cfg.AdminLoginNoticeOff || s.pool == nil {
		return
	}
	now := s.now()
	identity, _ := userIdentity(ctx)
	ref := ""
	if identity.SessionID != "" {
		// 冪等キー（mail_sends）にもセッションIDそのものは残さず、ハッシュの先頭だけを使う。
		sum := sha256.Sum256([]byte(identity.SessionID))
		ref = "s" + hex.EncodeToString(sum[:8])
	} else {
		// session_id の無いトークン（通常のログインでは発行されない）は、日本時間の1時間ごとにまとめる。
		ref = "h" + now.In(jst.Zone).Format("2006010215")
	}
	if !s.adminLogins.first(admin.String()+"/"+ref, now) {
		return
	}
	prefix := adminLoginNoticeKeyPrefix(admin)
	var recent bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM mail_sends
		WHERE starts_with(idempotency_key, $1) AND claimed_at > now() - make_interval(secs => $2))`,
		prefix, adminLoginNoticeWindow.Seconds()).Scan(&recent); err != nil {
		slog.Warn("admin login notice check failed", "admin_id", admin, "err", err)
		return
	}
	if recent {
		slog.Info("admin login notice", "admin_id", admin, "result", "merged")
		return
	}
	_ = s.notifyOperatorNotice(ctx, adminLoginNoticeMail(admin, now, ip), prefix+ref, "admin_id", admin.String())
}
