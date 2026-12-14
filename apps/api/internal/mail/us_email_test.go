package mail

import (
	"strings"
	"testing"
)

// A11: usEmail（apps/web/lib/us-copy.ts）のサーバ側写しが、5種×日英で
// 件名・要点を持ち、保証表現を含まないことを固定する。
func TestUSEmailKindsAndLocales(t *testing.T) {
	kinds := []USEmailKind{
		USEmailOrderConfirmed, USEmailAnswerReady, USEmailClarificationRequired,
		USEmailRefundIssued, USEmailAnnouncement,
	}
	for _, kind := range kinds {
		for _, locale := range []string{"ja", "en"} {
			subject, body, ok := USEmail(kind, locale)
			if !ok || subject == "" || body == "" {
				t.Fatalf("%s/%s: ok=%v subject=%q", kind, locale, ok, subject)
			}
			for _, forbidden := range []string{"必ず速く", "治ります", "guaranteed", "will cure"} {
				if strings.Contains(subject+body, forbidden) {
					t.Fatalf("%s/%s contains %q", kind, locale, forbidden)
				}
			}
		}
	}
	// 要点：起算・自動更新なし・医療免責・24時間・医療情報を書かない。
	_, ja, _ := USEmail(USEmailOrderConfirmed, "ja")
	for _, want := range []string{"48時間", "自動更新", "医療上の診断ではありません"} {
		if !strings.Contains(ja, want) {
			t.Fatalf("orderConfirmed ja missing %q: %s", want, ja)
		}
	}
	_, en, _ := USEmail(USEmailClarificationRequired, "en")
	for _, want := range []string{"24 hours", "medical information"} {
		if !strings.Contains(en, want) {
			t.Fatalf("clarification en missing %q: %s", want, en)
		}
	}
	// en 以外は日本語、未知の種類は ok=false。
	subject, _, ok := USEmail(USEmailAnswerReady, "fr")
	if !ok || subject != "コーチの回答が届きました" {
		t.Fatalf("fallback locale: %q %v", subject, ok)
	}
	if _, _, ok := USEmail(USEmailKind("unknown"), "ja"); ok {
		t.Fatal("unknown kind must not be ok")
	}
	if _, ok := USMessage("", USEmailOrderConfirmed, "ja"); ok {
		t.Fatal("empty recipient must not be ok")
	}
	msg, ok := USMessage("user@example.com", USEmailRefundIssued, "en")
	if !ok || msg.To != "user@example.com" || msg.Subject != "Your refund has been issued" {
		t.Fatalf("USMessage: %+v %v", msg, ok)
	}
}
