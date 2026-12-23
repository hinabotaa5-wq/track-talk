package httpx_test

import (
	"context"
	"net/http"
	"net/http/httptest"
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

// adminRequestFrom は、接続元（RemoteAddr）と X-Forwarded-For を指定して管理 API を呼ぶ（doJSON では設定できないため）。
func adminRequestFrom(t *testing.T, h http.Handler, tok, remoteAddr, forwarded string) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/ops/monitoring", nil)
	req.RemoteAddr = remoteAddr
	if forwarded != "" {
		req.Header.Set("X-Forwarded-For", forwarded)
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

// adminLoginMailsFor は、指定した管理者の通知だけを返す。
func adminLoginMailsFor(admin uuid.UUID) []sentMail {
	var out []sentMail
	for _, m := range adminLoginMails() {
		if strings.Contains(m.Text, admin.String()) {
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

	// 1. 管理者の新しいログインで1件。信頼できる前段（プライベートの接続元）経由なので、X-Forwarded-For の末尾が
	// 接続元IP として載り、偽装できる先頭側の値は載らない。国は判定手段が無いので「不明」（本体 #2340）。
	if code := adminRequestFrom(t, h, ta, "10.1.2.3:44321", "203.0.113.66, 198.51.100.23"); code != http.StatusOK {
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
	if !strings.Contains(m.Text, "接続元IP：198.51.100.23／国：不明\n") {
		t.Fatalf("ip/country line missing: %q", m.Text)
	}
	for _, bad := range []string{"203.0.113.66", "10.1.2.3"} {
		if strings.Contains(m.Text, bad) {
			t.Fatalf("notice contains %q: %q", bad, m.Text)
		}
	}
	for _, keep := range []string{"心当たりがない場合は", "このメールに認証情報・セッション情報は含まれていません。"} {
		if !strings.Contains(m.Text, keep) {
			t.Fatalf("notice lost %q: %q", keep, m.Text)
		}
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
	// 接続元IP は冪等キー（mail_sends）にも残らない。
	var keyWithIP int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM mail_sends WHERE starts_with(idempotency_key, $1) AND strpos(idempotency_key, '198.51.100.23') > 0`,
		"admin-login-"+admin.String()+"-").Scan(&keyWithIP); err != nil {
		t.Fatal(err)
	}
	if keyWithIP != 0 {
		t.Fatal("client ip stored in idempotency key")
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

// 本体 #2340: 公開IP から直接来て X-Forwarded-For を偽装しても、ヘッダーではなく接続元IP が載る。
// 接続元が空・IP として解釈できない場合も通知は止めず、IP 欄は「不明」（改行などの文字列をそのまま入れない）。
func TestAdminLoginNoticeClientIP(t *testing.T) {
	h := setupConfig(t, func(c *config.Config) { c.AdminLoginNoticeOff = false })
	cases := []struct {
		name, remoteAddr, forwarded, wantLine string
		absent                                []string
	}{
		{"public direct ignores spoofed header", "192.0.2.44:5555", "203.0.113.9", "接続元IP：192.0.2.44／国：不明\n", []string{"203.0.113.9"}},
		{"ipv6 direct", "[2001:db8::1]:443", "", "接続元IP：2001:db8::1／国：不明\n", nil},
		{"empty remote addr", "", "", "接続元IP：不明／国：不明\n", nil},
		{"unparsable remote addr", "not-an-ip\r\nBcc: x@example.com", "", "接続元IP：不明／国：不明\n", []string{"not-an-ip", "Bcc"}},
		{"trusted proxy with broken header falls back", "10.0.0.7:80", "garbage\nline", "接続元IP：10.0.0.7／国：不明\n", []string{"garbage"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			admin := uuid.New()
			tok := adminSessionToken(t, admin, "session-ip-"+uuid.NewString())
			if rec := doJSON(t, h, http.MethodGet, "/v1/me", tok, nil); rec.Code != http.StatusOK {
				t.Fatalf("me %d", rec.Code)
			}
			setAdmin(t, admin)
			if code := adminRequestFrom(t, h, tok, tc.remoteAddr, tc.forwarded); code != http.StatusOK {
				t.Fatalf("monitoring %d", code)
			}
			mails := adminLoginMailsFor(admin)
			if len(mails) != 1 {
				t.Fatalf("notices = %d, want 1", len(mails))
			}
			text := mails[0].Text
			if !strings.Contains(text, tc.wantLine) {
				t.Fatalf("want %q in %q", tc.wantLine, text)
			}
			for _, bad := range tc.absent {
				if strings.Contains(text, bad) {
					t.Fatalf("notice contains %q: %q", bad, text)
				}
			}
			if strings.Count(text, "\n") != 3 {
				t.Fatalf("unexpected line count: %q", text)
			}
		})
	}
}
