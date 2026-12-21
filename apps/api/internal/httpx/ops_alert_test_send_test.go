package httpx_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/hinata/track-talk/apps/api/internal/config"
)

const opsAlertTestPath = "/v1/admin/ops/alert-test"

// mailsSentTo は、そのアドレスに届いたメール（宛先1件のもの）。
func mailsSentTo(to string) []sentMail {
	testOutboxMu.Lock()
	defer testOutboxMu.Unlock()
	var out []sentMail
	for _, m := range testOutbox {
		if len(m.To) == 1 && m.To[0] == to {
			out = append(out, m)
		}
	}
	return out
}

// testClock は、試験送信のクールダウンを実時間の sleep なしで進めるための時計。
type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func opsAlertErrorCode(t *testing.T, body []byte) string {
	t.Helper()
	var got struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("error body %q: %v", body, err)
	}
	return got.Error.Code
}

// 本体 #2177: 管理画面から警告メール（alertOps）を設定済みの宛先へ1通だけ試験送信する。
func TestAdminOpsAlertTestSend(t *testing.T) {
	opsTo := "ops-alert-" + uuid.NewString() + "@example.com"
	clock := &testClock{now: time.Date(2026, 12, 21, 14, 0, 0, 0, time.UTC)}
	h := setupConfig(t, func(c *config.Config) {
		c.OpsAlertEmail = opsTo
		c.Clock = clock.Now
	})
	_, tadmin := auditAdmin(t, h)
	user := uuid.New()
	tuser := token(t, user)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tuser, nil); rec.Code != http.StatusOK {
		t.Fatalf("user me %d", rec.Code)
	}

	// 1. 未ログイン・非管理者は既存の管理 API と同じ応答で断られ、メールは送られない。
	if rec := doJSON(t, h, http.MethodPost, opsAlertTestPath, "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous = %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, opsAlertTestPath, tuser, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin = %d %s", rec.Code, rec.Body.String())
	}
	if n := len(mailsSentTo(opsTo)); n != 0 {
		t.Fatalf("mails before admin send = %d", n)
	}

	// 2・3. 管理者は 200。本文で宛先・件名・本文を指定しても効かず、設定値宛ての固定文面で1通だけ送られる。
	other := "attacker-" + uuid.NewString() + "@example.com"
	rec := doJSON(t, h, http.MethodPost, opsAlertTestPath, tadmin, map[string]any{
		"to": other, "email": other, "subject": "custom subject", "text": "custom body",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("admin send = %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), opsTo) {
		t.Fatalf("response leaks recipient: %s", rec.Body.String())
	}
	sent := mailsSentTo(opsTo)
	if len(sent) != 1 {
		t.Fatalf("mails to ops = %d, want 1", len(sent))
	}
	if n := len(mailsSentTo(other)); n != 0 {
		t.Fatalf("mails to body address = %d", n)
	}
	m := sent[0]
	if m.Subject != "[TrackTalk] 警告メールの試験送信" {
		t.Fatalf("subject = %q", m.Subject)
	}
	for _, want := range []string{"これは試験送信です。異常は発生していません。", "2026-12-21 23:00:00 (JST)"} {
		if !strings.Contains(m.Text, want) {
			t.Fatalf("text %q lacks %q", m.Text, want)
		}
	}
	for _, bad := range []string{"custom", opsTo} {
		if strings.Contains(m.Subject+m.Text, bad) {
			t.Fatalf("mail contains %q: %+v", bad, m)
		}
	}

	// 8. 60秒以内の再送信は 429 rate_limited（Retry-After 付き）で断られ、2通目は送られない。
	clock.Advance(59 * time.Second)
	rec = doJSON(t, h, http.MethodPost, opsAlertTestPath, tadmin, nil)
	if rec.Code != http.StatusTooManyRequests || opsAlertErrorCode(t, rec.Body.Bytes()) != "rate_limited" {
		t.Fatalf("cooldown = %d %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != "1" {
		t.Fatalf("Retry-After = %q, want 1", got)
	}
	if n := len(mailsSentTo(opsTo)); n != 1 {
		t.Fatalf("mails during cooldown = %d, want 1", n)
	}

	// 8・9. 60秒経過後は再び送れ、冪等キーで握り潰されずに2通目が実際に送られる。
	clock.Advance(time.Second)
	rec = doJSON(t, h, http.MethodPost, opsAlertTestPath, tadmin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("after cooldown = %d %s", rec.Code, rec.Body.String())
	}
	if n := len(mailsSentTo(opsTo)); n != 2 {
		t.Fatalf("mails after cooldown = %d, want 2", n)
	}

	// 7. 送信基盤が失敗したら 502 の汎用エラー。生エラー・宛先は応答に出さない。失敗もクールダウンに数える。
	clock.Advance(time.Minute)
	testMailDown.Store(true)
	rec = doJSON(t, h, http.MethodPost, opsAlertTestPath, tadmin, nil)
	testMailDown.Store(false)
	if rec.Code != http.StatusBadGateway || opsAlertErrorCode(t, rec.Body.Bytes()) != "ops_alert_send_failed" {
		t.Fatalf("send failure = %d %s", rec.Code, rec.Body.String())
	}
	for _, bad := range []string{opsTo, "unavailable", "503", "resend", "status"} {
		if strings.Contains(strings.ToLower(rec.Body.String()), bad) {
			t.Fatalf("failure response leaks %q: %s", bad, rec.Body.String())
		}
	}
	if n := len(mailsSentTo(opsTo)); n != 2 {
		t.Fatalf("mails after failure = %d, want 2", n)
	}
	if rec := doJSON(t, h, http.MethodPost, opsAlertTestPath, tadmin, nil); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("retry right after failure = %d %s", rec.Code, rec.Body.String())
	}
}

// 4〜6. 宛先未設定・プレースホルダー・メール未設定は 409 と理由コードで、送信しない。
func TestAdminOpsAlertTestSetupProblems(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*config.Config)
		code   string
	}{
		{"missing", func(c *config.Config) { c.OpsAlertEmail = "" }, "ops_alert_email_missing"},
		{"blank", func(c *config.Config) { c.OpsAlertEmail = "   " }, "ops_alert_email_missing"},
		{"placeholder", func(c *config.Config) { c.OpsAlertEmail = "your-address@gmail.com" }, "ops_alert_email_placeholder"},
		{"placeholder upper with spaces", func(c *config.Config) { c.OpsAlertEmail = "  YOUR-ADDRESS@Gmail.COM \n" }, "ops_alert_email_placeholder"},
		{"mail not configured", func(c *config.Config) {
			c.OpsAlertEmail = "ops-unset-" + uuid.NewString() + "@example.com"
			c.ResendAPIKey = ""
			c.MailFrom = ""
			c.MailAPIBase = ""
		}, "mail_not_configured"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var cfg config.Config
			h := setupConfig(t, func(c *config.Config) {
				tc.mutate(c)
				cfg = *c
			})
			_, tadmin := auditAdmin(t, h)
			testOutboxMu.Lock()
			before := len(testOutbox)
			testOutboxMu.Unlock()
			rec := doJSON(t, h, http.MethodPost, opsAlertTestPath, tadmin, nil)
			if rec.Code != http.StatusConflict || opsAlertErrorCode(t, rec.Body.Bytes()) != tc.code {
				t.Fatalf("got %d %s, want 409 %s", rec.Code, rec.Body.String(), tc.code)
			}
			if addr := strings.TrimSpace(cfg.OpsAlertEmail); addr != "" && strings.Contains(strings.ToLower(rec.Body.String()), strings.ToLower(addr)) {
				t.Fatalf("response leaks setting: %s", rec.Body.String())
			}
			testOutboxMu.Lock()
			after := len(testOutbox)
			testOutboxMu.Unlock()
			if after != before {
				t.Fatalf("mails sent = %d, want 0", after-before)
			}
			// 設定の問題ではクールダウンを使わない（直してすぐ試せる）。
			if rec := doJSON(t, h, http.MethodPost, opsAlertTestPath, tadmin, nil); rec.Code != http.StatusConflict {
				t.Fatalf("second try = %d %s", rec.Code, rec.Body.String())
			}
		})
	}
}

// 本体 #2192: 試験送信は1日（日本時間0時区切り）10回まで。上限到達後は 429 と専用コードで止まり、日付が変わると再び送れる。
func TestAdminOpsAlertTestDailyLimit(t *testing.T) {
	opsTo := "ops-alert-" + uuid.NewString() + "@example.com"
	// 2026-12-21 23:00 JST
	clock := &testClock{now: time.Date(2026, 12, 21, 14, 0, 0, 0, time.UTC)}
	h := setupConfig(t, func(c *config.Config) {
		c.OpsAlertEmail = opsTo
		c.Clock = clock.Now
	})
	_, tadmin := auditAdmin(t, h)

	// 送信失敗は回数に数えない（記録が残らない）。クールダウンには数える。
	testMailDown.Store(true)
	if rec := doJSON(t, h, http.MethodPost, opsAlertTestPath, tadmin, nil); rec.Code != http.StatusBadGateway {
		t.Fatalf("failed send = %d %s", rec.Code, rec.Body.String())
	}
	testMailDown.Store(false)
	clock.Advance(time.Minute)

	// 上限内（10回）は従来どおり60秒ごとに送れる。
	for i := 0; i < 10; i++ {
		if rec := doJSON(t, h, http.MethodPost, opsAlertTestPath, tadmin, nil); rec.Code != http.StatusOK {
			t.Fatalf("send %d = %d %s", i+1, rec.Code, rec.Body.String())
		}
		clock.Advance(time.Minute)
	}
	if n := len(mailsSentTo(opsTo)); n != 10 {
		t.Fatalf("mails = %d, want 10", n)
	}

	// 11回目（23:11 JST）は止まり、理由のコードと日付が変わるまでの秒数が返る。宛先は出さない。
	rec := doJSON(t, h, http.MethodPost, opsAlertTestPath, tadmin, nil)
	if rec.Code != http.StatusTooManyRequests || opsAlertErrorCode(t, rec.Body.Bytes()) != "ops_alert_test_daily_limit" {
		t.Fatalf("11th = %d %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != "2940" {
		t.Fatalf("Retry-After = %q, want 2940", got)
	}
	if strings.Contains(rec.Body.String(), opsTo) {
		t.Fatalf("response leaks recipient: %s", rec.Body.String())
	}
	if n := len(mailsSentTo(opsTo)); n != 10 {
		t.Fatalf("mails after limit = %d, want 10", n)
	}
	// 上限中に時間が経っても、同じ日のうちは止まったまま。
	clock.Advance(48 * time.Minute) // 23:59 JST
	if rec := doJSON(t, h, http.MethodPost, opsAlertTestPath, tadmin, nil); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("23:59 = %d %s", rec.Code, rec.Body.String())
	}

	// 日本時間の0時を過ぎると再び送れる。
	clock.Advance(time.Minute) // 00:00 JST
	if rec := doJSON(t, h, http.MethodPost, opsAlertTestPath, tadmin, nil); rec.Code != http.StatusOK {
		t.Fatalf("next day = %d %s", rec.Code, rec.Body.String())
	}
	if n := len(mailsSentTo(opsTo)); n != 11 {
		t.Fatalf("mails next day = %d, want 11", n)
	}
}
