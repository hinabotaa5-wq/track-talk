package httpx_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/jackc/pgx/v5/pgxpool"
)

// コーチのログインのメール確認コード（本体 #1505）。T 番号は Issue のテスト項目。

func coachEmailOn(c *config.Config) { c.CoachEmail2FARequired = true }

// sessionToken は、session_id・email・aal を入れたトークンを作る。session か email が空なら、そのクレームを入れない。
func sessionToken(t *testing.T, id uuid.UUID, aal, session, email string) string {
	t.Helper()
	secret := os.Getenv("SUPABASE_JWT_SECRET")
	if secret == "" {
		secret = "test-jwt-secret-for-ci-only"
	}
	claims := jwt.MapClaims{
		"sub": id.String(),
		"aud": "authenticated",
		"exp": time.Now().Add(time.Hour).Unix(),
		"iat": time.Now().Unix(),
		"aal": aal,
	}
	if session != "" {
		claims["session_id"] = session
	}
	if email != "" {
		claims["email"] = email
	}
	s, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func coachEmailPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

type emailCoach struct {
	id    uuid.UUID
	email string
}

// tok は、このコーチの、そのセッションの aal1 のトークン。
func (c emailCoach) tok(t *testing.T, session string) string {
	return sessionToken(t, c.id, "aal1", session, c.email)
}

// newEmailCoach は、応募して承認まで済んだコーチを作る。応募は別のセッションで行い、確かめるセッションの覚えに混ざらないようにする。
// status が approved 以外なら、承認のあとで状態を書き換える（pending は承認しない）。
func newEmailCoach(t *testing.T, h http.Handler, status string) emailCoach {
	t.Helper()
	c := emailCoach{id: uuid.New(), email: "coach-" + uuid.NewString()[:8] + "@example.com"}
	if rec := applyCoach(t, h, sessionToken(t, c.id, "aal1", "apply-"+uuid.NewString(), c.email), coachApplicationBody()); rec.Code != http.StatusOK {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	if status == "pending" {
		return c
	}
	withCoachPhoto(t, c.id)
	admin := uuid.New()
	ta := token(t, admin)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", ta, nil); rec.Code != http.StatusOK {
		t.Fatalf("admin me %d %s", rec.Code, rec.Body.String())
	}
	setAdmin(t, admin)
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coach-applications/"+c.id.String()+"/approve", ta, nil); rec.Code != http.StatusOK {
		t.Fatalf("approve %d %s", rec.Code, rec.Body.String())
	}
	if status != "approved" {
		execSQLArgs(t, `UPDATE coach_profiles SET status = $2 WHERE profile_id = $1`, c.id, status)
	}
	return c
}

var sixDigits = regexp.MustCompile(`\b([0-9]{6})\b`)

// lastCodeMail は、そのアドレスに最後に届いたメール。
func lastCodeMail(t *testing.T, to string) sentMail {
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

func codeFromMail(t *testing.T, m sentMail) string {
	t.Helper()
	match := sixDigits.FindStringSubmatch(m.Text)
	if match == nil {
		t.Fatalf("no code in %q", m.Text)
	}
	return match[1]
}

// issueCode は、コードを発行して、届いたコードを返す。
func issueCode(t *testing.T, h http.Handler, c emailCoach, session string) string {
	t.Helper()
	rec := doJSON(t, h, http.MethodPost, "/v1/me/coach-email-code", c.tok(t, session), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("issue %d %s", rec.Code, rec.Body.String())
	}
	code := codeFromMail(t, lastCodeMail(t, c.email))
	if strings.Contains(rec.Body.String(), code) {
		t.Fatalf("code returned in response: %s", rec.Body.String())
	}
	return code
}

func verifyCode(t *testing.T, h http.Handler, tok, code string) *httptest.ResponseRecorder {
	t.Helper()
	return doJSON(t, h, http.MethodPost, "/v1/me/coach-email-code/verify", tok, map[string]any{"code": code})
}

// allowResend は、そのコーチの発行を古い時刻にずらし、再送の間隔・1時間の上限に当たらないようにする。
func allowResend(t *testing.T, c emailCoach) {
	t.Helper()
	execSQLArgs(t, `UPDATE coach_email_login_codes SET created_at = created_at - interval '2 hours' WHERE user_id = $1`, c.id)
}

func errorCode(rec *httptest.ResponseRecorder) string {
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return body.Error.Code
}

func meCoachEmailRequired(t *testing.T, h http.Handler, tok string) bool {
	t.Helper()
	rec := doJSON(t, h, http.MethodGet, "/v1/me", tok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("me %d %s", rec.Code, rec.Body.String())
	}
	var me struct {
		Required *bool `json:"coach_email_verification_required"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &me)
	if me.Required == nil {
		t.Fatalf("no coach_email_verification_required in %s", rec.Body.String())
	}
	return *me.Required
}

// meCoachEmailTarget は、/v1/me の coach_email_login_code（確認の有無によらず、確認コードが要るコーチか）。
func meCoachEmailTarget(t *testing.T, h http.Handler, tok string) bool {
	t.Helper()
	rec := doJSON(t, h, http.MethodGet, "/v1/me", tok, nil)
	var me struct {
		Target *bool `json:"coach_email_login_code"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &me)
	if rec.Code != http.StatusOK || me.Target == nil {
		t.Fatalf("me %d %s", rec.Code, rec.Body.String())
	}
	return *me.Target
}

func codeRows(t *testing.T, pool *pgxpool.Pool, user uuid.UUID) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM coach_email_login_codes WHERE user_id = $1`, user).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// T1・T2・T3・T4・T21：発行→照合→通常利用。未確認ではコーチ系も選手としての操作も止まり、公開 GET は未ログイン扱い。
func TestCoachEmailCodeIssueVerifyAndGate(t *testing.T) {
	h := setupConfig(t, coachEmailOn)
	pool := coachEmailPool(t)
	c := newEmailCoach(t, h, "approved")
	session := "s-" + uuid.NewString()
	tok := c.tok(t, session)

	// T3：未確認のセッションでは、ログインが要る API を止める。
	for _, call := range []struct{ method, path string }{
		{http.MethodGet, "/v1/coach/me/plans"},
		{http.MethodGet, "/v1/coach/me"},
		{http.MethodPatch, "/v1/coach/me"},
		{http.MethodGet, "/v1/me/coaching/requests"},
		{http.MethodGet, "/v1/coaching/estimate"},
		{http.MethodGet, "/v1/coaching/contracts/" + uuid.NewString()},
		{http.MethodPost, "/v1/posts"},
		{http.MethodPatch, "/v1/me/locale"},
		{http.MethodGet, "/v1/me/posts"},
	} {
		rec := doJSON(t, h, call.method, call.path, tok, map[string]any{})
		if rec.Code != http.StatusForbidden || errorCode(rec) != "coach_email_verification_required" {
			t.Fatalf("%s %s unverified %d %s", call.method, call.path, rec.Code, rec.Body.String())
		}
	}
	// 公開 GET は、未ログインとして読める。
	if rec := doJSON(t, h, http.MethodGet, "/v1/posts", tok, nil); rec.Code != http.StatusOK {
		t.Fatalf("public %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodGet, "/v1/coaches/"+c.id.String(), tok, nil); rec.Code == http.StatusForbidden {
		t.Fatalf("public coach detail %d %s", rec.Code, rec.Body.String())
	}

	// T4：免除のパスは呼べ、/v1/me は確認が要ると返す。
	if !meCoachEmailRequired(t, h, tok) {
		t.Fatal("me should ask for the code")
	}

	// T1：発行。応答にコードは入らず、表に未確認の行が1つでき、登録メールに日本語の固定文面で届く。
	before := len(testOutbox)
	rec := doJSON(t, h, http.MethodPost, "/v1/me/coach-email-code", tok, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"expires_in_seconds":600`) || !strings.Contains(rec.Body.String(), `"resend_after_seconds":60`) {
		t.Fatalf("issue %d %s", rec.Code, rec.Body.String())
	}
	if len(testOutbox) <= before {
		t.Fatal("no mail sent")
	}
	m := lastCodeMail(t, c.email)
	code := codeFromMail(t, m)
	if strings.Contains(rec.Body.String(), code) {
		t.Fatalf("code in response %s", rec.Body.String())
	}
	if m.Subject != "【TrackTalk】ログイン確認コード" {
		t.Fatalf("subject %q", m.Subject)
	}
	wantText := "TrackTalk のログイン確認コードは " + code + " です。\nこのコードは10分間だけ使えます。\n心当たりがない場合は、このメールを無視してください。コードを他人に教えないでください。\n"
	if m.Text != wantText || strings.Contains(m.Text, "http") {
		t.Fatalf("text %q", m.Text)
	}
	var open int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM coach_email_login_codes WHERE user_id=$1 AND session_id=$2 AND verified_at IS NULL AND superseded_at IS NULL`, c.id, session).Scan(&open); err != nil || open != 1 {
		t.Fatalf("open rows %d %v", open, err)
	}

	// T21：表に平文は無く、ダイジェストはコード＋user_id＋session_id から作った値。
	var digest []byte
	var rowText string
	if err := pool.QueryRow(context.Background(), `SELECT code_digest, row_to_json(e)::text FROM coach_email_login_codes e WHERE user_id=$1`, c.id).Scan(&digest, &rowText); err != nil {
		t.Fatal(err)
	}
	want := sha256.Sum256([]byte(code + c.id.String() + session))
	if !bytes.Equal(digest, want[:]) {
		t.Fatal("digest mismatch")
	}
	if strings.Contains(rowText, code) {
		t.Fatalf("plain code stored: %s", rowText)
	}

	// T2：照合が通れば、すぐにコーチ系 API が使える。
	if rec := verifyCode(t, h, tok, code); rec.Code != http.StatusNoContent {
		t.Fatalf("verify %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodGet, "/v1/coach/me/plans", tok, nil); rec.Code != http.StatusOK {
		t.Fatalf("after verify %d %s", rec.Code, rec.Body.String())
	}
	if meCoachEmailRequired(t, h, tok) {
		t.Fatal("me after verify")
	}
	if !meCoachEmailTarget(t, h, tok) {
		t.Fatal("verified coach is still a target")
	}
	// 確認済みのセッションで発行を呼ぶと、送らずに already_verified。
	sent := len(testOutbox)
	if rec := doJSON(t, h, http.MethodPost, "/v1/me/coach-email-code", tok, nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "already_verified") {
		t.Fatalf("already %d %s", rec.Code, rec.Body.String())
	}
	if len(testOutbox) != sent {
		t.Fatal("mail sent for verified session")
	}
	// T10：同じコードは2度使えない。
	if rec := verifyCode(t, h, tok, code); rec.Code != http.StatusUnprocessableEntity || errorCode(rec) != "invalid_code" {
		t.Fatalf("replay %d %s", rec.Code, rec.Body.String())
	}
	// T12：トークンを更新しても session_id が同じなら、確認済みのまま。
	time.Sleep(1100 * time.Millisecond)
	if rec := doJSON(t, h, http.MethodGet, "/v1/coach/me/plans", c.tok(t, session), nil); rec.Code != http.StatusOK {
		t.Fatalf("refreshed token %d %s", rec.Code, rec.Body.String())
	}
}

// T12：確認済みは別のサーバー（覚えの無いインスタンス）でも DB から引き継がれる。
func TestCoachEmailCodeVerifiedSurvivesAcrossInstances(t *testing.T) {
	// setupConfig は表を空にするので、2つめのサーバーも先に作っておく。
	h := setupConfig(t, coachEmailOn)
	other := setupConfig(t, coachEmailOn)
	c := newEmailCoach(t, h, "approved")
	session := "s-" + uuid.NewString()
	code := issueCode(t, h, c, session)
	if rec := verifyCode(t, h, c.tok(t, session), code); rec.Code != http.StatusNoContent {
		t.Fatalf("verify %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, other, http.MethodGet, "/v1/coach/me/plans", c.tok(t, session), nil); rec.Code != http.StatusOK {
		t.Fatalf("other instance %d %s", rec.Code, rec.Body.String())
	}
}

// T5：違うコードは 422 で試行が増え、5回目で無効になる。そのあとは正しいコードでも通らない。
func TestCoachEmailCodeAttemptLimit(t *testing.T) {
	h := setupConfig(t, coachEmailOn)
	pool := coachEmailPool(t)
	c := newEmailCoach(t, h, "approved")
	session := "s-" + uuid.NewString()
	tok := c.tok(t, session)
	code := issueCode(t, h, c, session)
	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}
	for i := 1; i <= 5; i++ {
		rec := verifyCode(t, h, tok, wrong)
		if rec.Code != http.StatusUnprocessableEntity || errorCode(rec) != "invalid_code" || strings.Contains(rec.Body.String(), "attempt") {
			t.Fatalf("wrong %d: %d %s", i, rec.Code, rec.Body.String())
		}
		var attempts int
		var superseded bool
		if err := pool.QueryRow(context.Background(), `SELECT attempts, superseded_at IS NOT NULL FROM coach_email_login_codes WHERE user_id=$1`, c.id).Scan(&attempts, &superseded); err != nil {
			t.Fatal(err)
		}
		if attempts != i || superseded != (i == 5) {
			t.Fatalf("after %d attempts=%d superseded=%v", i, attempts, superseded)
		}
	}
	if rec := verifyCode(t, h, tok, code); rec.Code != http.StatusUnprocessableEntity || errorCode(rec) != "invalid_code" {
		t.Fatalf("right code after limit %d %s", rec.Code, rec.Body.String())
	}
	// 取り直せば通る。
	allowResend(t, c)
	code = issueCode(t, h, c, session)
	if rec := verifyCode(t, h, tok, code); rec.Code != http.StatusNoContent {
		t.Fatalf("new code %d %s", rec.Code, rec.Body.String())
	}
}

// T6・T7・T22・409：期限切れは 422。再送で古いコードは無効。全角・空白・ハイフンは整えて照合。未発行は 409。
func TestCoachEmailCodeExpiryResendAndNormalize(t *testing.T) {
	h := setupConfig(t, coachEmailOn)
	c := newEmailCoach(t, h, "approved")
	session := "s-" + uuid.NewString()
	tok := c.tok(t, session)

	if rec := verifyCode(t, h, tok, "123456"); rec.Code != http.StatusConflict || errorCode(rec) != "code_not_requested" {
		t.Fatalf("not requested %d %s", rec.Code, rec.Body.String())
	}

	// T6：発行から10分を過ぎたコード。
	code := issueCode(t, h, c, session)
	execSQLArgs(t, `UPDATE coach_email_login_codes SET expires_at = now() - interval '1 second' WHERE user_id = $1`, c.id)
	if rec := verifyCode(t, h, tok, code); rec.Code != http.StatusUnprocessableEntity || errorCode(rec) != "invalid_code" {
		t.Fatalf("expired %d %s", rec.Code, rec.Body.String())
	}

	// T7：再送すると古いコードは通らず、新しいコードだけが通る。
	allowResend(t, c)
	old := issueCode(t, h, c, session)
	allowResend(t, c)
	code = issueCode(t, h, c, session)
	if old != code {
		if rec := verifyCode(t, h, tok, old); rec.Code != http.StatusUnprocessableEntity || errorCode(rec) != "invalid_code" {
			t.Fatalf("old code %d %s", rec.Code, rec.Body.String())
		}
	}
	// T22：全角数字・空白・ハイフン。
	fullwidth := ""
	for i, d := range code {
		if i == 3 {
			fullwidth += " - "
		}
		fullwidth += string(d - '0' + '０')
	}
	if rec := verifyCode(t, h, tok, " "+fullwidth+" "); rec.Code != http.StatusNoContent {
		t.Fatalf("normalized %q %d %s", fullwidth, rec.Code, rec.Body.String())
	}
}

// T8・T9：60秒以内の再送は 429 で行を作らない。1時間に5回まで。
func TestCoachEmailCodeSendLimits(t *testing.T) {
	h := setupConfig(t, coachEmailOn)
	pool := coachEmailPool(t)
	c := newEmailCoach(t, h, "approved")
	session := "s-" + uuid.NewString()
	tok := c.tok(t, session)
	issueCode(t, h, c, session)
	// 別のセッションからでも、人ごとに数える。
	for _, s := range []string{session, "other-" + uuid.NewString()} {
		rec := doJSON(t, h, http.MethodPost, "/v1/me/coach-email-code", c.tok(t, s), nil)
		if rec.Code != http.StatusTooManyRequests || errorCode(rec) != "code_resend_too_soon" {
			t.Fatalf("too soon %d %s", rec.Code, rec.Body.String())
		}
	}
	if n := codeRows(t, pool, c.id); n != 1 {
		t.Fatalf("rows after too soon %d", n)
	}
	// 60秒たてば送れる。
	execSQLArgs(t, `UPDATE coach_email_login_codes SET created_at = created_at - interval '61 seconds' WHERE user_id = $1`, c.id)
	issueCode(t, h, c, session)
	// T9：直近1時間に5回。
	for codeRows(t, pool, c.id) < 5 {
		execSQLArgs(t, `UPDATE coach_email_login_codes SET created_at = created_at - interval '61 seconds' WHERE user_id = $1`, c.id)
		issueCode(t, h, c, session)
	}
	execSQLArgs(t, `UPDATE coach_email_login_codes SET created_at = created_at - interval '61 seconds' WHERE user_id = $1`, c.id)
	rec := doJSON(t, h, http.MethodPost, "/v1/me/coach-email-code", tok, nil)
	if rec.Code != http.StatusTooManyRequests || errorCode(rec) != "code_send_limit" {
		t.Fatalf("limit %d %s", rec.Code, rec.Body.String())
	}
	if n := codeRows(t, pool, c.id); n != 5 {
		t.Fatalf("rows after limit %d", n)
	}
}

// T11：確認はセッションごと。別のセッションで発行したコードは、元のセッションでは通らない。
func TestCoachEmailCodePerSession(t *testing.T) {
	h := setupConfig(t, coachEmailOn)
	c := newEmailCoach(t, h, "approved")
	a, b := "a-"+uuid.NewString(), "b-"+uuid.NewString()
	codeB := issueCode(t, h, c, b)
	if rec := verifyCode(t, h, c.tok(t, a), codeB); rec.Code != http.StatusConflict {
		t.Fatalf("other session code %d %s", rec.Code, rec.Body.String())
	}
	if rec := verifyCode(t, h, c.tok(t, b), codeB); rec.Code != http.StatusNoContent {
		t.Fatalf("own session %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodGet, "/v1/coach/me/plans", c.tok(t, a), nil); rec.Code != http.StatusForbidden || errorCode(rec) != "coach_email_verification_required" {
		t.Fatalf("session a still unverified %d %s", rec.Code, rec.Body.String())
	}
	allowResend(t, c)
	codeA := issueCode(t, h, c, a)
	if codeA != codeB {
		if rec := verifyCode(t, h, c.tok(t, a), codeB); rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("b code in a %d %s", rec.Code, rec.Body.String())
		}
	}
}

// T13・T14・T15：対象外（選手・応募中・停止中・却下・管理者）と、フラグを立てていないときは、従来どおり。
func TestCoachEmailCodeNotForOthers(t *testing.T) {
	h := setupConfig(t, coachEmailOn)
	player := emailCoach{id: uuid.New(), email: "player@example.com"}
	others := []emailCoach{player}
	for _, status := range []string{"pending", "suspended", "rejected"} {
		others = append(others, newEmailCoach(t, h, status))
	}
	for i, u := range others {
		tok := u.tok(t, "s-"+uuid.NewString())
		if meCoachEmailRequired(t, h, tok) || meCoachEmailTarget(t, h, tok) {
			t.Fatalf("%d: me asks", i)
		}
		if rec := doJSON(t, h, http.MethodGet, "/v1/me/posts", tok, nil); rec.Code != http.StatusOK {
			t.Fatalf("%d: api %d %s", i, rec.Code, rec.Body.String())
		}
		for _, path := range []string{"/v1/me/coach-email-code", "/v1/me/coach-email-code/verify"} {
			if rec := doJSON(t, h, http.MethodPost, path, tok, map[string]any{"code": "123456"}); rec.Code != http.StatusForbidden || errorCode(rec) != "forbidden" {
				t.Fatalf("%d %s: %d %s", i, path, rec.Code, rec.Body.String())
			}
		}
	}

	// T14：コーチでも管理者なら対象外（管理者は従来の TOTP の判定だけ）。
	adminCoach := newEmailCoach(t, h, "approved")
	setAdmin(t, adminCoach.id)
	tok := adminCoach.tok(t, "s-"+uuid.NewString())
	if meCoachEmailRequired(t, h, tok) {
		t.Fatal("admin coach asked")
	}
	if rec := doJSON(t, h, http.MethodGet, "/v1/admin/stats", tok, nil); rec.Code != http.StatusOK {
		t.Fatalf("admin stats %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/me/coach-email-code", tok, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("admin issue %d %s", rec.Code, rec.Body.String())
	}

	// T15：フラグを立てていなければ、承認済みのコーチにも求めない。発行・照合は 403 で、メールも行も作らない。
	off := setup(t)
	pool := coachEmailPool(t)
	c := newEmailCoach(t, off, "approved")
	tok = c.tok(t, "s-"+uuid.NewString())
	if meCoachEmailRequired(t, off, tok) || meCoachEmailTarget(t, off, tok) {
		t.Fatal("off asks")
	}
	if rec := doJSON(t, off, http.MethodGet, "/v1/coach/me/plans", tok, nil); rec.Code != http.StatusOK {
		t.Fatalf("off coach %d %s", rec.Code, rec.Body.String())
	}
	sent := len(testOutbox)
	for _, path := range []string{"/v1/me/coach-email-code", "/v1/me/coach-email-code/verify"} {
		if rec := doJSON(t, off, http.MethodPost, path, tok, map[string]any{"code": "123456"}); rec.Code != http.StatusForbidden || errorCode(rec) != "forbidden" {
			t.Fatalf("off %s %d %s", path, rec.Code, rec.Body.String())
		}
	}
	if len(testOutbox) != sent || codeRows(t, pool, c.id) != 0 {
		t.Fatal("off created code")
	}
}

// T16：TOTP を設定済みのコーチは、aal1 では先に TOTP(mfa_required)、aal2 でも確認コードの前は止まり、両方で使える。
func TestCoachEmailCodeWithTOTP(t *testing.T) {
	// TOTP の設定の有無を覚えていないサーバーで確かめる（setupConfig は表を空にするので、先に作っておく）。
	setupH := setupConfig(t, coachEmailOn)
	h := setupConfig(t, coachEmailOn)
	pool := coachEmailPool(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `
		CREATE SCHEMA IF NOT EXISTS auth;
		CREATE TABLE IF NOT EXISTS auth.mfa_factors (id uuid PRIMARY KEY, user_id uuid NOT NULL, status text NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	c := newEmailCoach(t, setupH, "approved")
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM auth.mfa_factors WHERE user_id = $1`, c.id)
	})
	if _, err := pool.Exec(ctx, `INSERT INTO auth.mfa_factors (id, user_id, status) VALUES ($1, $2, 'verified')`, uuid.New(), c.id); err != nil {
		t.Fatal(err)
	}
	session := "s-" + uuid.NewString()
	aal1 := sessionToken(t, c.id, "aal1", session, c.email)
	aal2 := sessionToken(t, c.id, "aal2", session, c.email)
	for _, path := range []string{"/v1/me", "/v1/coach/me/plans"} {
		if rec := doJSON(t, h, http.MethodGet, path, aal1, nil); rec.Code != http.StatusForbidden || errorCode(rec) != "mfa_required" {
			t.Fatalf("aal1 %s %d %s", path, rec.Code, rec.Body.String())
		}
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/me/coach-email-code", aal1, nil); rec.Code != http.StatusForbidden || errorCode(rec) != "mfa_required" {
		t.Fatalf("aal1 issue %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodGet, "/v1/coach/me/plans", aal2, nil); rec.Code != http.StatusForbidden || errorCode(rec) != "coach_email_verification_required" {
		t.Fatalf("aal2 unverified %d %s", rec.Code, rec.Body.String())
	}
	if !meCoachEmailRequired(t, h, aal2) {
		t.Fatal("aal2 me should ask for the code")
	}
	rec := doJSON(t, h, http.MethodPost, "/v1/me/coach-email-code", aal2, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("aal2 issue %d %s", rec.Code, rec.Body.String())
	}
	if rec := verifyCode(t, h, aal2, codeFromMail(t, lastCodeMail(t, c.email))); rec.Code != http.StatusNoContent {
		t.Fatalf("verify %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodGet, "/v1/coach/me/plans", aal2, nil); rec.Code != http.StatusOK {
		t.Fatalf("both %d %s", rec.Code, rec.Body.String())
	}
	// メールの確認を済ませても、TOTP の確認は省けない。
	if rec := doJSON(t, h, http.MethodGet, "/v1/coach/me/plans", aal1, nil); rec.Code != http.StatusForbidden || errorCode(rec) != "mfa_required" {
		t.Fatalf("aal1 after email %d %s", rec.Code, rec.Body.String())
	}
}

// T17：メールを送れない設定では 503 で行を残さない。送信に失敗したら 503 で、その行は無効（照合できない）。
func TestCoachEmailCodeMailFailures(t *testing.T) {
	unconfigured := setupConfig(t, func(c *config.Config) {
		coachEmailOn(c)
		c.ResendAPIKey, c.MailFrom = "", ""
	})
	pool := coachEmailPool(t)
	c := newEmailCoach(t, unconfigured, "approved")
	session := "s-" + uuid.NewString()
	if rec := doJSON(t, unconfigured, http.MethodPost, "/v1/me/coach-email-code", c.tok(t, session), nil); rec.Code != http.StatusServiceUnavailable || errorCode(rec) != "unavailable" {
		t.Fatalf("unconfigured %d %s", rec.Code, rec.Body.String())
	}
	if n := codeRows(t, pool, c.id); n != 0 {
		t.Fatalf("rows %d", n)
	}

	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"message":"down"}`, http.StatusServiceUnavailable)
	}))
	t.Cleanup(failing.Close)
	broken := setupConfig(t, func(cfg *config.Config) {
		coachEmailOn(cfg)
		cfg.MailAPIBase = failing.URL
	})
	working := setupConfig(t, coachEmailOn)
	c = newEmailCoach(t, broken, "approved")
	if rec := doJSON(t, broken, http.MethodPost, "/v1/me/coach-email-code", c.tok(t, session), nil); rec.Code != http.StatusServiceUnavailable || errorCode(rec) != "unavailable" {
		t.Fatalf("send failure %d %s", rec.Code, rec.Body.String())
	}
	var superseded, sendFailed bool
	if err := pool.QueryRow(context.Background(), `SELECT superseded_at IS NOT NULL, send_failed_at IS NOT NULL FROM coach_email_login_codes WHERE user_id = $1`, c.id).Scan(&superseded, &sendFailed); err != nil || !superseded || !sendFailed {
		t.Fatalf("row not marked send-failed %v %v %v", superseded, sendFailed, err)
	}
	// 届かなかったコードでは照合できない（受け取り直してもらう）。
	if rec := verifyCode(t, broken, c.tok(t, session), "123456"); rec.Code != http.StatusConflict || errorCode(rec) != "code_not_requested" {
		t.Fatalf("verify after failure %d %s", rec.Code, rec.Body.String())
	}
	// メールが直れば、60秒待たずに同じセッションで再発行できる（#1827）。
	issueCode(t, working, c, session)
}

// failingMailHandler は、メール送信が必ず失敗するハンドラを返す。
func failingMailHandler(t *testing.T) http.Handler {
	t.Helper()
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"message":"down"}`, http.StatusServiceUnavailable)
	}))
	t.Cleanup(failing.Close)
	return setupConfig(t, func(cfg *config.Config) {
		coachEmailOn(cfg)
		cfg.MailAPIBase = failing.URL
	})
}

// issueExpect は発行を試み、応答コードとエラーコードを確かめる。
func issueExpect(t *testing.T, h http.Handler, c emailCoach, session string, wantStatus int, wantCode string) {
	t.Helper()
	rec := doJSON(t, h, http.MethodPost, "/v1/me/coach-email-code", c.tok(t, session), nil)
	if rec.Code != wantStatus || errorCode(rec) != wantCode {
		t.Fatalf("issue %d %s, want %d %s", rec.Code, rec.Body.String(), wantStatus, wantCode)
	}
}

// #1827：送信失敗は成功枠（1時間5回）を消費しない。失敗4回のあとでも成功5回まで発行でき、6回目は上限。
func TestCoachEmailCodeSendFailuresDoNotConsumeLimit(t *testing.T) {
	broken := failingMailHandler(t)
	working := setupConfig(t, coachEmailOn)
	pool := coachEmailPool(t)
	c := newEmailCoach(t, broken, "approved")
	session := "s-" + uuid.NewString()
	for i := 0; i < 4; i++ {
		issueExpect(t, broken, c, session, http.StatusServiceUnavailable, "unavailable")
	}
	for i := 0; i < 5; i++ {
		if i > 0 {
			execSQLArgs(t, `UPDATE coach_email_login_codes SET created_at = created_at - interval '61 seconds' WHERE user_id = $1`, c.id)
		}
		issueCode(t, working, c, session)
	}
	execSQLArgs(t, `UPDATE coach_email_login_codes SET created_at = created_at - interval '61 seconds' WHERE user_id = $1`, c.id)
	issueExpect(t, working, c, session, http.StatusTooManyRequests, "code_send_limit")
	if n := codeRows(t, pool, c.id); n != 9 {
		t.Fatalf("rows %d, want 9", n)
	}
}

// #1827：失敗込みの試行は1時間20回まで。20回目までは試行でき（60秒制限にも当たらない）、21回目は成功枠が残っていても止まり、行は増えない。
func TestCoachEmailCodeAttemptLimitIncludesFailures(t *testing.T) {
	broken := failingMailHandler(t)
	working := setupConfig(t, coachEmailOn)
	pool := coachEmailPool(t)
	c := newEmailCoach(t, broken, "approved")
	session := "s-" + uuid.NewString()
	for i := 0; i < 20; i++ {
		issueExpect(t, broken, c, session, http.StatusServiceUnavailable, "unavailable")
	}
	issueExpect(t, broken, c, session, http.StatusTooManyRequests, "code_send_limit")
	issueExpect(t, working, c, session, http.StatusTooManyRequests, "code_send_limit")
	if n := codeRows(t, pool, c.id); n != 20 {
		t.Fatalf("rows %d, want 20", n)
	}
}

// #1827：成功と失敗が混在しても失敗込み20回で止まる（成功4回＋失敗16回＝20回。成功枠は残っている）。
func TestCoachEmailCodeAttemptLimitMixed(t *testing.T) {
	broken := failingMailHandler(t)
	working := setupConfig(t, coachEmailOn)
	pool := coachEmailPool(t)
	c := newEmailCoach(t, broken, "approved")
	session := "s-" + uuid.NewString()
	for i := 0; i < 16; i++ {
		issueExpect(t, broken, c, session, http.StatusServiceUnavailable, "unavailable")
	}
	for i := 0; i < 4; i++ {
		if i > 0 {
			execSQLArgs(t, `UPDATE coach_email_login_codes SET created_at = created_at - interval '61 seconds' WHERE user_id = $1`, c.id)
		}
		issueCode(t, working, c, session)
	}
	execSQLArgs(t, `UPDATE coach_email_login_codes SET created_at = created_at - interval '61 seconds' WHERE user_id = $1`, c.id)
	issueExpect(t, working, c, session, http.StatusTooManyRequests, "code_send_limit")
	if n := codeRows(t, pool, c.id); n != 20 {
		t.Fatalf("rows %d, want 20", n)
	}
}

// #1827：成功5回に達したあとは、失敗を挟んでも成功枠は回復しない（失敗は枠を消費も回復もしない）。
func TestCoachEmailCodeFailureDoesNotRestoreLimit(t *testing.T) {
	broken := failingMailHandler(t)
	working := setupConfig(t, coachEmailOn)
	c := newEmailCoach(t, broken, "approved")
	session := "s-" + uuid.NewString()
	for i := 0; i < 4; i++ {
		if i > 0 {
			execSQLArgs(t, `UPDATE coach_email_login_codes SET created_at = created_at - interval '61 seconds' WHERE user_id = $1`, c.id)
		}
		issueCode(t, working, c, session)
	}
	execSQLArgs(t, `UPDATE coach_email_login_codes SET created_at = created_at - interval '61 seconds' WHERE user_id = $1`, c.id)
	issueExpect(t, broken, c, session, http.StatusServiceUnavailable, "unavailable")
	issueCode(t, working, c, session) // 成功5回目。失敗の直後なので待たずに発行できる。
	execSQLArgs(t, `UPDATE coach_email_login_codes SET created_at = created_at - interval '61 seconds' WHERE user_id = $1`, c.id)
	issueExpect(t, working, c, session, http.StatusTooManyRequests, "code_send_limit")
}

// T18・T20：トークンにメールが無ければ発行は 503。session_id が無ければ止めたまま、発行も 503。
func TestCoachEmailCodeMissingClaims(t *testing.T) {
	h := setupConfig(t, coachEmailOn)
	c := newEmailCoach(t, h, "approved")
	noEmail := sessionToken(t, c.id, "aal1", "s-"+uuid.NewString(), "")
	if rec := doJSON(t, h, http.MethodPost, "/v1/me/coach-email-code", noEmail, nil); rec.Code != http.StatusServiceUnavailable || errorCode(rec) != "unavailable" {
		t.Fatalf("no email %d %s", rec.Code, rec.Body.String())
	}
	noSession := sessionToken(t, c.id, "aal1", "", c.email)
	if rec := doJSON(t, h, http.MethodGet, "/v1/coach/me/plans", noSession, nil); rec.Code != http.StatusForbidden || errorCode(rec) != "coach_email_verification_required" {
		t.Fatalf("no session gate %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/me/coach-email-code", noSession, nil); rec.Code != http.StatusServiceUnavailable || errorCode(rec) != "unavailable" {
		t.Fatalf("no session issue %d %s", rec.Code, rec.Body.String())
	}
}

// T19：海外コーチには英語の文面で送る。判定は登録国で、日本語ブラウザでも英語になる（本体 #2097）。
func TestCoachEmailCodeEnglishMail(t *testing.T) {
	h := setupConfig(t, coachEmailOn)
	c := newEmailCoach(t, h, "approved")
	execSQLArgs(t, `UPDATE profiles SET locale = 'ja' WHERE id = $1`, c.id)
	execSQLArgs(t, `UPDATE coach_profiles SET country_code = 'GB' WHERE profile_id = $1`, c.id)
	code := issueCode(t, h, c, "s-"+uuid.NewString())
	m := lastCodeMail(t, c.email)
	want := "Your TrackTalk sign-in code is " + code + ".\nThis code expires in 10 minutes.\nIf you did not request this code, you can ignore this email. Do not share the code with anyone.\n"
	if m.Subject != "[TrackTalk] Your sign-in code" || m.Text != want {
		t.Fatalf("english %q %q", m.Subject, m.Text)
	}
}

// T24：migration 000224 の up で表と索引ができ、down で消え、もう一度 up できる。
func TestCoachEmailLoginCodesMigrationRoundTrip(t *testing.T) {
	_ = setup(t)
	ctx := context.Background()
	pool := coachEmailPool(t)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	run := func(direction string) {
		t.Helper()
		source, err := os.ReadFile("../../migrations/000224_coach_email_login_codes." + direction + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, string(source)); err != nil {
			t.Fatalf("%s: %v", direction, err)
		}
	}
	columns := func() string {
		t.Helper()
		var cols string
		if err := tx.QueryRow(ctx, `SELECT coalesce(string_agg(column_name || ':' || data_type || ':' || is_nullable, ',' ORDER BY ordinal_position), '')
			FROM information_schema.columns WHERE table_schema = 'public' AND table_name = 'coach_email_login_codes'`).Scan(&cols); err != nil {
			t.Fatal(err)
		}
		return cols
	}
	want := "id:uuid:NO,user_id:uuid:NO,session_id:text:NO,code_digest:bytea:NO,attempts:integer:NO,expires_at:timestamp with time zone:NO," +
		"verified_at:timestamp with time zone:YES,superseded_at:timestamp with time zone:YES,created_at:timestamp with time zone:NO"
	// 開始時は migration 000260 適用済みで、末尾に send_failed_at が増えている（#1827）。
	wantStart := want + ",send_failed_at:timestamp with time zone:YES"
	if got := columns(); got != wantStart {
		t.Fatalf("columns %s", got)
	}
	// 000260 自体の down/up で列が増減する。
	run260 := func(direction string) {
		t.Helper()
		source, err := os.ReadFile("../../migrations/000260_coach_email_code_send_failed_at." + direction + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, string(source)); err != nil {
			t.Fatalf("000260 %s: %v", direction, err)
		}
	}
	run260("down")
	if got := columns(); got != want {
		t.Fatalf("after 000260 down %s", got)
	}
	run260("up")
	if got := columns(); got != wantStart {
		t.Fatalf("after 000260 up %s", got)
	}
	var index string
	if err := tx.QueryRow(ctx, `SELECT indexdef FROM pg_indexes WHERE indexname = 'coach_email_login_codes_user_session_idx'`).Scan(&index); err != nil ||
		!strings.Contains(index, "(user_id, session_id, created_at DESC)") {
		t.Fatalf("index %q %v", index, err)
	}
	var fks int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM pg_constraint WHERE conrelid = 'coach_email_login_codes'::regclass AND contype = 'f'`).Scan(&fks); err != nil || fks != 0 {
		t.Fatalf("fks %d %v", fks, err)
	}
	run("down")
	if got := columns(); got != "" {
		t.Fatalf("after down %s", got)
	}
	run("up")
	if got := columns(); got != want {
		t.Fatalf("after up %s", got)
	}
}
