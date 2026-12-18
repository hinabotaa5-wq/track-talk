package config

import (
	"strings"
	"testing"
)

// 本番（Stripe の本番鍵）で防御の設定が欠けていたら、起動時に警告する（穴調査 2-8・8-9・6-10、本体 #2060）。
func TestSecurityWarnings(t *testing.T) {
	live := "sk" + "_live_" + "x"
	if got := (Config{StripeSecretKey: "sk_test_x"}).SecurityWarnings(); len(got) != 0 {
		t.Fatalf("test mode warned %v", got)
	}
	got := Config{StripeSecretKey: live, MailDevLog: true}.SecurityWarnings()
	joined := strings.Join(got, "\n")
	for _, want := range []string{"STAFF_MFA_REQUIRED", "COACH_EMAIL_2FA_REQUIRED", "MAIL_DEV_LOG"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %s in %v", want, got)
		}
	}
	if got := (Config{StripeSecretKey: live, StaffMFARequired: true, CoachEmail2FARequired: true}).SecurityWarnings(); len(got) != 0 {
		t.Fatalf("complete config warned %v", got)
	}
}
