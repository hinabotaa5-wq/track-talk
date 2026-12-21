package httpx

import (
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"
)

// opsAlertTestCooldown は、警告メールの試験送信（本体 #2177）の間隔。
// 宛先は OPS_ALERT_EMAIL の1つだけなので、管理者が複数いても全体で1つのクールダウンにする。
const opsAlertTestCooldown = 60 * time.Second

// opsAlertTestGate は、直近に試験送信を試みた時刻を覚え、クールダウン中の再送信を断る。
// 記録はプロセス内のメモリだけに置く（新規テーブルは作らない）。そのため API の再起動・再デプロイで消え、
// Cloud Run が複数インスタンスに分かれたときはインスタンスごとに数える。連打で何通も送るのを防ぐ目的には足りる。
// ゼロ値のまま使える。
type opsAlertTestGate struct {
	mu   sync.Mutex
	last time.Time
}

// reserve は、送信してよければ now を直近の試行として記録して true を返す。
// クールダウン中なら false と、待つ秒数（Retry-After、1以上）を返す。
func (g *opsAlertTestGate) reserve(now time.Time) (bool, int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.last.IsZero() {
		if wait := g.last.Add(opsAlertTestCooldown).Sub(now); wait > 0 {
			return false, cooldownRetryAfter(wait)
		}
	}
	g.last = now
	return true, 0
}

func cooldownRetryAfter(d time.Duration) int {
	seconds := int((d + time.Second - 1) / time.Second)
	if seconds < 1 {
		return 1
	}
	return seconds
}

const (
	opsAlertTestSubject  = "警告メールの試験送信"
	opsAlertTestRetryMsg = "試験送信は60秒に1回までです。しばらく待ってから再度お試しください"
)

var opsAlertTestJST = time.FixedZone("JST", 9*60*60)

// opsAlertTestText は試験送信の本文。個人情報・秘密値・設定値は入れない。
func opsAlertTestText(now time.Time) string {
	return "これは試験送信です。異常は発生していません。\n\n" +
		"管理画面の運用監視から、運営への警告メールが届くかを確かめるために送りました。\n" +
		"送信日時: " + now.In(opsAlertTestJST).Format("2006-01-02 15:04:05") + " (JST)"
}

// adminOpsAlertTest は、運営への警告メール（alertOps）を管理画面から1通だけ試験送信する（本体 #2177）。
// 宛先は OPS_ALERT_EMAIL の設定値だけで、本文の指定は受け付けない（送られてきても読まない）。
// 応答・ログに宛先アドレスや設定値は出さない。
func (s *Server) adminOpsAlertTest(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	actor := admin.ID.String()
	if reason := s.opsAlertSetupProblem(); reason != "" {
		slog.Warn("ops alert test", "actor_id", actor, "result", "setup_problem", "reason", reason)
		Error(w, http.StatusConflict, reason, opsAlertSetupMessage(reason))
		return
	}
	now := s.now()
	if ok, retry := s.opsAlertTest.reserve(now); !ok {
		slog.Warn("ops alert test", "actor_id", actor, "result", "cooldown")
		writeRateLimited(w, opsAlertTestRetryMsg, retry)
		return
	}
	// 送信ごとに一意な冪等キー。固定キーだと sendMailOnce が2回目以降を握り潰し、再試験ができない。
	key := fmt.Sprintf("ops-alert-test-%d", now.UnixMicro())
	if !s.alertOps(r.Context(), opsAlertTestSubject, opsAlertTestText(now), key) {
		slog.Warn("ops alert test", "actor_id", actor, "result", "send_failed")
		Error(w, http.StatusBadGateway, "ops_alert_send_failed", "送信できませんでした。時間をおいて再度お試しください")
		return
	}
	slog.Info("ops alert test", "actor_id", actor, "result", "sent")
	JSON(w, http.StatusOK, map[string]any{"sent": true})
}

func opsAlertSetupMessage(reason string) string {
	switch reason {
	case "ops_alert_email_missing":
		return "警告メールの宛先が設定されていないため送信しませんでした"
	case "ops_alert_email_placeholder":
		return "警告メールの宛先が設定例のままのため送信しませんでした"
	default:
		return "メールの送信設定がないため送信しませんでした"
	}
}
