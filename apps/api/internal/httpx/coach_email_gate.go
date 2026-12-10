package httpx

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/auth"
	"github.com/hinata/track-talk/apps/api/internal/db"
)

// coachEmailGateTTL は、確認が要らない（対象外・確認済み）と分かったセッションを覚えておく時間。毎回 DB に聞かないため。
const coachEmailGateTTL = time.Minute

// coachEmailGateCacheMax を超えたら、覚えている分をいったん捨てる（mfaEnrollCacheMax と同じ流儀）。
const coachEmailGateCacheMax = mfaEnrollCacheMax

type coachEmailGateKey struct {
	user    uuid.UUID
	session string
}

// CoachEmailGate は、承認済みのコーチ（管理者を除く）が、このログインのセッションでメールの確認コードを入れたかを見る（本体 #1505）。
// Supabase の MFA にはメールの要素が無く、確認しても JWT の aal は上がらないので、確認は自前の表(coach_email_login_codes)に持つ。
// 画面で止めるだけだと、パスワードだけ知った人がトークンで直に API を呼べてしまうため、API でも止める（MFAEnrollment と同じ理由）。
//
// 確認が有効なのは確認から30日（クエリ CoachEmailGateState）。セッションの寿命に対する上限で、ふつうはセッションの失効が先に効く。
//
// 覚えておくのは「止めなくてよい」と分かった結果だけ。止める結果まで覚えると、Cloud Run の別のインスタンスで確認したあと、
// このインスタンスでは最長1分のあいだ止め続けてしまうため（止める間は、確認コードの画面を出している数回の呼び出しだけ）。
type CoachEmailGate struct {
	enabled bool
	// state は、対象のコーチか・このセッションが確認済みかを調べる。テストで差し替えて DB の失敗を模す。
	state func(ctx context.Context, user uuid.UUID, session string) (target, verified bool, err error)

	mu    sync.Mutex
	cache map[coachEmailGateKey]time.Time
	now   func() time.Time
}

func NewCoachEmailGate(enabled bool, q *db.Queries) *CoachEmailGate {
	g := &CoachEmailGate{enabled: enabled, cache: map[coachEmailGateKey]time.Time{}, now: time.Now}
	if q != nil {
		g.state = func(ctx context.Context, user uuid.UUID, session string) (bool, bool, error) {
			row, err := q.CoachEmailGateState(ctx, db.CoachEmailGateStateParams{UserID: user, SessionID: session})
			return row.Target, row.Verified, err
		}
	}
	return g
}

// Pending は、この人が対象のコーチで、いまのセッションでまだ確認コードを入れていないときに true。
// フラグが立っていなければ、DB を引かずにいつも false。
func (g *CoachEmailGate) Pending(ctx context.Context, identity auth.Identity) (bool, error) {
	if g == nil || !g.enabled || g.state == nil {
		return false, nil
	}
	key := coachEmailGateKey{user: identity.UserID, session: identity.SessionID}
	now := g.now()
	g.mu.Lock()
	if until, ok := g.cache[key]; ok && now.Before(until) {
		g.mu.Unlock()
		return false, nil
	}
	g.mu.Unlock()

	target, verified, err := g.state(ctx, identity.UserID, identity.SessionID)
	if err != nil {
		return false, err
	}
	// session_id の無いトークンは、確認をセッションに結べないので、対象のコーチならいつも未確認。
	pending := target && (identity.SessionID == "" || !verified)
	if !pending {
		g.remember(key, now)
	}
	return pending, nil
}

// MarkVerified は、照合に通ったセッションを、次の呼び出しから確認済みとして扱う（覚えている時間の切れを待たない）。
func (g *CoachEmailGate) MarkVerified(user uuid.UUID, session string) {
	if g == nil || session == "" {
		return
	}
	g.remember(coachEmailGateKey{user: user, session: session}, g.now())
}

func (g *CoachEmailGate) remember(key coachEmailGateKey, now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.cache) >= coachEmailGateCacheMax {
		g.cache = map[coachEmailGateKey]time.Time{}
	}
	g.cache[key] = now.Add(coachEmailGateTTL)
}

// coachEmailGateExempt は、確認コードを入れる前でも呼べる API。メソッドとパスの完全一致だけで、前方一致では広げない。
// 発行・照合と、画面が確認の要否（coach_email_verification_required）を読む GET /v1/me。
func coachEmailGateExempt(r *http.Request) bool {
	switch r.Method + " " + r.URL.Path {
	case http.MethodPost + " " + coachEmailCodePath,
		http.MethodPost + " " + coachEmailCodePath + "/verify",
		http.MethodGet + " /v1/me":
		return true
	}
	return false
}

const coachEmailCodePath = "/v1/me/coach-email-code"
