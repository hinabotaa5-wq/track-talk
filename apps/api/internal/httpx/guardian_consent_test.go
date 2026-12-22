package httpx_test

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// lastMailTo は、そのアドレスに最後に届いたメール。
func lastMailTo(t *testing.T, to string) sentMail {
	t.Helper()
	testOutboxMu.Lock()
	defer testOutboxMu.Unlock()
	for i := len(testOutbox) - 1; i >= 0; i-- {
		if m := testOutbox[i]; len(m.To) == 1 && m.To[0] == to {
			return m
		}
	}
	t.Fatalf("no mail to %s", to)
	return sentMail{}
}

func guardianEvents(t *testing.T, minor uuid.UUID) string {
	t.Helper()
	var events string
	queryRowArgs(t, `SELECT COALESCE(string_agg(event, ',' ORDER BY id), '') FROM guardian_consent_events WHERE minor_id = $1`, []any{minor}, &events)
	return events
}

// 同意用のリンクは推測できず、期限があり、同意には1回しか使えない。本人のアカウントからは同意できない。
func TestGuardianConsentLinkIsSingleUseAndExpires(t *testing.T) {
	h := setup(t)
	minor, tm := demoUser(t, h, time.Date(time.Now().Year()-15, 1, 1, 0, 0, 0, 0, time.UTC))
	email := guardianEmail()
	gt := issueGuardianLink(t, h, tm, email)
	gp := "/v1/guardian/" + gt
	consent := map[string]any{"guardian_name": "山田 太郎", "relationship": "father", "self_pay_limit_yen": 1500, "agree": true}

	// 本人のログインで同意用の API を呼んでも、トークンを知らなければ同意できない。
	if rec := doJSON(t, h, "POST", "/v1/guardian/"+strings.Repeat("A", 43)+"/consent", tm, consent); rec.Code != 404 {
		t.Fatalf("guess %d", rec.Code)
	}
	if rec := doJSON(t, h, "POST", "/v1/me/guardian-consent", tm, consent); rec.Code != 404 && rec.Code != 405 {
		t.Fatalf("self consent route %d", rec.Code)
	}

	if rec := doJSON(t, h, "POST", gp+"/consent", "", consent); rec.Code != 200 {
		t.Fatalf("consent %d %s", rec.Code, rec.Body.String())
	}
	// 同じリンクで二度目の同意はできない（撤回のあとでも）。
	if rec := doJSON(t, h, "POST", gp+"/consent", "", consent); rec.Code != 409 {
		t.Fatalf("reuse while consented %d", rec.Code)
	}
	if rec := doJSON(t, h, "POST", gp+"/revoke", "", nil); rec.Code != 200 {
		t.Fatalf("revoke %d", rec.Code)
	}
	rec := doJSON(t, h, "POST", gp+"/consent", "", consent)
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "consent_link_used") {
		t.Fatalf("reuse after revoke %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, "GET", gp, "", nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"can_consent":false`) {
		t.Fatalf("page after revoke %d %s", rec.Code, rec.Body.String())
	}

	// 新しいリンクなら同意し直せる。出してから30日を過ぎたリンクは使えない。
	fresh := issueGuardianLink(t, h, tm, email)
	execSQLArgs(t, `UPDATE guardian_consents SET link_issued_at = now() - interval '31 days' WHERE minor_id = $1`, minor)
	if rec := doJSON(t, h, "POST", "/v1/guardian/"+fresh+"/consent", "", consent); rec.Code != 404 {
		t.Fatalf("expired link %d", rec.Code)
	}
	execSQLArgs(t, `UPDATE guardian_consents SET link_issued_at = now() WHERE minor_id = $1`, minor)
	if rec := doJSON(t, h, "POST", "/v1/guardian/"+fresh+"/consent", "", consent); rec.Code != 200 {
		t.Fatalf("consent with new link %d %s", rec.Code, rec.Body.String())
	}

	// 変更用のリンクも期限を過ぎると使えない。
	manage := guardianLinkPattern.FindStringSubmatch(lastMailTo(t, email).Text)[1]
	if rec := doJSON(t, h, "GET", "/v1/guardian/"+manage, "", nil); rec.Code != 200 {
		t.Fatalf("manage link %d", rec.Code)
	}
	execSQLArgs(t, `UPDATE guardian_manage_links SET expires_at = now() - interval '1 minute' WHERE minor_id = $1`, minor)
	if rec := doJSON(t, h, "GET", "/v1/guardian/"+manage, "", nil); rec.Code != 404 {
		t.Fatalf("expired manage link %d", rec.Code)
	}
}

// 保護者トークンの URL への GET の回数制限（監査 S9-02）は、使えないトークンへの今までの応答を変えず、
// 閾値を超えたときだけ 429 にする。ほかの公開 GET は数えない。
func TestGuardianPublicGetRateLimit(t *testing.T) {
	h := setup(t)
	const gone = `{"error":{"code":"not_found","message":"このリンクは使えません（リンクの有効期限は発行から30日です）。お子さまにTrackTalkへログインしてもらい、「継続プランの準備」ページ（/me/coaching）から新しいリンクをメールで送ってもらってください"}}`
	for i := 0; i < 60; i++ {
		path := "/v1/guardian/" + strings.Repeat("A", 43)
		if i%2 == 1 {
			path = "/v1/guardian/short/contracts"
		}
		rec := doJSON(t, h, "GET", path, "", nil)
		if rec.Code != 404 || strings.TrimSpace(rec.Body.String()) != gone {
			t.Fatalf("read %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	rec := doJSON(t, h, "GET", "/v1/guardian/"+strings.Repeat("A", 43), "", nil)
	if rec.Code != 429 || !strings.Contains(rec.Body.String(), `"code":"rate_limited"`) {
		t.Fatalf("over limit %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, "GET", "/health", "", nil); rec.Code != 200 {
		t.Fatalf("health %d", rec.Code)
	}
}

// 保護者のページのリンク（manage）は最新の1本だけが使える。新しいリンクを出すと前のリンクは失効し、
// 同意を取り消すとすべて失効する。再び同意しても古いリンクは生き返らない（穴調査 1-1）。
func TestGuardianManageLinksAreRevokedOnReissueAndRevoke(t *testing.T) {
	h := setup(t)
	minor, tm := demoUser(t, h, time.Date(time.Now().Year()-15, 1, 1, 0, 0, 0, 0, time.UTC))
	email := guardianEmail()
	consent := map[string]any{"guardian_name": "山田 太郎", "relationship": "father", "self_pay_limit_yen": 1500, "agree": true}
	gt := issueGuardianLink(t, h, tm, email)
	// 前に出したリンクが残っていても、新しいリンクを出すと消える（同意の確認メールで新しいリンクを出す）。
	execSQLArgs(t, `INSERT INTO guardian_manage_links (token_hash, minor_id, expires_at) VALUES ('stale-hash', $1, now() + interval '30 days')`, minor)
	if rec := doJSON(t, h, "POST", "/v1/guardian/"+gt+"/consent", "", consent); rec.Code != 200 {
		t.Fatalf("consent %d %s", rec.Code, rec.Body.String())
	}
	var links int
	queryRowArgs(t, `SELECT count(*) FROM guardian_manage_links WHERE minor_id = $1`, []any{minor}, &links)
	if links != 1 {
		t.Fatalf("manage links after consent = %d, want 1", links)
	}
	first := guardianLinkPattern.FindStringSubmatch(lastMailTo(t, email).Text)[1]
	if rec := doJSON(t, h, "GET", "/v1/guardian/"+first, "", nil); rec.Code != 200 {
		t.Fatalf("manage link %d", rec.Code)
	}

	// manage リンクで取り消すと、そのリンクを含めすべて失効する。
	if rec := doJSON(t, h, "POST", "/v1/guardian/"+first+"/revoke", "", nil); rec.Code != 200 {
		t.Fatalf("revoke %d %s", rec.Code, rec.Body.String())
	}
	queryRowArgs(t, `SELECT count(*) FROM guardian_manage_links WHERE minor_id = $1`, []any{minor}, &links)
	if links != 0 {
		t.Fatalf("manage links after revoke = %d, want 0", links)
	}

	// 新しい同意用リンクで同意し直しても、取り消し前のリンクは使えない。新しいリンクは使える。
	fresh := issueGuardianLink(t, h, tm, email)
	if rec := doJSON(t, h, "POST", "/v1/guardian/"+fresh+"/consent", "", consent); rec.Code != 200 {
		t.Fatalf("reconsent %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, "GET", "/v1/guardian/"+first, "", nil); rec.Code != 404 {
		t.Fatalf("old manage link after reconsent %d", rec.Code)
	}
	second := guardianLinkPattern.FindStringSubmatch(lastMailTo(t, email).Text)[1]
	if second == first {
		t.Fatal("新しいリンクが出ていない")
	}
	if rec := doJSON(t, h, "GET", "/v1/guardian/"+second, "", nil); rec.Code != 200 {
		t.Fatalf("new manage link %d", rec.Code)
	}
}

// 同意済みでも、本人が同じアドレスへ管理用リンクを送り直せる（期限切れ・紛失からの回復）。
// 送り直しは同意のお願いではなく管理用リンクで、前の管理用リンクは失効し、別のアドレスへは送れない。
func TestGuardianManageLinkCanBeResentAfterConsent(t *testing.T) {
	h := setup(t)
	minor, tm := demoUser(t, h, time.Date(time.Now().Year()-15, 1, 1, 0, 0, 0, 0, time.UTC))
	email := guardianEmail()
	gt := issueGuardianLink(t, h, tm, email)
	consent := map[string]any{"guardian_name": "山田 太郎", "relationship": "father", "agree": true}
	if rec := doJSON(t, h, "POST", "/v1/guardian/"+gt+"/consent", "", consent); rec.Code != 200 {
		t.Fatalf("consent %d %s", rec.Code, rec.Body.String())
	}
	first := guardianLinkPattern.FindStringSubmatch(lastMailTo(t, email).Text)[1]
	// 管理用リンクが期限切れになっても、同意済みのまま送り直せる。
	execSQLArgs(t, `UPDATE guardian_manage_links SET expires_at = now() - interval '1 minute' WHERE minor_id = $1`, minor)
	if rec := doJSON(t, h, "GET", "/v1/guardian/"+first, "", nil); rec.Code != 404 {
		t.Fatalf("expired manage link %d", rec.Code)
	}
	if rec := doJSON(t, h, "POST", "/v1/me/guardian-link", tm, map[string]any{}); rec.Code != 201 {
		t.Fatalf("resend after consent %d %s", rec.Code, rec.Body.String())
	}
	mail := lastMailTo(t, email)
	if mail.Subject != "保護者のページのリンクを送り直しました" {
		t.Fatalf("resend mail subject %q", mail.Subject)
	}
	if !strings.Contains(mail.Text, "リンクの有効期限は発行から30日です") || strings.Contains(mail.Text, "同意依頼が届いています") {
		t.Fatalf("resend mail text:\n%s", mail.Text)
	}
	second := guardianLinkPattern.FindStringSubmatch(mail.Text)[1]
	if second == first {
		t.Fatal("新しい管理用リンクが出ていない")
	}
	if rec := doJSON(t, h, "GET", "/v1/guardian/"+first, "", nil); rec.Code != 404 {
		t.Fatalf("old manage link after resend %d", rec.Code)
	}
	rec := doJSON(t, h, "GET", "/v1/guardian/"+second, "", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"status":"consented"`) {
		t.Fatalf("new manage link %d %s", rec.Code, rec.Body.String())
	}
	// 同意済みでも送り先は同じアドレスだけ。
	if rec := doJSON(t, h, "POST", "/v1/me/guardian-link", tm, map[string]any{"guardian_email": guardianEmail()}); rec.Code != 409 {
		t.Fatalf("resend to another address %d %s", rec.Code, rec.Body.String())
	}
}
