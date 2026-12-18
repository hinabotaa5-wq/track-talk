package httpx_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// 記録ピルの表示モード（本体 #1191）。
// 'best_record'（既定）= 従来どおり記録を表示、'active_coach' = 記録の代わりに「現役コーチ」タグを表示。
// 公開 JSON・本人の読み戻しにキーが常に出て、書き込み経路（応募・再応募・プロフィール編集・招待コード・
// 運営の管理エンドポイント）で検証され、承認でリセットされないことを確かめる。

func storedBestRecordDisplay(t *testing.T, id uuid.UUID) string {
	t.Helper()
	var s string
	queryRowArgs(t, `SELECT best_record_display FROM coach_profiles WHERE profile_id = $1`, []any{id}, &s)
	return s
}

func applicationDisplay(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var out struct {
		Application map[string]any `json:"application"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	v, ok := out.Application["best_record_display"]
	if !ok {
		t.Fatalf("best_record_display missing in %s", rec.Body.String())
	}
	s, _ := v.(string)
	return s
}

// applyAndApproveDisplay は、モード入りの応募→写真→承認を通し、公開一覧に出るよう有効価格も付ける（本体 #1895）。
func applyAndApproveDisplay(t *testing.T, h http.Handler, tadmin string, id uuid.UUID, tok string, body map[string]any) {
	t.Helper()
	if rec := applyCoach(t, h, tok, body); rec.Code != http.StatusOK {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	withCoachPhoto(t, id)
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coach-applications/"+id.String()+"/approve", tadmin, nil); rec.Code != http.StatusOK {
		t.Fatalf("approve %d %s", rec.Code, rec.Body.String())
	}
	execSQLArgs(t, `UPDATE coach_profiles SET stripe_account_id = $2, payouts_enabled = true WHERE profile_id = $1`, id, "acct_"+id.String())
	execSQLArgs(t, `INSERT INTO coach_prices(coach_id,plan,price_yen) VALUES($1,'standard',1000) ON CONFLICT DO NOTHING`, id)
}

// §7-1／§7-2：未指定は 'best_record' でキーが常に出る。'active_coach' で応募すると承認後もそのまま公開される。
func TestBestRecordDisplayApplicationAndPublic(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	tadmin := adminToken(t, h)

	plain := uuid.New()
	applyAndApproveDisplay(t, h, tadmin, plain, token(t, plain), coachApplicationBody())
	if got := storedBestRecordDisplay(t, plain); got != "best_record" {
		t.Fatalf("default stored %q", got)
	}
	list := publicCoachesByID(t, h)
	if row := list[plain.String()]; row["best_record_display"] != "best_record" {
		t.Fatalf("list default %v", row["best_record_display"])
	}
	if one := publicCoach(t, h, plain); one["best_record_display"] != "best_record" {
		t.Fatalf("detail default %v", one["best_record_display"])
	}

	active := uuid.New()
	body := coachApplicationBody()
	body["best_record_display"] = "active_coach"
	tok := token(t, active)
	rec := applyCoach(t, h, tok, body)
	if rec.Code != http.StatusOK || applicationDisplay(t, rec) != "active_coach" {
		t.Fatalf("apply active %d %s", rec.Code, rec.Body.String())
	}
	// 補足テスト追加1：承認（reviewCoachApplication 経由）でモードがリセットされない。
	withCoachPhoto(t, active)
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coach-applications/"+active.String()+"/approve", tadmin, nil); rec.Code != http.StatusOK {
		t.Fatalf("approve %d %s", rec.Code, rec.Body.String())
	}
	execSQLArgs(t, `UPDATE coach_profiles SET stripe_account_id = $2, payouts_enabled = true WHERE profile_id = $1`, active, "acct_"+active.String())
	execSQLArgs(t, `INSERT INTO coach_prices(coach_id,plan,price_yen) VALUES($1,'standard',1000) ON CONFLICT DO NOTHING`, active)
	me := doJSON(t, h, http.MethodGet, "/v1/coach/me", tok, nil)
	if got := applicationDisplay(t, me); got != "active_coach" {
		t.Fatalf("me after approve %q", got)
	}
	list = publicCoachesByID(t, h)
	if row := list[active.String()]; row["best_record_display"] != "active_coach" {
		t.Fatalf("list active %v", row["best_record_display"])
	}
	if one := publicCoach(t, h, active); one["best_record_display"] != "active_coach" {
		t.Fatalf("detail active %v", one["best_record_display"])
	}
}

// §7-3：不正値は書き込み経路すべてで弾かれ、保存されない。null の明示・文字列でない値も同様。
func TestBestRecordDisplayInvalidValues(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	tadmin := adminToken(t, h)

	applicant := uuid.New()
	ta := token(t, applicant)
	bad := coachApplicationBody()
	bad["best_record_display"] = "record"
	rec := applyCoach(t, h, ta, bad)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"best_record_display"`) {
		t.Fatalf("apply invalid %d %s", rec.Code, rec.Body.String())
	}
	me := doJSON(t, h, http.MethodGet, "/v1/coach/me", ta, nil)
	if !strings.Contains(me.Body.String(), `"application":null`) {
		t.Fatalf("invalid application stored %s", me.Body.String())
	}
	for name, value := range map[string]any{"null": nil, "number": 3, "bool": true} {
		b := coachApplicationBody()
		b["best_record_display"] = value
		if rec := applyCoach(t, h, token(t, uuid.New()), b); rec.Code != http.StatusBadRequest {
			t.Fatalf("apply %s: %d %s", name, rec.Code, rec.Body.String())
		}
	}

	// プロフィール編集でも弾かれ、保存値は変わらない。
	id, tc := approvedReviewCoach(t, h, tadmin)
	upd := profileUpdateBody()
	upd["best_record_display"] = "everything"
	if rec := doJSON(t, h, http.MethodPut, "/v1/coach/me/profile", tc, upd); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"best_record_display"`) {
		t.Fatalf("profile invalid %d %s", rec.Code, rec.Body.String())
	}
	if got := storedBestRecordDisplay(t, id); got != "best_record" {
		t.Fatalf("profile changed by invalid %q", got)
	}
}

// 補足テスト追加3：審査待ちの再応募でモードを変更でき、省略すると既定に戻る。
func TestBestRecordDisplayReapplyUpdates(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	id := uuid.New()
	tok := token(t, id)
	body := coachApplicationBody()
	body["best_record_display"] = "active_coach"
	if rec := applyCoach(t, h, tok, body); rec.Code != http.StatusOK {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	if got := storedBestRecordDisplay(t, id); got != "active_coach" {
		t.Fatalf("stored %q", got)
	}
	rec := applyCoach(t, h, tok, coachApplicationBody())
	if rec.Code != http.StatusOK || applicationDisplay(t, rec) != "best_record" {
		t.Fatalf("reapply default %d %s", rec.Code, rec.Body.String())
	}
	if got := storedBestRecordDisplay(t, id); got != "best_record" {
		t.Fatalf("stored after reapply %q", got)
	}
}

// プロフィール編集でモードを往復でき、公開詳細にも反映される。
func TestBestRecordDisplayProfileUpdate(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	tadmin := adminToken(t, h)
	id, tc := approvedReviewCoach(t, h, tadmin)
	upd := profileUpdateBody()
	upd["best_record_display"] = "active_coach"
	rec := doJSON(t, h, http.MethodPut, "/v1/coach/me/profile", tc, upd)
	if rec.Code != http.StatusOK || applicationDisplay(t, rec) != "active_coach" {
		t.Fatalf("update %d %s", rec.Code, rec.Body.String())
	}
	if one := publicCoach(t, h, id); one["best_record_display"] != "active_coach" {
		t.Fatalf("detail after update %v", one["best_record_display"])
	}
	upd["best_record_display"] = "best_record"
	if rec := doJSON(t, h, http.MethodPut, "/v1/coach/me/profile", tc, upd); rec.Code != http.StatusOK || applicationDisplay(t, rec) != "best_record" {
		t.Fatalf("update back %d %s", rec.Code, rec.Body.String())
	}
}

// §7-4／補足テスト追加2：招待コードの束ねにモードを入れると、本人のプロフィールと読み戻しに反映される。
func TestBestRecordDisplayInviteBundle(t *testing.T) {
	var deleted []string
	fakeInviteCloud(t, &deleted)
	h := setup(t)
	tadmin := adminToken(t, h)

	badBody := inviteBody(signInvitePhoto(t, h, tadmin))
	badBody["best_record_display"] = "coach"
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/invite-codes", tadmin, badBody); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"best_record_display"`) {
		t.Fatalf("invite invalid %d %s", rec.Code, rec.Body.String())
	}

	body := inviteBody(signInvitePhoto(t, h, tadmin))
	body["best_record_display"] = "active_coach"
	rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/invite-codes", tadmin, body)
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"best_record_display":"active_coach"`) {
		t.Fatalf("invite create %d %s", rec.Code, rec.Body.String())
	}
	var created inviteCreatedView
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	clearInviteEmail(t, created.Invite.Code)
	user := uuid.New()
	tu := token(t, user)
	used := useInvite(t, h, tu, created.Invite.Code)
	if used.Code != http.StatusOK || applicationDisplay(t, used) != "active_coach" {
		t.Fatalf("use %d %s", used.Code, used.Body.String())
	}
	me := doJSON(t, h, http.MethodGet, "/v1/coach/me", tu, nil)
	if got := applicationDisplay(t, me); got != "active_coach" {
		t.Fatalf("me %q", got)
	}
	if got := storedBestRecordDisplay(t, user); got != "active_coach" {
		t.Fatalf("stored %q", got)
	}

	// 省略時は 'best_record'。
	code := createInvite(t, h, tadmin, inviteBody(signInvitePhoto(t, h, tadmin)))
	other := uuid.New()
	used = useInvite(t, h, token(t, other), code)
	if used.Code != http.StatusOK || applicationDisplay(t, used) != "best_record" {
		t.Fatalf("use default %d %s", used.Code, used.Body.String())
	}
}

// 補足テスト追加13：運営の管理エンドポイント。setCoachCountry と同じ形（400／403／401／404）。
func TestBestRecordDisplayAdminEndpoint(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	tadmin := adminToken(t, h)
	id, tc := approvedReviewCoach(t, h, tadmin)
	url := "/v1/admin/coaching/coaches/" + id.String() + "/best-record-display"

	for name, body := range map[string]map[string]any{
		"invalid": {"best_record_display": "foo"},
		"empty":   {"best_record_display": ""},
		"missing": {},
		"null":    {"best_record_display": nil},
	} {
		rec := doJSON(t, h, http.MethodPost, url, tadmin, body)
		var parsed struct {
			Error struct {
				Code   string            `json:"code"`
				Fields map[string]string `json:"fields"`
			} `json:"error"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &parsed)
		if rec.Code != http.StatusBadRequest || parsed.Error.Code != "validation_error" || parsed.Error.Fields["best_record_display"] == "" {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	if got := storedBestRecordDisplay(t, id); got != "best_record" {
		t.Fatalf("changed by invalid %q", got)
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+uuid.NewString()+"/best-record-display", tadmin, map[string]any{"best_record_display": "active_coach"}); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown coach %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, url, tc, map[string]any{"best_record_display": "active_coach"}); rec.Code != http.StatusForbidden {
		t.Fatalf("coach self %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, url, "", map[string]any{"best_record_display": "active_coach"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous %d %s", rec.Code, rec.Body.String())
	}
	rec := doJSON(t, h, http.MethodPost, url, tadmin, map[string]any{"best_record_display": "active_coach"})
	if rec.Code != http.StatusOK || applicationDisplay(t, rec) != "active_coach" {
		t.Fatalf("set %d %s", rec.Code, rec.Body.String())
	}
	if one := publicCoach(t, h, id); one["best_record_display"] != "active_coach" {
		t.Fatalf("detail after admin set %v", one["best_record_display"])
	}
	rec = doJSON(t, h, http.MethodPost, url, tadmin, map[string]any{"best_record_display": "best_record"})
	if rec.Code != http.StatusOK || applicationDisplay(t, rec) != "best_record" {
		t.Fatalf("unset %d %s", rec.Code, rec.Body.String())
	}
	// 状態は問わない：承認前の応募者にも設定できる。
	pending := uuid.New()
	if rec := applyCoach(t, h, token(t, pending), coachApplicationBody()); rec.Code != http.StatusOK {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+pending.String()+"/best-record-display", tadmin, map[string]any{"best_record_display": "active_coach"}); rec.Code != http.StatusOK {
		t.Fatalf("pending set %d %s", rec.Code, rec.Body.String())
	}
	if got := storedBestRecordDisplay(t, pending); got != "active_coach" {
		t.Fatalf("pending stored %q", got)
	}
}

// §7-5：migration 000211 の列定義（既定・NOT NULL）と CHECK を両テーブルで確かめる。
func TestBestRecordDisplayMigration(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	tadmin := adminToken(t, h)
	id, _ := approvedReviewCoach(t, h, tadmin)
	if n := scalar(t, `SELECT count(*) FROM coach_profiles WHERE best_record_display <> 'best_record'`); n != 0 {
		t.Fatalf("non-default rows after migration: %d", n)
	}
	for _, table := range []string{"coach_profiles", "coach_invite_codes"} {
		if n := scalar(t, `SELECT count(*) FROM information_schema.columns WHERE table_name = '`+table+`' AND column_name = 'best_record_display' AND is_nullable = 'NO' AND column_default LIKE '''best_record''%'`); n != 1 {
			t.Fatalf("%s column definition mismatch: %d", table, n)
		}
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, `UPDATE coach_profiles SET best_record_display = 'foo' WHERE profile_id = $1`, id); err == nil {
		t.Fatal("CHECK accepted invalid value on coach_profiles")
	}
	if _, err := pool.Exec(ctx, `INSERT INTO coach_invite_codes(code, label, name, events, best_record, best_record_display, achievements, years, sns_urls, hitokoto, photo_public_id, country_code)
		VALUES('TESTCD02', '', '検証', ARRAY['100m'], '100m 10秒00', 'foo', '実績あり', 0, ARRAY['https://example.com'], '', 'track-talk/test', 'JP')`); err == nil {
		t.Fatal("CHECK accepted invalid value on coach_invite_codes")
	}
	if got := storedBestRecordDisplay(t, id); got != "best_record" {
		t.Fatalf("stored %q", got)
	}
}
