package httpx

import (
	"strings"
	"testing"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/jst"
)

func TestIsMinorTreatsTheBirthMonthAsLateAsPossible(t *testing.T) {
	birth := time.Date(2008, time.October, 1, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		now  time.Time
		want bool
	}{
		// 2026年10月中は、誕生日が来たか分からないので18歳未満として扱う。
		{time.Date(2026, time.October, 31, 23, 59, 0, 0, jst.Zone), true},
		{time.Date(2026, time.November, 1, 0, 0, 0, 0, jst.Zone), false},
		// 日本時間で判定する（UTC ではまだ10月31日）。
		{time.Date(2026, time.October, 31, 15, 0, 0, 0, time.UTC), false},
		{time.Date(2025, time.December, 1, 0, 0, 0, 0, jst.Zone), true},
	}
	for _, c := range cases {
		if got := isMinor(birth, c.now); got != c.want {
			t.Errorf("isMinor(2008-10, %s) = %v, want %v", c.now, got, c.want)
		}
	}
	// 12月生まれは翌年1月1日に大人になる。
	december := time.Date(2008, time.December, 1, 0, 0, 0, 0, time.UTC)
	if !isMinor(december, time.Date(2026, time.December, 31, 12, 0, 0, 0, jst.Zone)) {
		t.Error("2008-12 should still be a minor on 2026-12-31")
	}
	if isMinor(december, time.Date(2027, time.January, 1, 0, 0, 0, 0, jst.Zone)) {
		t.Error("2008-12 should be an adult on 2027-01-01")
	}
}

func TestParseBirthMonth(t *testing.T) {
	now := time.Date(2026, time.October, 15, 12, 0, 0, 0, jst.Zone)
	if got, msg := parseBirthMonth("2009-04", now); msg != "" || !got.Equal(time.Date(2009, time.April, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("2009-04 = %v %q", got, msg)
	}
	// 今月生まれは確実に13歳未満なので拒否する（本体 #1959）。
	if _, msg := parseBirthMonth("2026-10", now); msg == "" {
		t.Fatal("this month (under 13) should be rejected")
	}
	// ちょうど13年前の月は受理し、その翌月は拒否する。
	if _, msg := parseBirthMonth("2013-10", now); msg != "" {
		t.Fatalf("13 years ago this month: %q", msg)
	}
	if _, msg := parseBirthMonth("2013-11", now); msg == "" {
		t.Fatal("under 13 by one month should be rejected")
	}
	for _, raw := range []string{"", "2026-11", "1925-09", "2009/04", "2009-13"} {
		if _, msg := parseBirthMonth(raw, now); msg == "" {
			t.Errorf("%q should be rejected", raw)
		}
	}
}

func TestFormatYenNumber(t *testing.T) {
	if got := formatYenNumber(3000); got != "3,000" {
		t.Fatalf("got %q", got)
	}
	if got := formatYenNumber(500); got != "500" {
		t.Fatalf("got %q", got)
	}
}

// 同意のお願いと同意の受付のメールは、サポートプランの同意として書く。前の仕組みの月の上限・購入の通知と、
// サポートプランでは使わない PayPay には触れない。
func TestGuardianMailsAreForTheSupportPlan(t *testing.T) {
	at := time.Date(2026, time.November, 5, 12, 0, 0, 0, time.UTC)
	amount := int32(1000)
	mails := map[string]string{
		"link": guardianLinkMail("parent@example.com", "https://example.com/guardian/x", "ja").Text,
		"consented": guardianConsentedMail("parent@example.com",
			db.GuardianConsent{ConsentedAt: &at, SelfPayLimitYen: 1500}, "https://example.com/guardian/y", "ja").Text,
		"purchase": guardianPurchaseMail(db.GuardianNotice{GuardianEmail: "parent@example.com", AmountYen: &amount, CreatedAt: at},
			1000, 1500, "https://example.com/guardian/z", "ja").Text,
		"manage": guardianManageLinkMail("parent@example.com", "https://example.com/guardian/w", "ja").Text,
	}
	// 本体 #1577：保護者メール3通ともアカウント名を示さず「お子さまのアカウント」とだけ書く。
	for name, text := range mails {
		if !strings.Contains(text, "お子さまのアカウント") {
			t.Errorf("%s mail should contain お子さまのアカウント:\n%s", name, text)
		}
		if strings.Contains(text, "アカウント名") {
			t.Errorf("%s mail should not contain アカウント名:\n%s", name, text)
		}
	}
	for _, name := range []string{"link", "consented"} {
		text := mails[name]
		for _, want := range []string{"継続プラン", "クレジットカード"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s mail should contain %q:\n%s", name, want, text)
			}
		}
		for _, banned := range []string{"上限", "PayPay", "購入のたび", "購入するたび", "動画添削", "1,500"} {
			if strings.Contains(text, banned) {
				t.Errorf("%s mail should not contain %q:\n%s", name, banned, text)
			}
		}
	}
	// 管理用リンク入りのメールは、同意受付・購入通知・送り直しのどれも期限（発行から30日）と
	// 期限切れのときの送り直し手順を書く。「いつでも取り消せます」とだけ書かない。
	for _, name := range []string{"consented", "purchase", "manage"} {
		for _, want := range []string{"リンクの有効期限は発行から30日です", "/me/coaching"} {
			if !strings.Contains(mails[name], want) {
				t.Errorf("%s mail should contain %q:\n%s", name, want, mails[name])
			}
		}
	}
	if strings.Contains(mails["manage"], "同意依頼が届いています") {
		t.Errorf("manage mail should not ask for consent again:\n%s", mails["manage"])
	}
	if !strings.Contains(mails["consented"], "2026年11月5日 21:00") {
		t.Errorf("consented mail should show the consent time in JST:\n%s", mails["consented"])
	}
}

// 英語表示の家庭には保護者メール3通とも英語で送る（日時 JST 明記・金額 ¥ 表記）。
func TestGuardianMailsInEnglish(t *testing.T) {
	at := time.Date(2026, time.November, 5, 12, 0, 0, 0, time.UTC)
	amount := int32(1000)
	mails := map[string]struct{ subject, text string }{}
	link := guardianLinkMail("parent@example.com", "https://example.com/guardian/x", "en")
	mails["link"] = struct{ subject, text string }{link.Subject, link.Text}
	consented := guardianConsentedMail("parent@example.com",
		db.GuardianConsent{ConsentedAt: &at, SelfPayLimitYen: 1500}, "https://example.com/guardian/y", "en")
	mails["consented"] = struct{ subject, text string }{consented.Subject, consented.Text}
	purchase := guardianPurchaseMail(db.GuardianNotice{GuardianEmail: "parent@example.com", AmountYen: &amount, CreatedAt: at},
		1000, 1500, "https://example.com/guardian/z", "en")
	mails["purchase"] = struct{ subject, text string }{purchase.Subject, purchase.Text}
	manage := guardianManageLinkMail("parent@example.com", "https://example.com/guardian/w", "en")
	mails["manage"] = struct{ subject, text string }{manage.Subject, manage.Text}
	for name, m := range mails {
		for _, r := range m.subject + m.text {
			if r > 0x2fff {
				t.Errorf("%s mail should be English only:\n%s\n%s", name, m.subject, m.text)
				break
			}
		}
		if !strings.Contains(m.text, "child's account") {
			t.Errorf("%s mail should contain your child's account:\n%s", name, m.text)
		}
	}
	if !strings.Contains(mails["consented"].text, "2026-11-05 21:00 JST") {
		t.Errorf("consented mail time:\n%s", mails["consented"].text)
	}
	for _, name := range []string{"consented", "purchase", "manage"} {
		for _, want := range []string{"valid for 30 days", "/me/coaching"} {
			if !strings.Contains(mails[name].text, want) {
				t.Errorf("%s mail should contain %q:\n%s", name, want, mails[name].text)
			}
		}
	}
	if !strings.Contains(mails["purchase"].subject, "¥1,000") {
		t.Errorf("purchase mail subject: %s", mails["purchase"].subject)
	}
}
