package httpx_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// 穴調査 2-6：招待コードは宛先メールに紐づき、ログイン用メールが一致するアカウントだけが使える。
func TestCoachInviteBoundToIntendedEmail(t *testing.T) {
	var deleted []string
	fakeInviteCloud(t, &deleted)
	h := setup(t)
	tadmin := adminToken(t, h)

	// 宛先メールは必須。形が崩れていればフィールドエラー。
	for _, bad := range []any{nil, "", "not-an-email", "a@b", "x y@example.com"} {
		body := inviteBody(signInvitePhoto(t, h, tadmin))
		if bad == nil {
			delete(body, "intended_email")
		} else {
			body["intended_email"] = bad
		}
		rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/invite-codes", tadmin, body)
		if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"intended_email"`) {
			t.Fatalf("intended_email %v: %d %s", bad, rec.Code, rec.Body.String())
		}
	}

	// 大文字・前後空白は正規化して保存し、作成応答と一覧で見られる。
	body := inviteBody(signInvitePhoto(t, h, tadmin))
	body["intended_email"] = "  Elliot@Example.COM "
	rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/invite-codes", tadmin, body)
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"intended_email":"elliot@example.com"`) {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	var out inviteCreatedView
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	code := out.Invite.Code
	if list := doJSON(t, h, http.MethodGet, "/v1/admin/coaching/invite-codes", tadmin, nil); !strings.Contains(list.Body.String(), `"intended_email":"elliot@example.com"`) {
		t.Fatalf("list %s", list.Body.String())
	}

	// 別のメール・メールなしのアカウントでは使えず、コードは消費されない。
	for _, email := range []string{"someone@example.com", ""} {
		id := uuid.New()
		execSQLArgs(t, `INSERT INTO profiles (id) VALUES ($1) ON CONFLICT (id) DO NOTHING`, id)
		rec := useInvite(t, h, tokenWithEmail(t, id, email), code)
		if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "別のメールアドレス宛て") {
			t.Fatalf("other email %q: %d %s", email, rec.Code, rec.Body.String())
		}
		if inviteUsedAt(t, code) {
			t.Fatal("code consumed by another account")
		}
		var profiles int
		queryRowArgs(t, `SELECT count(*) FROM coach_profiles WHERE profile_id=$1`, []any{id}, &profiles)
		if profiles != 0 {
			t.Fatal("coach profile created for another account")
		}
	}

	// 宛先のメール（大文字小文字は問わない）なら使える。
	owner := uuid.New()
	execSQLArgs(t, `INSERT INTO profiles (id) VALUES ($1) ON CONFLICT (id) DO NOTHING`, owner)
	if rec := useInvite(t, h, tokenWithEmail(t, owner, "ELLIOT@example.com"), code); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"approved"`) {
		t.Fatalf("owner %d %s", rec.Code, rec.Body.String())
	}

	// 履歴には使えるコードを残さない（伏せ字）。
	var raw int
	queryRowArgs(t, `SELECT count(*) FROM admin_actions WHERE (target_id=$1 OR after_state::text LIKE '%'||$1||'%') AND action LIKE 'coach_invite.%'`, []any{code}, &raw)
	if raw != 0 {
		t.Fatalf("raw code in admin_actions: %d", raw)
	}
	var masked int
	queryRowArgs(t, `SELECT count(*) FROM admin_actions WHERE target_id=$1 AND action IN ('coach_invite.create','coach_invite.use')`, []any{maskInviteCode(code)}, &masked)
	if masked != 2 {
		t.Fatalf("masked history rows %d", masked)
	}
}

// 宛先のない既存コード（2-6 より前の発行）は、従来どおり誰のアカウントでも使える。
func TestCoachInviteWithoutIntendedEmailStillWorks(t *testing.T) {
	var deleted []string
	fakeInviteCloud(t, &deleted)
	h := setup(t)
	tadmin := adminToken(t, h)
	code := createInvite(t, h, tadmin, inviteBody(signInvitePhoto(t, h, tadmin)))
	id := uuid.New()
	execSQLArgs(t, `INSERT INTO profiles (id) VALUES ($1) ON CONFLICT (id) DO NOTHING`, id)
	if rec := useInvite(t, h, tokenWithEmail(t, id, "anyone@example.com"), code); rec.Code != http.StatusOK {
		t.Fatalf("legacy code %d %s", rec.Code, rec.Body.String())
	}
}

// maskInviteCode は、本体の伏せ字（先頭2文字と末尾2文字だけ）をテストから見るための写し。
// 本体側の形は coach_invite_internal_test.go の TestMaskInviteCode で確かめる。
func maskInviteCode(code string) string {
	if len(code) <= 4 {
		return strings.Repeat("*", len(code))
	}
	return code[:2] + strings.Repeat("*", len(code)-4) + code[len(code)-2:]
}
