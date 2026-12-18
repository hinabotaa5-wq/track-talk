package mail

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSend(t *testing.T) {
	var got struct {
		From    string   `json:"from"`
		To      []string `json:"to"`
		Subject string   `json:"subject"`
		Text    string   `json:"text"`
		HTML    string   `json:"html"`
	}
	var auth, idem string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/emails" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		auth, idem = r.Header.Get("Authorization"), r.Header.Get("Idempotency-Key")
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(`{"id":"em_1"}`))
	}))
	defer srv.Close()

	c := Client{APIKey: "re_test", From: "TrackTalk <no-reply@example.com>", APIBase: srv.URL}
	if err := c.Send(context.Background(), Message{To: "parent@example.com", Subject: "件名", Text: "本文"}, "key-1"); err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer re_test" || idem != "key-1" || got.From != c.From || len(got.To) != 1 || got.To[0] != "parent@example.com" || got.Subject != "件名" || got.Text != "本文" || !strings.Contains(got.HTML, "#0d3d8f") || !strings.Contains(got.HTML, "本文") {
		t.Fatalf("request %q %q %+v", auth, idem, got)
	}

	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"message":"invalid"}`, http.StatusUnprocessableEntity)
	}))
	defer failing.Close()
	c.APIBase = failing.URL
	if err := c.Send(context.Background(), Message{To: "parent@example.com"}, ""); err == nil {
		t.Fatal("expected error")
	}
}

func TestNotConfigured(t *testing.T) {
	if err := (Client{APIKey: "re_test"}).Send(context.Background(), Message{}, ""); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("no from: %v", err)
	}
	if err := (Client{DevLog: true}).Send(context.Background(), Message{To: "parent@example.com"}, ""); err != nil {
		t.Fatalf("dev log: %v", err)
	}
}

func TestSMTPConfiguredAndMessage(t *testing.T) {
	c := Client{SMTPHost: "smtp.gmail.com", SMTPUser: "u@gmail.com", From: "TrackTalk <u@gmail.com>"}
	if c.Configured() {
		t.Fatal("no password should not be configured")
	}
	c.SMTPPassword = "app-password"
	if !c.Configured() {
		t.Fatal("smtp should be configured")
	}
	msg := string(smtpMessage(c.From, "parent@example.com", "同意のお願い\r\nBcc: x@example.com", "本文です"))
	if !strings.Contains(msg, "Subject: =?utf-8?q?") || strings.Contains(msg, "\r\nBcc:") || !strings.Contains(msg, "To: parent@example.com\r\n") {
		t.Fatalf("message %q", msg)
	}
}

func decodeBase64(s string) (string, error) {
	decoded, err := base64.StdEncoding.DecodeString(s)
	return string(decoded), err
}

// decodeParts は smtpMessage の multipart を分解し、各パートをデコードして返す。
func decodeParts(t *testing.T, msg string) (textPart, htmlPart, boundary string) {
	t.Helper()
	for _, line := range strings.Split(msg, "\r\n") {
		if strings.HasPrefix(line, "Content-Type: multipart/alternative; boundary=") {
			boundary = strings.Trim(strings.TrimPrefix(line, "Content-Type: multipart/alternative; boundary="), "\"")
		}
	}
	if boundary == "" {
		t.Fatalf("no boundary in %q", msg)
	}
	for _, part := range strings.Split(msg, "--"+boundary) {
		sep := strings.Index(part, "\r\n\r\n")
		if sep < 0 {
			continue
		}
		head, body := part[:sep], strings.ReplaceAll(strings.TrimSpace(part[sep+4:]), "\r\n", "")
		decoded, err := decodeBase64(body)
		if err != nil {
			continue
		}
		if strings.Contains(head, "text/plain") {
			textPart = decoded
		}
		if strings.Contains(head, "text/html") {
			htmlPart = decoded
		}
	}
	return textPart, htmlPart, boundary
}

func TestSMTPMultipartTextIdentical(t *testing.T) {
	text := "1行目です。\n\n同意手続きはこちら：https://example.com/consent?a=1&b=2\n\n終わり。"
	msg := string(smtpMessage("TrackTalk <u@gmail.com>", "parent@example.com", "同意のお願い", text))
	textPart, htmlPart, _ := decodeParts(t, msg)
	if textPart != text {
		t.Fatalf("T1 text part differs: %q", textPart)
	}
	for _, want := range []string{"#0c2654", "#0d3d8f", "#0a5cff", "border-radius:16px", "max-width:480px", "padding:40px 16px", "padding:32px 28px", "color:#ffffff", "color:#6ccdff", "color:#ecf8ff", "color:#d4f0ff", "color-scheme\" content=\"light only\"", "Track", "Talk", "1行目です。"} {
		if !strings.Contains(htmlPart, want) {
			t.Fatalf("T2 html missing %q", want)
		}
	}
	if !strings.Contains(htmlPart, `<a href="https://example.com/consent?a=1&amp;b=2"`) {
		t.Fatalf("T4 inline URL not linkified: %q", htmlPart)
	}
}

func TestHTMLEscapesUserInput(t *testing.T) {
	msg := string(smtpMessage("TrackTalk <u@gmail.com>", "parent@example.com", "<b>件名</b>", "<script>alert(1)</script> と <b>太字</b>"))
	_, htmlPart, _ := decodeParts(t, msg)
	if strings.Contains(htmlPart, "<script>") || strings.Contains(htmlPart, "<b>") {
		t.Fatalf("T3 unescaped html: %q", htmlPart)
	}
	if !strings.Contains(htmlPart, "&lt;script&gt;") || !strings.Contains(htmlPart, "&lt;b&gt;件名&lt;/b&gt;") {
		t.Fatalf("T3 escaped form missing: %q", htmlPart)
	}
}

func TestLinkifyStandaloneAndNonURL(t *testing.T) {
	htmlPart := htmlBody("件名", "リンク:\nhttps://example.com/path\n\nexample.com はリンク化しない。")
	if !strings.Contains(htmlPart, `<a href="https://example.com/path"`) {
		t.Fatalf("T4 standalone URL not linkified: %q", htmlPart)
	}
	if strings.Contains(htmlPart, `<a href="example.com"`) {
		t.Fatalf("T4 non-URL linkified: %q", htmlPart)
	}
}

func TestBoundaryUnique(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 20; i++ {
		b := newBoundary("本文 tt-mail-")
		if seen[b] {
			t.Fatalf("T6 boundary repeated: %q", b)
		}
		seen[b] = true
	}
}

// SMTP が未設定でも、開示していない Resend の本番 API へは切り替えない（穴調査 7-2）。
func TestDoesNotFallBackToResendProduction(t *testing.T) {
	c := Client{APIKey: "re_test", From: "TrackTalk <no-reply@example.com>"}
	if c.Configured() {
		t.Fatal("SMTP なし・APIBase なしで送信可能と判定した（Resend 本番へ切り替わる）")
	}
	if err := c.Send(context.Background(), Message{To: "a@example.com", Subject: "s", Text: "t"}, "k"); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("Send err=%v, want ErrNotConfigured", err)
	}
}
