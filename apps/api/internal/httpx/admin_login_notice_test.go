package httpx_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/hinata/track-talk/apps/api/internal/config"
)

// adminSessionToken は Supabase と同じく session_id を持つトークン（sessionToken は coach_email_code_test.go）。
func adminSessionToken(t *testing.T, id uuid.UUID, session string) string {
	t.Helper()
	declareTestJPResidence(t, id)
	return sessionToken(t, id, "aal2", session, "")
}

func adminLoginMails() []sentMail {
	testOutboxMu.Lock()
	defer testOutboxMu.Unlock()
	var out []sentMail
	for _, m := range testOutbox {
		if len(m.To) == 1 && m.To[0] == testOperatorNoticeTo && m.Subject == "管理画面へのログインがありました" {
			out = append(out, m)
		}
	}
	return out
}

// 本体 #2183: 管理者として認証が済んだ新しいログインで、運営者へ通知が1件出る。同じセッション・短時間の再ログインでは
// 多発せず、一般利用者のログインでは出ない。通知文に認証情報・セッション情報は入らない。
func TestAdminLoginNotice(t *testing.T) {
	h := setupConfig(t, func(c *config.Config) { c.AdminLoginNoticeOff = false })
	ctx := context.Background()
	pool := openPool(t)
	admin := uuid.New()
	sessionA := "session-a-" + uuid.NewString()
	ta := adminSessionToken(t, admin, sessionA)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", ta, nil); rec.Code != http.StatusOK {
		t.Fatalf("me %d", rec.Code)
	}
	setAdmin(t, admin)
	before := len(adminLoginMails())
	monitor := func(tok string) int {
		t.Helper()
		return doJSON(t, h, http.MethodGet, "/v1/admin/ops/monitoring", tok, nil).Code
	}

	// 1. 管理者の新しいログインで1件。
	if code := monitor(ta); code != http.StatusOK {
		t.Fatalf("monitoring %d", code)
	}
	mails := adminLoginMails()[before:]
	if len(mails) != 1 {
		t.Fatalf("notices = %d, want 1", len(mails))
	}
	m := mails[0]
	if !strings.Contains(m.Text, admin.String()) || !strings.Contains(m.Text, "JST") {
		t.Fatalf("text = %q", m.Text)
	}
	for _, bad := range []string{sessionA, ta, "aal2", "Bearer"} {
		if strings.Contains(m.Subject+m.Text, bad) {
			t.Fatalf("notice contains %q: %q", bad, m.Text)
		}
	}
	var keyWithSession int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM mail_sends WHERE strpos(idempotency_key, $1) > 0`, sessionA).Scan(&keyWithSession); err != nil {
		t.Fatal(err)
	}
	if keyWithSession != 0 {
		t.Fatal("session id stored in idempotency key")
	}

	// 2. 同じセッションでの続く操作では出ない。
	for i := 0; i < 3; i++ {
		monitor(ta)
	}
	// 3. 30分以内の再ログイン（新しいセッション）はまとめて出さない。
	monitor(adminSessionToken(t, admin, "session-b-"+uuid.NewString()))
	if n := len(adminLoginMails()) - before; n != 1 {
		t.Fatalf("notices after re-login = %d, want 1", n)
	}

	// 4. 前の通知から30分を過ぎた新しいログインでは、また1件出る。
	if _, err := pool.Exec(ctx, `UPDATE mail_sends SET claimed_at = claimed_at - interval '31 minutes', sent_at = sent_at - interval '31 minutes'
		WHERE starts_with(idempotency_key, $1)`, "admin-login-"+admin.String()+"-"); err != nil {
		t.Fatal(err)
	}
	monitor(adminSessionToken(t, admin, "session-c-"+uuid.NewString()))
	if n := len(adminLoginMails()) - before; n != 2 {
		t.Fatalf("notices after window = %d, want 2", n)
	}

	// 5. 一般利用者が管理 API を呼んでも（403）、通知は出ない。
	user := uuid.New()
	tu := adminSessionToken(t, user, "session-u-"+uuid.NewString())
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tu, nil); rec.Code != http.StatusOK {
		t.Fatalf("user me %d", rec.Code)
	}
	if code := monitor(tu); code != http.StatusForbidden {
		t.Fatalf("user monitoring %d", code)
	}
	if n := len(adminLoginMails()) - before; n != 2 {
		t.Fatalf("notices after user = %d, want 2", n)
	}
}
