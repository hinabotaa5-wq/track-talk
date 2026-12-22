package httpx

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/auth"
	"github.com/hinata/track-talk/apps/api/internal/logval"
)

type ctxKey int

const (
	identityKey ctxKey = iota
	logUserKey
)

func UserID(ctx context.Context) (uuid.UUID, bool) {
	identity, ok := ctx.Value(identityKey).(auth.Identity)
	return identity.UserID, ok && identity.UserID != uuid.Nil
}

func userIdentity(ctx context.Context) (auth.Identity, bool) {
	identity, ok := ctx.Value(identityKey).(auth.Identity)
	return identity, ok && identity.UserID != uuid.Nil
}

// withUser は、利用者を入れた context を返す。呼び出し元より外の RequestLog には新しい context が
// 届かないので、ログに残す ID は RequestLog が用意した入れ物にも書いておく。
func withUser(ctx context.Context, identity auth.Identity) context.Context {
	if u, ok := ctx.Value(logUserKey).(*logUser); ok {
		u.id.Store(identity.UserID)
	}
	return context.WithValue(ctx, identityKey, identity)
}

// logUser は、RequestLog が内側の認証から利用者の ID を受け取るための入れ物。
type logUser struct {
	id atomic.Value // uuid.UUID
}

// String は、ログに残す ID を返す。ログインしていないリクエストでは空。
func (u *logUser) String() string {
	id, ok := u.id.Load().(uuid.UUID)
	if !ok || id == uuid.Nil {
		return ""
	}
	return id.String()
}

func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'")
		// 応答は既定でブラウザ・途中の中継に保存させない。公開一覧など保存してよい応答は、
		// handler が publicListCache などで上書きする（Set なので後から書いた方が残る）。
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func Recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				slog.Error("panic", "recover", rec, "path", logPath(r.URL.Path))
				Error(w, http.StatusInternalServerError, "internal_error", "サーバーエラーが発生しました")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func RequestLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := uuid.NewString()
		start := time.Now()
		ww := &statusWriter{ResponseWriter: w, status: 200}
		user := &logUser{}
		next.ServeHTTP(ww, r.WithContext(context.WithValue(r.Context(), logUserKey, user)))
		slog.Info("http",
			"request_id", id,
			"method", r.Method,
			"path", logPath(r.URL.Path),
			"status", ww.status,
			"ms", time.Since(start).Milliseconds(),
			"user_id", user.String(),
		)
	})
}

// logPath は、ログに残すパス。保護者のリンクのトークンは、知っていれば保護者として
// 同意やメッセージができてしまうので、ログには残さない。
func logPath(path string) string {
	// ログに渡す値なので改行を取り除く（本体 #1490）。
	path = logval.String(path)
	// 保護者トークンと、運営の招待コード削除ルートのコード（穴調査 6-10、本体 #2060）はログに残さない。
	for _, m := range []struct{ prefix, name string }{
		{"/v1/guardian/", ":token"},
		{"/v1/admin/coaching/invite-codes/", ":code"},
	} {
		rest, ok := strings.CutPrefix(path, m.prefix)
		if !ok || rest == "" {
			continue
		}
		if i := strings.IndexByte(rest, '/'); i >= 0 {
			return m.prefix + m.name + rest[i:]
		}
		return m.prefix + m.name
	}
	return path
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

// mfaPending は、二段階認証を設定済みなのに、いまのログインでコードを入れていない(aal2 でない)ときに true。
func mfaPending(ctx context.Context, mfa *MFAEnrollment, identity auth.Identity) (bool, error) {
	if identity.AAL == "aal2" {
		return false, nil
	}
	return mfa.Enrolled(ctx, identity.UserID)
}

// OptionalAuth は、ログインしていれば利用者を入れる。二段階認証のコードを入れる前のログインは、ログインしていないものとして扱う。
func OptionalAuth(v *auth.Verifier, mfa *MFAEnrollment) func(http.Handler) http.Handler {
	return optionalAuth(v, mfa, nil)
}

// optionalAuth は OptionalAuth に、コーチのメールの確認コード（本体 #1505）を加えたもの。
// 確認コードを入れる前の対象のコーチも、ログインしていないものとして扱う（TOTP の mfaPending と同じ）。
func optionalAuth(v *auth.Verifier, mfa *MFAEnrollment, coachEmail *CoachEmailGate) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if raw := bearer(r); raw != "" {
				identity, err := v.ParseIdentity(raw)
				if err == nil {
					if pending, err := mfaPending(r.Context(), mfa, identity); err != nil {
						slog.Error("mfa check", "err", err)
					} else if pending {
						// TOTP のコードを入れる前のログイン。ログインしていないものとして扱う。
					} else if pending, err := coachEmail.Pending(r.Context(), identity); err != nil {
						slog.Error("coach email gate check", "err", err)
					} else if !pending {
						r = r.WithContext(withUser(r.Context(), identity))
					}
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RequireAuth は、ログインしていなければ 401 を返す。
// 二段階認証を設定済みの人が、コードを入れる前のログインで呼んだら 403(mfa_required)を返す。
// 書き込み(POST／PUT／PATCH／DELETE)の前には、トークンのセッションがまだ有効かも確かめる。
// 読み取りは JWT のみだが、管理画面（/v1/admin/）の読み取りと、やりとりや注文を持ち出す export は
// 書き込みと同じくセッションを確かめる（穴調査 2-4・8-2）。
func RequireAuth(v *auth.Verifier, mfa *MFAEnrollment, admin auth.Admin) func(http.Handler) http.Handler {
	return requireAuth(v, mfa, nil, admin)
}

// requireAuth は RequireAuth に、コーチのメールの確認コード（本体 #1505）を加えたもの。
// TOTP を設定済みの人は先に TOTP(mfa_required)を求め、そのあとで対象のコーチに確認コード
// (coach_email_verification_required)を求める。確認コードの発行・照合と GET /v1/me だけは、確認の前でも呼べる。
// 免除するのは確認コードの判定だけで、書き込みのセッションの確認などは従来どおり受ける。
func requireAuth(v *auth.Verifier, mfa *MFAEnrollment, coachEmail *CoachEmailGate, admin auth.Admin) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw := bearer(r)
			if raw == "" {
				Error(w, http.StatusUnauthorized, "unauthorized", "ログインが必要です")
				return
			}
			identity, err := v.ParseIdentity(raw)
			if err != nil {
				// 鍵の入れ替えなどで全員が弾かれたときに理由を追えるよう、失敗の理由だけ残す(トークンは残さない)。
				slog.Warn("auth rejected", "err", err, "path", logPath(r.URL.Path))
				Error(w, http.StatusUnauthorized, "unauthorized", "ログインが必要です")
				return
			}
			pending, err := mfaPending(r.Context(), mfa, identity)
			if err != nil {
				slog.Error("mfa check", "err", err)
				Error(w, http.StatusServiceUnavailable, "unavailable", "いまは確認できません。しばらくしてからもう一度試してください")
				return
			}
			if pending {
				Error(w, http.StatusForbidden, "mfa_required", "二段階認証のコードを入れてください")
				return
			}
			if !coachEmailGateExempt(r) {
				pending, err := coachEmail.Pending(r.Context(), identity)
				if err != nil {
					// 調べられないときは通さない（mfaPending と同じ）。
					slog.Error("coach email gate check", "err", err)
					Error(w, http.StatusServiceUnavailable, "unavailable", "いまは確認できません。しばらくしてからもう一度試してください")
					return
				}
				if pending {
					Error(w, http.StatusForbidden, "coach_email_verification_required", "コーチの確認コードを入力してください")
					return
				}
			}
			if !checkWriteSession(w, r, admin, identity, raw) {
				return
			}
			next.ServeHTTP(w, r.WithContext(withUser(r.Context(), identity)))
		})
	}
}

// isWriteMethod は、セッションの確認をするリクエストのメソッドかどうかを返す。
func isWriteMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

// isSensitiveRead は、読み取りでもセッションを確かめるリクエストかどうかを返す（穴調査 2-4・8-2）。
// ログアウト・パスワード変更・停止のあとも、漏れたアクセストークンの期限まで管理データの閲覧や
// CSV・やりとりの閲覧と持ち出しができないようにする。ほかの読み取りは応答の速さを優先して JWT のみのまま。
func isSensitiveRead(r *http.Request) bool {
	path := r.URL.Path
	if strings.HasPrefix(path, "/v1/admin/") || strings.HasSuffix(path, "/export") {
		return true
	}
	// パーソナル指導のやりとり（本文の閲覧）も持ち出しと同じ扱いにする。
	return strings.HasPrefix(path, "/v1/coaching/contracts/") && strings.HasSuffix(path, "/messages")
}

// checkWriteSession は、書き込み（と isSensitiveRead の読み取り）の前にトークンのセッションが Supabase Auth でまだ有効かを確かめる。
// 退会の requireActiveSession と応答を揃える。結果は覚えず、毎回確かめる。
func checkWriteSession(w http.ResponseWriter, r *http.Request, admin auth.Admin, identity auth.Identity, raw string) bool {
	if !isWriteMethod(r.Method) && !isSensitiveRead(r) {
		return true
	}
	if admin.Misconfigured() {
		// 設定が欠けているときは通さない（本番は設定済みで、この分岐には来ない）。
		slog.Error("supabase service role key is not set; write rejected", "user_id", identity.UserID.String())
		Error(w, http.StatusServiceUnavailable, "unavailable", "いまは確認できません。しばらくしてからもう一度試してください")
		return false
	}
	if !admin.Enabled() {
		slog.Warn("supabase service role key is not set; session was not checked")
		return true
	}
	if identity.SessionID == "" {
		slog.Warn("write rejected: token has no session", "user_id", identity.UserID.String())
		Error(w, http.StatusUnauthorized, "session_inactive", "ログインし直してから、もう一度お試しください")
		return false
	}
	err := admin.CheckSession(r.Context(), raw)
	switch {
	case err == nil:
		return true
	case errors.Is(err, auth.ErrSessionInactive):
		slog.Warn("write rejected: session is not active", "err", err, "user_id", identity.UserID.String())
		Error(w, http.StatusUnauthorized, "session_inactive", "ログインし直してから、もう一度お試しください")
	default:
		slog.Error("write session check failed", "err", err, "user_id", identity.UserID.String())
		Error(w, http.StatusServiceUnavailable, "unavailable", "いまは確認できません。しばらくしてからもう一度試してください")
	}
	return false
}

func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(strings.ToLower(h), "bearer ") {
		return ""
	}
	return strings.TrimSpace(h[7:])
}

type RateLimiter struct {
	// auth は、書き込みを人ごとに数えるためにトークンを読む。nil なら全部 IP で数える。
	auth   *auth.Verifier
	mu     sync.Mutex
	writes map[string][]time.Time
	// autoWrites は、locale 同期・通知登録のような自動処理の書き込みを数える枠（本体 #2100）。
	// 通常操作の writes と分けることで、自動処理が通常の書き込み（添削開始など）を弾かない。
	// 上限自体は writes と同じ1分30回で、悪用防止は弱めない。
	autoWrites map[string][]time.Time
	reports    map[string][]time.Time
	inquiries  map[string][]time.Time
	signups    map[string][]time.Time
	// guardianReads は、保護者トークンの URL（/v1/guardian/...）への GET を IP ごとに数える。
	publicReads   map[string][]time.Time
	guardianReads map[string][]time.Time
	// lastSweep は、来なくなった IP の行を最後にまとめて消した時刻。
	lastSweep time.Time
}

func NewRateLimiter(v *auth.Verifier) *RateLimiter {
	return &RateLimiter{
		auth:       v,
		writes:     map[string][]time.Time{},
		autoWrites: map[string][]time.Time{},
		reports:    map[string][]time.Time{},
		inquiries:  map[string][]time.Time{},
		signups:    map[string][]time.Time{},

		publicReads:   map[string][]time.Time{},
		guardianReads: map[string][]time.Time{},
	}
}

// guardianPathPrefix は、保護者のトークンを URL に含む公開の経路。ログインはいらず、トークンだけで本人を確かめる。
const guardianPathPrefix = "/v1/guardian/"

// guardianReadLimit は、保護者トークンの URL への GET を1分あたり IP ごとに何回まで受けるか。
// 保護者のページは1回開くと数本の GET を出し、メッセージは30秒ごとに読み直す。再読み込みを
// 何度か重ねても届かず、トークンの総当たり・列挙には層になる水準にする（監査 S9-02）。
const guardianReadLimit = 60

// rateLimitedMessage は、共通レート制限に当たったときの表示文。待てば通ることを伝える（本体 #2100）。
// 英語表示は Web 辞書（i18n-en.ts）の同じ文で引く。
const rateLimitedMessage = "リクエストが多すぎます。しばらく待ってからもう一度お試しください"

// writeLimit は、書き込み共通レート制限の1分あたりの上限（通常操作・自動処理とも同じ）。
const writeLimit = 30

// signupHourlyLimit は、サインアップを1時間あたり IP ごとに何回まで受けるか（本体 #2182）。
// サインアップ1回で確認メール1通が出て、認証メールと運用通知は同じ送信枠
// （500通/日）を共有する。同一 Wi-Fi の部員が分け合う IP でも、1時間に20人の
// 新規登録は通常量を大きく超えるため、正規利用を止めずに1 IP から出せる
// 確認メールを従来（60回/時）の3分の1に抑える水準にする。
const signupHourlyLimit = 20

// automaticWrite は、利用者の操作ではなく画面側が自動で送る書き込みかどうかを返す（本体 #2100）。
// locale 同期（auth-provider）と通知登録の自動更新（push.ts の refreshPushSubscription）。
// 通知登録は手動の有効化・無効化も同じ経路を通るが、枠を分けるだけで上限は同じなので問題ない。
// テスト送信（/v1/me/push-subscriptions/test）は利用者の操作なので含めない。
func automaticWrite(r *http.Request) bool {
	switch r.URL.Path {
	case "/v1/me/locale":
		return r.Method == http.MethodPatch
	case "/v1/me/push-subscriptions":
		return r.Method == http.MethodPost || r.Method == http.MethodDelete
	}
	return false
}

// retryAfterSeconds は、窓のいちばん古い記録が窓から出るまでの秒数（切り上げ、最低1秒）を返す。
func retryAfterSeconds(times []time.Time, window time.Duration, now time.Time) int {
	if len(times) == 0 {
		return 1
	}
	wait := times[0].Add(window).Sub(now)
	seconds := int(wait / time.Second)
	if wait%time.Second > 0 {
		seconds++
	}
	if seconds < 1 {
		return 1
	}
	return seconds
}

// writeRateLimited は 429 を、待つ目安（Retry-After、秒）付きで返す（本体 #2100）。
func writeRateLimited(w http.ResponseWriter, message string, retryAfter int) {
	w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
	Error(w, http.StatusTooManyRequests, "rate_limited", message)
}

func (l *RateLimiter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 保護者トークンの URL への GET は、トークンの総当たり・列挙を抑えるため IP ごとに数える（監査 S9-02）。
		// 通常の公開 GET・検索・監視はそれぞれ独立した枠で数える。
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			if bucket, limit := publicReadLimit(r); limit > 0 {
				if ok, retry := l.allowRead(l.publicReads, bucket, limit, r); !ok {
					writeRateLimited(w, rateLimitedMessage, retry)
					return
				}
			}
		}
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && strings.HasPrefix(r.URL.Path, guardianPathPrefix) {
			if ok, retry := l.allowRead(l.guardianReads, "", guardianReadLimit, r); !ok {
				writeRateLimited(w, rateLimitedMessage, retry)
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		// Stripe の Webhook は Stripe のサーバーからまとめて届くので数えない（署名で確かめる）。
		if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions || r.URL.Path == "/webhooks/stripe" || r.URL.Path == signupHookPath {
			next.ServeHTTP(w, r)
			return
		}
		ip := rateKey(clientIP(r))
		now := time.Now()
		l.mu.Lock()
		l.sweep(now)
		if r.URL.Path == signupPath {
			l.signups[ip] = prune(l.signups[ip], now.Add(-time.Hour))
			if len(l.signups[ip]) >= signupHourlyLimit {
				retry := retryAfterSeconds(l.signups[ip], time.Hour, now)
				l.mu.Unlock()
				writeRateLimited(w, rateLimitedMessage, retry)
				return
			}
			l.signups[ip] = append(l.signups[ip], now)
			l.mu.Unlock()
			next.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/v1/reports") {
			l.reports[ip] = prune(l.reports[ip], now.Add(-time.Hour))
			if len(l.reports[ip]) >= 10 {
				retry := retryAfterSeconds(l.reports[ip], time.Hour, now)
				l.mu.Unlock()
				writeRateLimited(w, "通報の回数制限に達しました。しばらく待ってからもう一度お試しください", retry)
				return
			}
			l.reports[ip] = append(l.reports[ip], now)
		}
		if r.URL.Path == "/v1/me/inquiries" {
			l.inquiries[ip] = prune(l.inquiries[ip], now.Add(-time.Hour))
			if len(l.inquiries[ip]) >= 10 {
				retry := retryAfterSeconds(l.inquiries[ip], time.Hour, now)
				l.mu.Unlock()
				writeRateLimited(w, "お問い合わせの回数制限に達しました。しばらく待ってからもう一度お試しください", retry)
				return
			}
			l.inquiries[ip] = append(l.inquiries[ip], now)
		}
		// 同じ Wi-Fi や携帯回線の部員は IP を分け合うので、ログイン中は人ごとに数える。
		// 自動処理（locale 同期・通知登録）は別枠で数え、通常操作を弾かない（本体 #2100）。
		key := l.writeKey(r, ip)
		bucket := l.writes
		if automaticWrite(r) {
			bucket = l.autoWrites
		}
		bucket[key] = prune(bucket[key], now.Add(-time.Minute))
		if len(bucket[key]) >= writeLimit {
			retry := retryAfterSeconds(bucket[key], time.Minute, now)
			l.mu.Unlock()
			writeRateLimited(w, rateLimitedMessage, retry)
			return
		}
		bucket[key] = append(bucket[key], now)
		l.mu.Unlock()
		next.ServeHTTP(w, r)
	})
}

// server.go の公開経路のみ。認証を要する同じ接頭辞の経路は対象外。
var publicReadPath = regexp.MustCompile(`^/v1/(posts(/[^/]+(/(comments|meet-resources))?)?|practice|products(/[^/]+(/reviews)?)?|` +
	`meet-threads/today|meet-resources|push/public-key|competitions|major-hosts|domestic-majors|prefectures/[^/]+|` +
	`coaches(/[^/]+(/(availability|support-consult))?)?|coaching/(plans/[^/]+|featured-coaches)|injury/(stats|data|groups(/[^/]+/public)?))$`)

func publicReadLimit(r *http.Request) (string, int) {
	switch r.URL.Path {
	case "/version":
		return "public:", 600
	case "/health":
		return "health:", 60
	case "/v1/posts":
		q := r.URL.Query()
		if strings.TrimSpace(q.Get("q")) != "" || strings.TrimSpace(q.Get("keyword")) != "" {
			return "search:", 120
		}
	}
	if publicReadPath.MatchString(r.URL.Path) {
		return "public:", 600
	}
	return "", 0
}

// allowRead は読み取りを1回数える。上限を超えたら false と、待つ目安（秒）を返す。
func (l *RateLimiter) allowRead(reads map[string][]time.Time, bucket string, limit int, r *http.Request) (bool, int) {
	ip := bucket + rateKey(clientIP(r))
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweep(now)
	reads[ip] = prune(reads[ip], now.Add(-time.Minute))
	if len(reads[ip]) >= limit {
		return false, retryAfterSeconds(reads[ip], time.Minute, now)
	}
	reads[ip] = append(reads[ip], now)
	return true, 0
}

// writeKey は、書き込みの回数を数える単位を返す。正しいトークンがあれば利用者、なければ IP。
func (l *RateLimiter) writeKey(r *http.Request, ip string) string {
	if l.auth == nil {
		return ip
	}
	raw := bearer(r)
	if raw == "" {
		return ip
	}
	identity, err := l.auth.ParseIdentity(raw)
	if err != nil {
		return ip
	}
	return "user:" + identity.UserID.String()
}

// sweep は10分ごとに、窓の外の記録しか残っていない IP の行を消す。消さないと、送信元を変えながら
// 送られるだけ map が増え続ける。l.mu を持って呼ぶ。
func (l *RateLimiter) sweep(now time.Time) {
	if now.Sub(l.lastSweep) < 10*time.Minute {
		return
	}
	l.lastSweep = now
	for m, window := range map[*map[string][]time.Time]time.Duration{&l.writes: time.Minute, &l.autoWrites: time.Minute, &l.reports: time.Hour, &l.inquiries: time.Hour, &l.signups: time.Hour, &l.guardianReads: time.Minute, &l.publicReads: time.Minute} {
		for ip, times := range *m {
			if times = prune(times, now.Add(-window)); len(times) == 0 {
				delete(*m, ip)
			} else {
				(*m)[ip] = times
			}
		}
	}
}

func prune(in []time.Time, cutoff time.Time) []time.Time {
	out := in[:0]
	for _, t := range in {
		if t.After(cutoff) {
			out = append(out, t)
		}
	}
	return out
}

func clientIP(r *http.Request) string {
	host := requestHost(r)
	if !trustedProxy(host) {
		return host
	}
	if ip := forwardedClient(r.Header.Get("X-Forwarded-For")); ip != "" {
		return ip
	}
	return host
}

// rateKey は、回数制限の数え方の単位を返す。IPv6 は1人が /64 を丸ごと持つので、/64 でまとめて数える。
func rateKey(host string) string {
	ip := net.ParseIP(host)
	if ip == nil || ip.To4() != nil {
		return host
	}
	return ip.Mask(net.CIDRMask(64, 128)).String() + "/64"
}

func requestHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func trustedProxy(host string) bool {
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()
}

func forwardedClient(header string) string {
	parts := strings.Split(header, ",")
	for i := len(parts) - 1; i >= 0; i-- {
		ip := net.ParseIP(strings.TrimSpace(parts[i]))
		if ip == nil {
			continue
		}
		return ip.String()
	}
	return ""
}

const publicListCache = "public, max-age=60, s-maxage=300, stale-while-revalidate=60"
