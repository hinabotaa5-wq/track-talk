package httpx_test

// 本体 #2385：管理画面で完結する運営者通知6種は、メールではなく管理者全員へのアプリ内通知（ベル＋プッシュ）で届ける。

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

// operatorInAppTitles は、アプリ内通知へ移した6種の見出し（従来のメール件名と同じ）。
var operatorInAppTitles = []string{
	"お問い合わせがありました",
	"通報がありました",
	"コーチから価格申請がありました",
	"コーチ応募がありました",
	"コーチがプロフィールを変更しました",
	"コーチの受け取り口座登録が完了しました",
}

type operatorBell struct {
	Title, Body, URL string
}

// operatorBellWatch は、テスト用の管理者1人のベルに届いた運営者通知を数える。
// ベル通知は同じ見出し・同じ行き先の未読へ最新化されるため、数えるたびに既読にして、
// 次の通知が新しい行として入るようにする。
type operatorBellWatch struct {
	t          *testing.T
	admin      uuid.UUID
	mailBefore int
	total      int
	lastBell   operatorBell
}

// watchOperatorBells は新しい管理者を作り、その管理者のベルを数え始める。メールの数も控える。
func watchOperatorBells(t *testing.T, h http.Handler) *operatorBellWatch {
	t.Helper()
	admin := uuid.New()
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", token(t, admin), nil); rec.Code != http.StatusOK {
		t.Fatalf("watch admin me %d", rec.Code)
	}
	setAdmin(t, admin)
	execSQLArgs(t, `UPDATE notifications SET read_at = now() WHERE recipient_id = $1 AND read_at IS NULL`, admin)
	return &operatorBellWatch{t: t, admin: admin, mailBefore: operatorMailCount()}
}

// unreadOperatorBells は、その人の未読の運営者通知（6種の見出し）を古い順に返し、既読にする。
func unreadOperatorBells(t *testing.T, recipient uuid.UUID) []operatorBell {
	t.Helper()
	ctx := context.Background()
	pool := openPool(t)
	rows, err := pool.Query(ctx, `UPDATE notifications SET read_at = now()
		WHERE recipient_id = $1 AND kind = 'message' AND read_at IS NULL AND title = ANY($2)
		  AND coaching_role IS NULL
		RETURNING title, COALESCE(body, ''), COALESCE(url, ''), created_at`, recipient, operatorInAppTitles)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	type row struct {
		b  operatorBell
		at time.Time
	}
	var out []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.b.Title, &r.b.Body, &r.b.URL, &r.at); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].at.Before(out[j].at) })
	bells := make([]operatorBell, 0, len(out))
	for _, r := range out {
		bells = append(bells, r.b)
	}
	return bells
}

// n は、これまでに届いた運営者通知の数（数えるたびに既読にして足し上げる）。
func (w *operatorBellWatch) n() int {
	w.t.Helper()
	bells := unreadOperatorBells(w.t, w.admin)
	if len(bells) > 0 {
		w.lastBell = bells[len(bells)-1]
	}
	w.total += len(bells)
	return w.total
}

// last は、最後に数えた運営者通知。
func (w *operatorBellWatch) last() operatorBell {
	w.t.Helper()
	if w.lastBell.Title == "" {
		w.t.Fatal("no operator bell")
	}
	return w.lastBell
}

// assertNoMail は、運営者宛てのメールが増えていないことを確かめる（6種はメールにしない）。
func (w *operatorBellWatch) assertNoMail() {
	w.t.Helper()
	if got := operatorMailCount() - w.mailBefore; got != 0 {
		w.t.Fatalf("operator mails = %d, want 0 (in-app only)", got)
	}
}

// withoutAdmins は、管理者を一時的に1人もいない状態にする。戻す関数を返し、テストの終わりにも戻す。
func withoutAdmins(t *testing.T) func() {
	t.Helper()
	ctx := context.Background()
	pool := openPool(t)
	var ids []uuid.UUID
	rows, err := pool.Query(ctx, `UPDATE profiles SET is_admin = false WHERE is_admin RETURNING id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	rows.Close()
	restored := false
	restore := func() {
		if restored {
			return
		}
		restored = true
		if _, err := pool.Exec(ctx, `UPDATE profiles SET is_admin = true WHERE id = ANY($1)`, ids); err != nil {
			t.Errorf("restore admins: %v", err)
		}
	}
	t.Cleanup(restore)
	return restore
}

// 6種の代表（問い合わせ）は、メールを送らず、管理者全員のベルに入り、非管理者には入らない。
// プッシュは push outbox に管理者ごとに入り、利用者向けの通知設定を全部切っていても止まらない。
func TestOperatorInAppNoticeReachesAllAdminsWithPush(t *testing.T) {
	pushServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
	}))
	defer pushServer.Close()
	priv, pub, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		t.Fatal(err)
	}
	h := setupConfig(t, func(cfg *config.Config) {
		cfg.VAPIDPublicKey = pub
		cfg.VAPIDPrivateKey = priv
		cfg.VAPIDSubject = "mailto:test@example.com"
		cfg.PushHTTP = pushServer.Client()
	})
	first := watchOperatorBells(t, h)
	second := watchOperatorBells(t, h)
	// 2人目の管理者は利用者向けの通知設定を全部切っている。運営者通知はその対象外。
	tSecond := token(t, second.admin)
	for _, c := range []string{"comment", "practice", "recruitment", "injury", "review", "coaching", "monthly", "announcement"} {
		if rec := doJSON(t, h, http.MethodPut, "/v1/me/notification-settings/"+c, tSecond, map[string]any{"in_app": false, "push": false}); rec.Code != http.StatusOK {
			t.Fatalf("mute %s %d %s", c, rec.Code, rec.Body.String())
		}
	}
	user := uuid.New()
	tu := tokenWithProfile(t, user, "非管理者", true)
	rec := doJSON(t, h, http.MethodPost, "/v1/me/inquiries", tu, map[string]string{
		"category": "bug", "subject": "件名シークレット", "body": "本文シークレット", "source": "feedback", "email": "secret-2385@example.com",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	for i, w := range []*operatorBellWatch{first, second} {
		if got := w.n(); got != 1 {
			t.Fatalf("admin %d bells = %d, want 1", i, got)
		}
		b := w.last()
		if b.Title != "お問い合わせがありました" || b.URL != "/admin" {
			t.Fatalf("admin %d bell %+v", i, b)
		}
		w.assertNoMail()
		if n := scalar(t, `SELECT count(*) FROM push_outbox WHERE profile_id = $1 AND category = 'important'
			AND title = 'お問い合わせがありました' AND url = '/admin'`, w.admin); n != 1 {
			t.Fatalf("admin %d push outbox rows = %d, want 1", i, n)
		}
	}
	if bells := unreadOperatorBells(t, user); len(bells) != 0 {
		t.Fatalf("non-admin got operator bells: %+v", bells)
	}
	if n := scalar(t, `SELECT count(*) FROM push_outbox WHERE profile_id = $1`, user); n != 0 {
		t.Fatalf("non-admin push outbox rows = %d", n)
	}
	if n := scalar(t, `SELECT count(*) FROM push_outbox WHERE body LIKE '%シークレット%' OR body LIKE '%secret-2385%'`); n != 0 {
		t.Fatalf("push body leaks inquiry content: %d", n)
	}
}

// 応募・プロフィール変更（即時送信のみ）は、管理者が1人もいなくても保存は成功し、ERROR の定数ログが残る。
// メールへのフォールバックはしない。管理者が戻れば次の出来事から届く。
func TestOperatorInAppNoticeWithoutAdminsLogsError(t *testing.T) {
	var deleted []string
	fakeInviteCloud(t, &deleted)
	h := setup(t)
	tadmin := adminToken(t, h)
	code := createInvite(t, h, tadmin, inviteBody(signInvitePhoto(t, h, tadmin)))
	before := operatorMailCount()
	logs := captureOperatorLogs(t)
	restore := withoutAdmins(t)
	user := uuid.New()
	if rec := useInvite(t, h, token(t, user), code); rec.Code != http.StatusOK {
		t.Fatalf("use invite without admins %d %s", rec.Code, rec.Body.String())
	}
	restore()
	if !strings.Contains(logs.String(), `level=ERROR msg="operator notice mail failed"`) || !strings.Contains(logs.String(), "operator notice: no admin recipients") {
		t.Fatalf("no ERROR log: %s", logs)
	}
	if got := operatorMailCount() - before; got != 0 {
		t.Fatalf("fallback mails = %d, want 0", got)
	}
	if n := scalar(t, `SELECT count(*) FROM coach_profiles WHERE profile_id = $1`, user); n != 1 {
		t.Fatalf("application not saved: %d", n)
	}
}
