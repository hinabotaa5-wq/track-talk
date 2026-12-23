package httpx_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// 本体 #1465：招待コードの有効期限・宛先メモ・使用通知・連続失敗の上限。

func inviteExpiresAt(t *testing.T, code string) (created, expires time.Time) {
	t.Helper()
	queryRowArgs(t, `SELECT created_at, expires_at FROM coach_invite_codes WHERE code=$1`, []any{code}, &created, &expires)
	return created, expires
}

// T1：新規発行コードに expires_at（発行＋30日、穴調査 2-6 で180日から短縮）と intended_for が入り、作成応答と一覧で見られる（T8 の API 側）。
func TestCoachInviteExpiryAndIntendedForOnCreate(t *testing.T) {
	var deleted []string
	fakeInviteCloud(t, &deleted)
	h := setup(t)
	tadmin := adminToken(t, h)
	body := inviteBody(signInvitePhoto(t, h, tadmin))
	body["intended_for"] = "  Elliot Jones（Instagram DM で12/09に送付）  "
	rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/invite-codes", tadmin, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Invite struct {
			Code        string    `json:"code"`
			IntendedFor string    `json:"intended_for"`
			CreatedAt   time.Time `json:"created_at"`
			ExpiresAt   time.Time `json:"expires_at"`
		} `json:"invite"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Invite.IntendedFor != "Elliot Jones（Instagram DM で12/09に送付）" {
		t.Fatalf("intended_for %q", out.Invite.IntendedFor)
	}
	if d := out.Invite.ExpiresAt.Sub(out.Invite.CreatedAt); d < 30*24*time.Hour-time.Minute || d > 30*24*time.Hour+time.Minute {
		t.Fatalf("response expiry %v", d)
	}
	created, expires := inviteExpiresAt(t, out.Invite.Code)
	if d := expires.Sub(created); d < 30*24*time.Hour-time.Minute || d > 30*24*time.Hour+time.Minute {
		t.Fatalf("db expiry %v", d)
	}
	list := doJSON(t, h, http.MethodGet, "/v1/admin/coaching/invite-codes", tadmin, nil)
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), `"intended_for":"Elliot Jones（Instagram DM で12/09に送付）"`) ||
		!strings.Contains(list.Body.String(), `"expires_at":"`) {
		t.Fatalf("list %d %s", list.Code, list.Body.String())
	}
	// 発行の履歴にも期限が残る（宛先メモは履歴に複製しない）。
	var after string
	queryRowArgs(t, `SELECT after_state::text FROM admin_actions WHERE target_id=$1 AND action='coach_invite.create'`, []any{maskInviteCode(out.Invite.Code)}, &after)
	if !strings.Contains(after, `"expires_at"`) || !strings.Contains(after, `"age_18_confirmed": true`) || strings.Contains(after, "Elliot") {
		t.Fatalf("create audit %s", after)
	}

	// 宛先メモは任意で、200文字を超えるとフィールドエラー。
	long := inviteBody(signInvitePhoto(t, h, tadmin))
	long["intended_for"] = strings.Repeat("あ", 201)
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/invite-codes", tadmin, long); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"intended_for"`) {
		t.Fatalf("long intended_for %d %s", rec.Code, rec.Body.String())
	}
	delete(long, "intended_for")
	if code := createInvite(t, h, tadmin, long); code == "" {
		t.Fatal("no code")
	}
}

// T2：期限切れコードでは応募が進まず、期限切れと分かる応答（410 invite_expired）になる。コーチ行は作られず、コードも消費されない。
func TestCoachInviteExpiredIsRejected(t *testing.T) {
	var deleted []string
	fakeInviteCloud(t, &deleted)
	h := setup(t)
	tadmin := adminToken(t, h)
	body := inviteBody(signInvitePhoto(t, h, tadmin))
	body["desired_standard_price_yen"] = 3000
	code := createInvite(t, h, tadmin, body)
	execSQLArgs(t, `UPDATE coach_invite_codes SET expires_at = now() - interval '1 second' WHERE code=$1`, code)

	user := uuid.New()
	tu := token(t, user)
	rec := useInvite(t, h, tu, code)
	if rec.Code != http.StatusGone || !strings.Contains(rec.Body.String(), `"invite_expired"`) || !strings.Contains(rec.Body.String(), "有効期限が切れています") {
		t.Fatalf("expired %d %s", rec.Code, rec.Body.String())
	}
	if inviteUsedAt(t, code) {
		t.Fatal("expired code consumed")
	}
	var coaches, prices, audits int
	queryRowArgs(t, `SELECT (SELECT count(*) FROM coach_profiles WHERE profile_id=$1), (SELECT count(*) FROM coach_price_applications WHERE coach_id=$1), (SELECT count(*) FROM admin_actions WHERE action='coach_invite.use' AND target_id=$2)`,
		[]any{user, code}, &coaches, &prices, &audits)
	if coaches != 0 || prices != 0 || audits != 0 {
		t.Fatalf("expired created rows coach=%d prices=%d audits=%d", coaches, prices, audits)
	}
}

// T3・T4・T5：期限内の未使用コードは従来どおり使え（希望価格の申請も作られる）、使用時に運営全員へ通知が届き、
// label・intended_for・使用者のユーザーID・日時が載る。使用の記録が admin_actions に残る。使用済みの再使用は従来どおり不可。
func TestCoachInviteUseNotifiesAdminsAndRecords(t *testing.T) {
	var deleted []string
	fakeInviteCloud(t, &deleted)
	h := setup(t)
	tadmin := adminToken(t, h)
	admin := tokenSubject(t, tadmin)
	body := inviteBody(signInvitePhoto(t, h, tadmin))
	body["desired_standard_price_yen"] = 3000
	body["intended_for"] = "Elliot 本人（メールで送付）"
	code := createInvite(t, h, tadmin, body)

	user := uuid.New()
	tu := token(t, user)
	execSQLArgs(t, `INSERT INTO profiles (id) VALUES ($1) ON CONFLICT (id) DO NOTHING`, user)
	rec := useInvite(t, h, tu, code)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"approved"`) {
		t.Fatalf("use %d %s", rec.Code, rec.Body.String())
	}
	// 価格がある場合の受付開始の回帰は既存の TestDefaultOnDutyInviteWithEffectivePrice・TestCoachInviteUseCreatesApprovedProfile で見る。
	var prices int
	queryRowArgs(t, `SELECT count(*) FROM coach_price_applications WHERE coach_id=$1`, []any{user}, &prices)
	if prices == 0 {
		t.Fatal("desired price application not recorded")
	}

	var title, msgBody string
	queryRowArgs(t, `SELECT title, body FROM notifications WHERE recipient_id=$1 AND title='招待コードが使われました'`, []any{admin}, &title, &msgBody)
	for _, want := range []string{"コード：" + code + "（Elliot Jones 向け）", "宛先：Elliot 本人（メールで送付）", "使用者：ユーザーID " + user.String(), "日時：", " JST"} {
		if !strings.Contains(msgBody, want) {
			t.Fatalf("notice body lacks %q: %s", want, msgBody)
		}
	}

	var actor uuid.UUID
	var source, after string
	queryRowArgs(t, `SELECT actor_id, source, after_state::text FROM admin_actions WHERE action='coach_invite.use' AND target_type='coach_invite' AND target_id=$1`,
		[]any{maskInviteCode(code)}, &actor, &source, &after)
	if actor != user || source != "handler" || !strings.Contains(after, `"used_by": "`+user.String()+`"`) || !strings.Contains(after, `"used_at"`) {
		t.Fatalf("use audit actor=%s source=%s after=%s", actor, source, after)
	}

	// T4：使用済みは別のアカウントでも使えない（従来どおりのフィールドエラー）。
	other := token(t, uuid.New())
	if rec := useInvite(t, h, other, code); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "この招待コードは使えません") {
		t.Fatalf("reuse %d %s", rec.Code, rec.Body.String())
	}
	var notices int
	queryRowArgs(t, `SELECT count(*) FROM notifications WHERE recipient_id=$1 AND title='招待コードが使われました'`, []any{admin}, &notices)
	if notices != 1 {
		t.Fatalf("notices %d", notices)
	}
}

func useInviteFrom(t *testing.T, h http.Handler, tok, code, remote string) *httptest.ResponseRecorder {
	t.Helper()
	ensureAdultInviteUser(t, tok)
	var buf bytes.Buffer
	_ = json.NewEncoder(&buf).Encode(map[string]any{"code": code, "coach_terms_consent": true, "coach_terms_version": "2026-12-23b", "coach_addendum_version": "coach-addendum-2026-12-23", "coach_terms_language": "en"})
	req := httptest.NewRequest(http.MethodPost, "/v1/coach/invite", &buf)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok)
	req.RemoteAddr = remote
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// T7：コード入力の連続失敗は、同じアカウント・同じ IP のそれぞれで1時間に10回まで。上限後は正しいコードでも 429。
func TestCoachInviteFailureLimit(t *testing.T) {
	var deleted []string
	fakeInviteCloud(t, &deleted)
	h := setup(t)
	tadmin := adminToken(t, h)
	code := createInvite(t, h, tadmin, inviteBody(signInvitePhoto(t, h, tadmin)))

	// 同じアカウント：IP を変えながら10回失敗すると、11回目は正しいコードでも 429 になり、コードは消費されない。
	tu := token(t, uuid.New())
	for i := range 10 {
		if rec := useInviteFrom(t, h, tu, "ZZZZZZZZ", "198.51.100."+string(rune('1'+i%9))+":1000"); rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("fail %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	rec := useInviteFrom(t, h, tu, code, "203.0.113.50:1000")
	if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), `"rate_limited"`) {
		t.Fatalf("account limit %d %s", rec.Code, rec.Body.String())
	}
	if inviteUsedAt(t, code) {
		t.Fatal("blocked request consumed code")
	}

	// 同じ IP：別々のアカウントで合わせて10回失敗すると、その IP からは別のアカウントでも 429。期限切れも失敗に数える。
	expired := createInvite(t, h, tadmin, inviteBody(signInvitePhoto(t, h, tadmin)))
	execSQLArgs(t, `UPDATE coach_invite_codes SET expires_at = now() - interval '1 second' WHERE code=$1`, expired)
	for i := range 10 {
		attempt := "ZZZZZZZZ"
		want := http.StatusUnprocessableEntity
		if i%2 == 0 {
			attempt, want = expired, http.StatusGone
		}
		if rec := useInviteFrom(t, h, token(t, uuid.New()), attempt, "192.0.2.77:1000"); rec.Code != want {
			t.Fatalf("ip fail %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	if rec := useInviteFrom(t, h, token(t, uuid.New()), code, "192.0.2.77:1000"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("ip limit %d %s", rec.Code, rec.Body.String())
	}
	// 別の IP・別のアカウントなら従来どおり使える。
	if rec := useInviteFrom(t, h, token(t, uuid.New()), code, "192.0.2.78:1000"); rec.Code != http.StatusOK {
		t.Fatalf("other ip %d %s", rec.Code, rec.Body.String())
	}
}

// T6・T9：migration 000223。適用時点で未使用のコードは適用日＋180日（過去日付にならない）、使用済みは発行日＋180日。
// down で expires_at・intended_for の列が外れ、もう一度 up できる。
func TestCoachInviteExpiryMigrationRoundTrip(t *testing.T) {
	_ = setup(t)
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	run := func(direction string) {
		t.Helper()
		source, err := os.ReadFile("../../migrations/000223_coach_invite_expiry_binding." + direction + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		exec(string(source))
	}
	columns := func() int {
		t.Helper()
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_name='coach_invite_codes' AND column_name IN ('expires_at','intended_for')`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	run("down")
	if n := columns(); n != 0 {
		t.Fatalf("after down columns %d", n)
	}
	// 変更前の形で、1年前に発行した未使用コードと使用済みコードを入れておく。
	user := uuid.New()
	exec(`INSERT INTO profiles (id) VALUES ($1)`, user)
	exec(`INSERT INTO coach_invite_codes (code, name, events, best_record, achievements, photo_public_id, created_at)
		VALUES ('OLDUNUSE', 'a', '{100m}', 'r', 'x', 'track-talk/a', now() - interval '365 days'),
		       ('OLDUSED1', 'b', '{100m}', 'r', 'x', 'track-talk/b', now() - interval '365 days')`)
	exec(`UPDATE coach_invite_codes SET used_by=$1, used_at=now() - interval '300 days' WHERE code='OLDUSED1'`, user)

	run("up")
	if n := columns(); n != 2 {
		t.Fatalf("after up columns %d", n)
	}
	var unusedLeft, usedFromCreated float64
	var intended string
	if err := tx.QueryRow(ctx, `SELECT extract(epoch FROM expires_at - now()), intended_for FROM coach_invite_codes WHERE code='OLDUNUSE'`).Scan(&unusedLeft, &intended); err != nil {
		t.Fatal(err)
	}
	if d := time.Duration(unusedLeft * float64(time.Second)); d < 180*24*time.Hour-time.Minute || d > 180*24*time.Hour+time.Minute || intended != "" {
		t.Fatalf("existing unused expiry %v intended %q", d, intended)
	}
	if err := tx.QueryRow(ctx, `SELECT extract(epoch FROM expires_at - created_at) FROM coach_invite_codes WHERE code='OLDUSED1'`).Scan(&usedFromCreated); err != nil {
		t.Fatal(err)
	}
	if d := time.Duration(usedFromCreated * float64(time.Second)); d != 180*24*time.Hour {
		t.Fatalf("existing used expiry %v", d)
	}
	// API を経ない INSERT でも期限なしにはならない（列の既定値）。
	exec(`INSERT INTO coach_invite_codes (code, name, events, best_record, achievements, photo_public_id)
		VALUES ('RAWINSRT', 'c', '{100m}', 'r', 'x', 'track-talk/c')`)
	var rawLeft float64
	if err := tx.QueryRow(ctx, `SELECT extract(epoch FROM expires_at - now()) FROM coach_invite_codes WHERE code='RAWINSRT'`).Scan(&rawLeft); err != nil || rawLeft < float64(179*24*3600) {
		t.Fatalf("raw insert expiry %v %v", rawLeft, err)
	}
	// 宛先メモは200文字まで。
	if _, err := tx.Exec(ctx, `SAVEPOINT s; UPDATE coach_invite_codes SET intended_for = repeat('x', 201) WHERE code='RAWINSRT'`); err == nil {
		t.Fatal("intended_for over 200 accepted")
	}
	exec(`ROLLBACK TO SAVEPOINT s`)
}
