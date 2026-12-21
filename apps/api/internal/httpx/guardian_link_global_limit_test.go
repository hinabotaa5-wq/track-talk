package httpx_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// 保護者リンクのメールは、利用者単位の上限（5通/日）に加えて全体でも
// 24時間60通で頭打ちにする（本体 #2182）。アカウントを増やしても、
// 認証メールと共有する送信枠を焼き切れないことを確かめる。
func TestGuardianLinkGlobalDailyCeiling(t *testing.T) {
	h := setup(t)
	minor := uuid.New()
	tm := tokenWithEmail(t, minor, "kid-"+uuid.NewString()[:8]+"@example.com")
	if rec := doJSON(t, h, http.MethodPut, "/v1/me/birth-month", tm, map[string]any{"birth_month": minorBirthMonth()}); rec.Code != http.StatusOK {
		t.Fatalf("birth month %d %s", rec.Code, rec.Body.String())
	}
	link := func(email string) (int, string) {
		rec := doJSON(t, h, http.MethodPost, "/v1/me/guardian-link", tm, map[string]any{"guardian_email": email})
		return rec.Code, rec.Body.String()
	}

	// 通常量は従来どおり送れる。
	if code, body := link(guardianEmail()); code != http.StatusCreated {
		t.Fatalf("normal send %d %s", code, body)
	}

	// ほかの利用者の送信記録で全体上限（24時間60通）まで積む。
	// 上の1通と合わせて60通になるよう59通入れる。
	marker := "global-limit-" + uuid.NewString()[:8] + "@example.com"
	defer execSQLArgs(t, `DELETE FROM guardian_consent_events WHERE guardian_email = $1`, marker)
	execSQLArgs(t, `
		INSERT INTO guardian_consent_events (minor_id, event, guardian_email)
		SELECT gen_random_uuid(), 'link_sent', $1 FROM generate_series(1, 59)`, marker)

	// 全体上限に達したら、この利用者自身は1通しか送っていなくても止まり、
	// 利用者単位の上限と同じ 429 rate_limited を返す。メールも出ない。
	blocked := guardianEmail()
	code, body := link(blocked)
	if code != http.StatusTooManyRequests || !strings.Contains(body, "rate_limited") {
		t.Fatalf("over global ceiling %d %s", code, body)
	}
	if mailsTo(blocked) != 0 {
		t.Fatalf("mail sent over ceiling %d", mailsTo(blocked))
	}

	// 24時間を過ぎた送信記録は数えない。
	execSQLArgs(t, `UPDATE guardian_consent_events SET created_at = now() - interval '25 hours' WHERE guardian_email = $1`, marker)
	if code, body := link(guardianEmail()); code != http.StatusCreated {
		t.Fatalf("after window %d %s", code, body)
	}
}
