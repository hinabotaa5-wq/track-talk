package httpx

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/mail"
	"github.com/hinata/track-talk/apps/api/internal/migrate"
	"github.com/jackc/pgx/v5/pgxpool"
)

// 本体 #1998：冪等キー付きのメールを、送信経路によらず DB の送信記録で1回だけ送る。
// 送信先は Idempotency-Key を見ずに毎回届けるサーバー（Gmail SMTP と同じく、経路側では二重送信を防がない）にする。
func mailOnceTestServer(t *testing.T) (*Server, *atomic.Int32, *atomic.Bool) {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://tracktalk:tracktalk@127.0.0.1:55432/tracktalk?sslmode=disable"
	}
	if err := config.RequireLocalDatabase(dsn); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(ctx); err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	if err := migrate.Up(dsn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	var sent atomic.Int32
	var down atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		sent.Add(1)
		_, _ = w.Write([]byte(`{"id":"em_test"}`))
	}))
	t.Cleanup(srv.Close)
	return &Server{pool: pool, q: db.New(pool), mail: mail.Client{APIKey: "re_test", From: "TrackTalk <no-reply@example.com>", APIBase: srv.URL}}, &sent, &down
}

func TestSendMailOnce(t *testing.T) {
	s, sent, down := mailOnceTestServer(t)
	ctx := context.Background()
	msg := mail.Message{To: "guardian@example.com", Subject: "件名", Text: "本文"}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := s.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	sentAt := func(key string) (claimed, done bool) {
		t.Helper()
		row, err := s.q.GetMailSend(ctx, key)
		if err != nil {
			return false, false
		}
		return true, row.SentAt != nil
	}

	t.Run("同じキーの2回目は送らない", func(t *testing.T) {
		key := "test-once-" + uuid.NewString()
		before := sent.Load()
		for i := 0; i < 2; i++ {
			if err := s.sendMailOnce(ctx, msg, key); err != nil {
				t.Fatalf("send %d: %v", i, err)
			}
		}
		if got := sent.Load() - before; got != 1 {
			t.Fatalf("sent %d times, want 1", got)
		}
		if claimed, done := sentAt(key); !claimed || !done {
			t.Fatalf("record claimed=%v sent=%v", claimed, done)
		}
	})

	t.Run("送信に失敗したら記録を消し、次の再試行で送る", func(t *testing.T) {
		key := "test-fail-" + uuid.NewString()
		before := sent.Load()
		down.Store(true)
		err := s.sendMailOnce(ctx, msg, key)
		down.Store(false)
		if err == nil {
			t.Fatal("send succeeded while the server was down")
		}
		if claimed, _ := sentAt(key); claimed {
			t.Fatal("claim was kept after a failed send")
		}
		if err := s.sendMailOnce(ctx, msg, key); err != nil {
			t.Fatal(err)
		}
		if got := sent.Load() - before; got != 1 {
			t.Fatalf("sent %d times, want 1", got)
		}
	})

	t.Run("呼び出し側のトランザクションがロールバックしても送った記録は残る", func(t *testing.T) {
		key := "test-rollback-" + uuid.NewString()
		before := sent.Load()
		rollback := errors.New("rollback after send")
		for i := 0; i < 2; i++ {
			err := s.tx(ctx, func(q *db.Queries) error {
				if err := s.sendMailOnce(ctx, msg, key); err != nil {
					return err
				}
				return rollback // 保持期限メールの形：送ったあとでコミットに失敗する。
			})
			if !errors.Is(err, rollback) {
				t.Fatalf("tx %d: %v", i, err)
			}
		}
		if got := sent.Load() - before; got != 1 {
			t.Fatalf("sent %d times, want 1", got)
		}
	})

	t.Run("送信中（10分以内）の claim があれば送らず、10分を過ぎた claim は奪い直して送る", func(t *testing.T) {
		key := "test-stale-" + uuid.NewString()
		before := sent.Load()
		exec(`INSERT INTO mail_sends (idempotency_key, claimed_at) VALUES ($1, now() - interval '9 minutes')`, key)
		if err := s.sendMailOnce(ctx, msg, key); !errors.Is(err, errMailInFlight) {
			t.Fatalf("in-flight claim: %v", err)
		}
		exec(`UPDATE mail_sends SET claimed_at = now() - interval '11 minutes' WHERE idempotency_key=$1`, key)
		if err := s.sendMailOnce(ctx, msg, key); err != nil {
			t.Fatal(err)
		}
		if got := sent.Load() - before; got != 1 {
			t.Fatalf("sent %d times, want 1", got)
		}
		if _, done := sentAt(key); !done {
			t.Fatal("reclaimed send was not marked")
		}
	})

	t.Run("キーの無い送信は毎回送る", func(t *testing.T) {
		before := sent.Load()
		for i := 0; i < 2; i++ {
			if err := s.sendMailOnce(ctx, msg, ""); err != nil {
				t.Fatal(err)
			}
		}
		if got := sent.Load() - before; got != 2 {
			t.Fatalf("sent %d times, want 2", got)
		}
	})

	t.Run("7日より古い記録を消す", func(t *testing.T) {
		old, fresh, oldClaim := "test-old-"+uuid.NewString(), "test-fresh-"+uuid.NewString(), "test-oldclaim-"+uuid.NewString()
		exec(`INSERT INTO mail_sends (idempotency_key, claimed_at, sent_at) VALUES
			($1, now() - interval '8 days', now() - interval '8 days'),
			($2, now() - interval '6 days', now() - interval '6 days'),
			($3, now() - interval '8 days', NULL)`, old, fresh, oldClaim)
		if _, err := s.q.DeleteOldMailSends(ctx); err != nil {
			t.Fatal(err)
		}
		for key, want := range map[string]bool{old: false, fresh: true, oldClaim: false} {
			if claimed, _ := sentAt(key); claimed != want {
				t.Fatalf("%s kept=%v, want %v", key, claimed, want)
			}
		}
	})
}
