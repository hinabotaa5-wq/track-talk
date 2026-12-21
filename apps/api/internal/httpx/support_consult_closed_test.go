package httpx_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/internal/httpx"
)

// 本体 #2170：パーソナル指導（継続プラン）を閉じている間は、閉じる前から残っている未成年の無料相談を
// 聞き直しへの回答・提案・保護者への送付・保護者の同意のどこからも先へ進められず、契約も支払い画面もできない。
func TestSupportConsultClosedBlocksGuardianPath(t *testing.T) {
	h := setup(t)
	coach, tc := consultCoach(t, h)
	tm, gt := guardianMinor(t, h)
	id := sendConsult(t, h, tm, coach, consultAnswersBody())
	var athlete uuid.UUID
	queryRowArgs(t, `SELECT athlete_id FROM support_consults WHERE id=$1`, []any{id}, &athlete)
	countContracts := func() (n int) {
		queryRowArgs(t, `SELECT count(*)::int FROM coaching_contracts WHERE requester_id=$1`, []any{athlete}, &n)
		return
	}
	countCheckouts := func() (n int) {
		queryRowArgs(t, `SELECT count(*)::int FROM coaching_payments p JOIN coaching_contracts c ON c.id = p.contract_id WHERE c.requester_id=$1`, []any{athlete}, &n)
		return
	}
	status := func() (s string) {
		queryRowArgs(t, `SELECT status FROM support_consults WHERE id=$1`, []any{id}, &s)
		return
	}
	if r := doJSON(t, h, "POST", "/v1/support-consults/"+id+"/ask", tc, map[string]any{"question": "週末は練習できますか"}); r.Code != 200 {
		t.Fatalf("ask %d %s", r.Code, r.Body.String())
	}

	// 聞き直し中のまま提供が閉じられた → 答えても進まない。
	httpx.CloseCoachingForTest(athlete)
	if r := doJSON(t, h, "POST", "/v1/support-consults/"+id+"/answer", tm, map[string]any{"answer": "土日は練習できます"}); r.Code != http.StatusForbidden || status() != "clarifying" {
		t.Fatalf("answer while closed %d %s status=%s", r.Code, r.Body.String(), status())
	}

	// 回答済み（requested）で閉じられた → コーチは提案を作れない。
	httpx.OpenCoachingForTest(athlete)
	if r := doJSON(t, h, "POST", "/v1/support-consults/"+id+"/answer", tm, map[string]any{"answer": "土日は練習できます"}); r.Code != 200 {
		t.Fatalf("answer %d %s", r.Code, r.Body.String())
	}
	httpx.CloseCoachingForTest(athlete)
	if r := doJSON(t, h, "POST", "/v1/support-consults/"+id+"/propose", tc, proposalBody()); r.Code != http.StatusForbidden || status() != "requested" {
		t.Fatalf("propose while closed %d %s status=%s", r.Code, r.Body.String(), status())
	}

	// 提案済み（proposed）で閉じられた → 保護者に送れない。
	httpx.OpenCoachingForTest(athlete)
	if r := doJSON(t, h, "POST", "/v1/support-consults/"+id+"/propose", tc, proposalBody()); r.Code != 200 {
		t.Fatalf("propose %d %s", r.Code, r.Body.String())
	}
	httpx.CloseCoachingForTest(athlete)
	if r := doJSON(t, h, "POST", "/v1/support-consults/"+id+"/send-to-guardian", tm, nil); r.Code != http.StatusForbidden || status() != "proposed" {
		t.Fatalf("send while closed %d %s status=%s", r.Code, r.Body.String(), status())
	}

	// 保護者に送られた（sent_to_guardian）あとで閉じられた → 保護者が同意しても契約も支払い画面もできない。
	httpx.OpenCoachingForTest(athlete)
	if r := doJSON(t, h, "POST", "/v1/support-consults/"+id+"/send-to-guardian", tm, nil); r.Code != 200 {
		t.Fatalf("send %d %s", r.Code, r.Body.String())
	}
	httpx.CloseCoachingForTest(athlete)
	r := doJSON(t, h, "POST", "/v1/guardian/"+gt+"/support-consults/"+id+"/consent", "", consentBody)
	if r.Code != http.StatusForbidden || strings.Contains(r.Body.String(), "checkout_url") {
		t.Fatalf("guardian consent while closed %d %s", r.Code, r.Body.String())
	}
	if status() != "sent_to_guardian" || countContracts() != 0 || countCheckouts() != 0 {
		t.Fatalf("after closed consent status=%s contracts=%d checkouts=%d", status(), countContracts(), countCheckouts())
	}
	// 断ることは閉じていてもできる。
	if r := doJSON(t, h, "POST", "/v1/guardian/"+gt+"/support-consults/"+id+"/decline", "", nil); r.Code != 200 {
		t.Fatalf("guardian decline while closed %d %s", r.Code, r.Body.String())
	}
}

// 本体 #2170：閉じる前にできていた保護者同意待ちの契約も、閉じている間は保護者の同意で始まらない。
func TestCoachingGuardianContractConsentClosed(t *testing.T) {
	h := setup(t)
	tm, gt := guardianMinor(t, h)
	_, id := minorAccepted(t, h, tm)
	var athlete uuid.UUID
	queryRowArgs(t, `SELECT requester_id FROM coaching_contracts WHERE id=$1`, []any{id}, &athlete)
	httpx.CloseCoachingForTest(athlete)
	rec := doJSON(t, h, http.MethodPost, "/v1/guardian/"+gt+"/contracts/"+id+"/consent", "", map[string]any{"agree_report": true, "agree_detection": true})
	if rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), "checkout_url") {
		t.Fatalf("guardian contract consent while closed %d %s", rec.Code, rec.Body.String())
	}
	var st string
	var consents int
	queryRowArgs(t, `SELECT status FROM coaching_contracts WHERE id=$1`, []any{id}, &st)
	queryRowArgs(t, `SELECT count(*)::int FROM coaching_contract_consents WHERE contract_id=$1 AND party='guardian'`, []any{id}, &consents)
	if st != "accepted" || consents != 0 {
		t.Fatalf("contract status=%s guardian consents=%d", st, consents)
	}
}

// 本体 #2170：聞き直し中（clarifying）の相談も、選手が 48 時間答えなければ期限切れで閉じる。
func TestSupportConsultClarifyingExpires(t *testing.T) {
	h := setupConfig(t, func(c *config.Config) { c.CoachingTickSecret = "tick-secret" })
	coach, tc := consultCoach(t, h)
	_, ta := demoUser(t, h, bornYearsAgo(20))
	id := sendConsult(t, h, ta, coach, consultAnswersBody())
	if r := doJSON(t, h, "POST", "/v1/support-consults/"+id+"/ask", tc, map[string]any{"question": "週末は練習できますか"}); r.Code != 200 {
		t.Fatalf("ask %d %s", r.Code, r.Body.String())
	}
	// 48 時間たっていなければ閉じない。
	execSQLArgs(t, `UPDATE support_consults SET updated_at = now() - interval '47 hours' WHERE id = $1`, id)
	tick(t, h, "tick-secret")
	if v := decodeConsult(t, doJSON(t, h, "GET", "/v1/support-consults/"+id, ta, nil).Body.Bytes()); v.Consult.Status != "clarifying" {
		t.Fatalf("status before 48h %s", v.Consult.Status)
	}
	execSQLArgs(t, `UPDATE support_consults SET updated_at = now() - interval '48 hours 1 minute' WHERE id = $1`, id)
	if rec := tick(t, h, "tick-secret"); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"support_consults_expired":1`) {
		t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
	}
	if v := decodeConsult(t, doJSON(t, h, "GET", "/v1/support-consults/"+id, ta, nil).Body.Bytes()); v.Consult.Status != "expired" {
		t.Fatalf("status %s", v.Consult.Status)
	}
	if r := doJSON(t, h, "POST", "/v1/support-consults/"+id+"/answer", ta, map[string]any{"answer": "土日は練習できます"}); r.Code != http.StatusConflict {
		t.Fatalf("answer after expiry %d", r.Code)
	}
}
