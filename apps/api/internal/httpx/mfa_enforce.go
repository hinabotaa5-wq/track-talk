package httpx

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// mfaEnrollTTL は、「二段階認証を設定済み」と分かった結果を覚えておく時間。
// 覚えるのは設定済み(true)だけ。未設定(false)を覚えると、その間に設定した人の
// コード未確認ログイン(aal1)が覚えている間ずっと API を使えてしまうため、false は毎回 DB に聞く。
// true のほうも、解除した直後に古い true で止め続けないよう短くする
// (解除は Supabase 側で起きるので、こちらからは覚えている分を消せない)。
const mfaEnrollTTL = 10 * time.Second

// mfaProbeRetryAfter は、auth.mfa_factors を読めずに強制を止めたあと、読み直しを試すまでの時間。
// インスタンスの寿命まで止め続けると、権限やマイグレーションを直しても再起動まで
// 二段階認証の強制が効かないままになるため、期限を切って確かめ直す。
const mfaProbeRetryAfter = 5 * time.Minute

// mfaEnrollCacheMax を超えたら、覚えている分をいったん捨てる。
const mfaEnrollCacheMax = 10000

type mfaEnrollEntry struct {
	until time.Time
}

// MFAEnrollment は、二段階認証を設定済みの人を Supabase の auth.mfa_factors で調べる。
// 実行ロールは auth スキーマに入れないため、postgres 所有の関数 public.mfa_verified を経由する（migration 000153）。
// 設定済みの人は、コードを入れる前のログイン(aal1)では API を使えないようにする。
// 画面で止めるだけだと、パスワードだけ知った人がトークンで直に API を呼べてしまうため。
type MFAEnrollment struct {
	pool *pgxpool.Pool
	// probeFn・lookupFn はテストで差し替えて DB の結果・失敗を模す。本番では pool 経由。
	probeFn  func(ctx context.Context) error
	lookupFn func(ctx context.Context, id uuid.UUID) (bool, error)

	mu            sync.Mutex
	checked       bool
	disabledUntil time.Time
	cache         map[uuid.UUID]mfaEnrollEntry
	now           func() time.Time
}

func NewMFAEnrollment(pool *pgxpool.Pool) *MFAEnrollment {
	m := &MFAEnrollment{pool: pool, cache: map[uuid.UUID]mfaEnrollEntry{}, now: time.Now}
	if pool != nil {
		// 関数の中で auth.mfa_factors を読むので、表・スキーマが無い／読めないときは従来と同じエラーコードになる。
		// 公開 API の実行ロールが関数を実行できないときも 42501（権限なし）になる。
		m.probeFn = func(ctx context.Context) error {
			_, err := pool.Exec(ctx, `SELECT public.mfa_verified('00000000-0000-0000-0000-000000000000'::uuid)`)
			return err
		}
		m.lookupFn = func(ctx context.Context, id uuid.UUID) (bool, error) {
			var enrolled bool
			err := pool.QueryRow(ctx, `SELECT public.mfa_verified($1)`, id).Scan(&enrolled)
			return enrolled, err
		}
	}
	return m
}

// Enrolled は、この人が確認済みの二段階認証を持っていれば true。
// auth.mfa_factors が無い DB(手元やテストの素の Postgres)では、いつも false。
func (m *MFAEnrollment) Enrolled(ctx context.Context, id uuid.UUID) (bool, error) {
	if m == nil || m.lookupFn == nil {
		return false, nil
	}
	now := m.now()
	m.mu.Lock()
	if now.Before(m.disabledUntil) {
		m.mu.Unlock()
		return false, nil
	}
	if e, ok := m.cache[id]; ok && now.Before(e.until) {
		m.mu.Unlock()
		return true, nil
	}
	checked := m.checked
	m.mu.Unlock()

	if !checked {
		if err := m.probe(ctx); err != nil {
			return false, err
		}
		m.mu.Lock()
		disabled := m.now().Before(m.disabledUntil)
		m.mu.Unlock()
		if disabled {
			return false, nil
		}
	}

	enrolled, err := m.lookupFn(ctx, id)
	if err != nil {
		return false, err
	}
	if enrolled {
		m.mu.Lock()
		if len(m.cache) >= mfaEnrollCacheMax {
			m.cache = map[uuid.UUID]mfaEnrollEntry{}
		}
		m.cache[id] = mfaEnrollEntry{until: now.Add(mfaEnrollTTL)}
		m.mu.Unlock()
	}
	return enrolled, nil
}

// probe は、auth.mfa_factors を読めるかを確かめる。
// 表が無い・読む権限が無いときは調べるのをやめる(全員が使えなくなるのを避ける)。本番でこうなったらログで気づけるようにする。
// 止めるのは mfaProbeRetryAfter の間だけで、期限が来たら次の呼び出しで確かめ直す
// (権限やマイグレーションを直せば、再起動しなくても強制が戻る)。
// つながらないなどの一時的な失敗は、期限を置かず次の呼び出しで確かめ直す。
func (m *MFAEnrollment) probe(ctx context.Context) error {
	err := m.probeFn(ctx)
	var pgErr *pgconn.PgError
	if err != nil && !(errors.As(err, &pgErr) && (pgErr.Code == "42P01" || pgErr.Code == "3F000" || pgErr.Code == "42501")) {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		m.checked = false
		m.disabledUntil = m.now().Add(mfaProbeRetryAfter)
		slog.Warn("mfa enforcement disabled: auth.mfa_factors is not readable", "code", pgErr.Code, "retry_after", mfaProbeRetryAfter.String())
		return nil
	}
	wasDisabled := !m.disabledUntil.IsZero()
	m.checked = true
	m.disabledUntil = time.Time{}
	if wasDisabled {
		slog.Info("mfa enforcement re-enabled: auth.mfa_factors is readable again")
	} else {
		slog.Info("mfa enforcement enabled")
	}
	return nil
}
