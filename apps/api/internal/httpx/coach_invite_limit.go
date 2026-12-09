package httpx

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/push"
)

// 招待コード入力の連続失敗の上限（本体 #1465 実装4）。
// 閾値は既存の回数制限のうち、同じ「1時間あたり」の窓を持つ通報・お知らせ問い合わせ（RateLimiter の
// reports・inquiries、1時間に10回）に揃える。数えるのは失敗（存在しない・使用済み・期限切れのコード）だけで、
// 同じアカウントと同じ IP（IPv6 は /64）のそれぞれに上限をかけ、どちらかが上限に達したら 429 を返す。
// RateLimiter と同じく API のインスタンスごとのメモリで数える（再起動で戻る）。
const (
	coachInviteFailureLimit  = 10
	coachInviteFailureWindow = time.Hour
)

type coachInviteFailureLimiter struct {
	mu        sync.Mutex
	fails     map[string][]time.Time
	lastSweep time.Time
}

func coachInviteFailureKeys(r *http.Request, profileID uuid.UUID) []string {
	return []string{"user:" + profileID.String(), "ip:" + rateKey(clientIP(r))}
}

// blocked は、どれかの単位で直近1時間の失敗が上限に達していれば true を返す。
func (l *coachInviteFailureLimiter) blocked(keys []string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweep(now)
	for _, k := range keys {
		l.fails[k] = prune(l.fails[k], now.Add(-coachInviteFailureWindow))
		if len(l.fails[k]) >= coachInviteFailureLimit {
			return true
		}
	}
	return false
}

// fail は、失敗を1回ずつ各単位に足す。
func (l *coachInviteFailureLimiter) fail(keys []string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.fails == nil {
		l.fails = map[string][]time.Time{}
	}
	for _, k := range keys {
		l.fails[k] = append(prune(l.fails[k], now.Add(-coachInviteFailureWindow)), now)
	}
}

// sweep は10分ごとに、窓の外の記録しか残っていない行を消す。l.mu を持って呼ぶ。
func (l *coachInviteFailureLimiter) sweep(now time.Time) {
	if l.fails == nil {
		l.fails = map[string][]time.Time{}
	}
	if now.Sub(l.lastSweep) < 10*time.Minute {
		return
	}
	l.lastSweep = now
	for k, times := range l.fails {
		if times = prune(times, now.Add(-coachInviteFailureWindow)); len(times) == 0 {
			delete(l.fails, k)
		} else {
			l.fails[k] = times
		}
	}
}

// coachInviteUsedNotice は、招待コードが使われたときの運営向け通知の文面（本体 #1465 実装3）。
// 誰に渡したコード（label・intended_for）を、どのアカウント（表示名）が、いつ使ったかを載せる。
func coachInviteUsedNotice(invite db.CoachInviteCode, displayName string, usedAt time.Time) push.Message {
	label := strings.TrimSpace(invite.Label)
	if label == "" {
		label = "（なし）"
	}
	intended := strings.TrimSpace(invite.IntendedFor)
	if intended == "" {
		intended = "（記録なし）"
	}
	name := strings.TrimSpace(displayName)
	if name == "" {
		name = "（ニックネーム未設定）"
	}
	return push.Message{
		Title: "招待コードが使われました",
		Body: strings.Join([]string{
			"コード：" + invite.Code + "（" + label + "）",
			"宛先：" + intended,
			"使用者：" + name,
			"日時：" + operatorNoticeTime(usedAt),
		}, "\n"),
		URL: "/admin/coaching/invites",
		Tag: "coach-invite-used-" + invite.Code,
	}
}

// notifyAdminsCoachInviteUsed は、チャージバックの知らせ（alertDispute）と同じ経路で運営全員に知らせる。
// 送れなくても使用の結果は変えない。
func (s *Server) notifyAdminsCoachInviteUsed(ctx context.Context, invite db.CoachInviteCode, displayName string) {
	usedAt := time.Now()
	if invite.UsedAt != nil {
		usedAt = *invite.UsedAt
	}
	ids, err := s.q.ListAdminProfileIDs(ctx)
	if err != nil {
		return
	}
	msg := coachInviteUsedNotice(invite, displayName, usedAt)
	for _, id := range ids {
		s.notify(ctx, id, notifyImportant, msg, 7*24*time.Hour)
	}
}

// coachInviteUseAuditState は、招待コードの使用の記録に残す形。名前・記録などの文面は残さない
// （coachInviteAuditState と同じ方針）。誰に渡したかのメモ（intended_for）は coach_invite_codes の行で引ける。
func coachInviteUseAuditState(i db.CoachInviteCode) map[string]any {
	return map[string]any{
		"code":         i.Code,
		"country_code": i.CountryCode,
		"used_by":      i.UsedBy,
		"used_at":      i.UsedAt,
		"expires_at":   i.ExpiresAt,
	}
}
