package mail

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestSendPromotionalSuppressedAndFooter(t *testing.T) {
	sent := []Message{}
	client := Client{DevLog: true, From: "TrackTalk <no-reply@example.com>"}
	_ = sent
	// 停止中は送らない（DevLog でも ErrSuppressed で止まる）。
	err := client.SendPromotional(context.Background(),
		Message{To: "user@example.com", Subject: "News", Text: "Hello"},
		"https://example.com/unsubscribe",
		func(context.Context, string) (bool, error) { return true, nil }, "k1")
	if !errors.Is(err, ErrSuppressed) {
		t.Fatalf("suppressed: %v", err)
	}
	// 停止確認ができない場合も送らない（fail-closed）。
	err = client.SendPromotional(context.Background(),
		Message{To: "user@example.com", Subject: "News", Text: "Hello"},
		"https://example.com/unsubscribe",
		func(context.Context, string) (bool, error) { return false, errors.New("db down") }, "k2")
	if err == nil || errors.Is(err, ErrSuppressed) {
		t.Fatalf("checker error: %v", err)
	}
	// 配信停止URLなし・checkerなしは送らない。
	if err := client.SendPromotional(context.Background(),
		Message{To: "user@example.com", Subject: "News", Text: "Hello"}, "",
		func(context.Context, string) (bool, error) { return false, nil }, "k3"); err == nil {
		t.Fatal("missing unsubscribe URL must fail")
	}
	if err := client.SendPromotional(context.Background(),
		Message{To: "user@example.com", Subject: "News", Text: "Hello"},
		"https://example.com/unsubscribe", nil, "k4"); err == nil {
		t.Fatal("missing checker must fail")
	}
	// フッターに住所・連絡先・配信停止案内が入る。
	footer := PromotionalFooter("https://example.com/unsubscribe")
	for _, want := range []string{PromotionalPostalAddress, SupportEmailAddress, "Unsubscribe: https://example.com/unsubscribe"} {
		if !strings.Contains(footer, want) {
			t.Fatalf("footer missing %q: %s", want, footer)
		}
	}
	// ハッシュは大文字小文字・前後空白を吸収し、原文を含まない。
	if RecipientHash(" User@Example.com ") != RecipientHash("user@example.com") {
		t.Fatal("hash normalization")
	}
	if strings.Contains(RecipientHash("user@example.com"), "user") {
		t.Fatal("hash leaks address")
	}
}
