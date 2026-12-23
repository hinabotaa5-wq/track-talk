package httpx_test

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/cloudinary"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

// fakeInviteCloud は、招待コードの写真の実在確認に答え、消された写真を記録する。
func fakeInviteCloud(t *testing.T, deleted *[]string) {
	t.Helper()
	asset := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			*deleted = append(*deleted, r.URL.Query()["public_ids[]"]...)
			w.WriteHeader(http.StatusOK)
			return
		}
		if !strings.Contains(r.URL.Path, "/resources/image/upload/track-talk/") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"resource_type":"image","format":"jpg","bytes":1024}`))
	}))
	t.Cleanup(asset.Close)
	t.Setenv("CLOUDINARY_CLOUD_NAME", "demo")
	t.Setenv("CLOUDINARY_API_KEY", "key")
	t.Setenv("CLOUDINARY_API_SECRET", "secret")
	t.Setenv("CLOUDINARY_API_BASE", asset.URL)
}

func signInvitePhoto(t *testing.T, h http.Handler, tok string) string {
	t.Helper()
	rec := doJSON(t, h, http.MethodPost, "/v1/uploads/image", tok, map[string]any{})
	var signed struct {
		PublicID string `json:"public_id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &signed)
	if rec.Code != http.StatusOK || signed.PublicID == "" {
		t.Fatalf("sign %d %s", rec.Code, rec.Body.String())
	}
	return signed.PublicID
}

func inviteBody(photo string) map[string]any {
	return map[string]any{
		"label":            "Elliot Jones 向け",
		"intended_email":   "elliot@example.com",
		"name":             "Elliot Jones",
		"events":           []string{"100m", "200m"},
		"best_record":      "100m 10.12",
		"achievements":     "World Championships relay finalist",
		"years":            6,
		"sns_urls":         []string{"https://www.instagram.com/example_elliot/"},
		"hitokoto":         "Start fast, stay relaxed.",
		"photo_public_id":  photo,
		"country_code":     "US",
		"age_18_confirmed": true,
	}
}

type inviteCreatedView struct {
	Invite struct {
		Code string `json:"code"`
	} `json:"invite"`
}

func createInvite(t *testing.T, h http.Handler, adminTok string, body map[string]any) string {
	t.Helper()
	rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/invite-codes", adminTok, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create invite %d %s", rec.Code, rec.Body.String())
	}
	var out inviteCreatedView
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if len(out.Invite.Code) != 8 {
		t.Fatalf("invite code %q", out.Invite.Code)
	}
	// 宛先メールの照合（穴調査 2-6）は coach_invite_email_test.go で確かめる。ほかのテストは
	// メールの無いテスト用トークンで使うため、宛先のない既存コードと同じ扱いにしておく。
	clearInviteEmail(t, out.Invite.Code)
	return out.Invite.Code
}

func clearInviteEmail(t *testing.T, code string) {
	t.Helper()
	execSQLArgs(t, `UPDATE coach_invite_codes SET intended_email=NULL WHERE code=$1`, code)
}

type inviteApplicationView struct {
	Name        string   `json:"name"`
	Status      string   `json:"status"`
	Events      []string `json:"events"`
	PhotoURL    string   `json:"photo_url"`
	CountryCode string   `json:"country_code"`
}

// ensureAdultInviteUser は、生年が未登録のテスト利用者を成人として扱う（本体 #2137）。
// 未成年を確かめるテストは事前に生年を入れておく（既存の生年は上書きしない）。
func ensureAdultInviteUser(t *testing.T, tok string) {
	t.Helper()
	if parts := strings.Split(tok, "."); len(parts) == 3 {
		if payload, err := base64.RawURLEncoding.DecodeString(parts[1]); err == nil {
			var claims struct {
				Sub string `json:"sub"`
			}
			if json.Unmarshal(payload, &claims) == nil && claims.Sub != "" {
				execSQLArgs(t, `INSERT INTO profiles (id, birth_year) VALUES ($1, 2000)
					ON CONFLICT (id) DO UPDATE SET birth_year = COALESCE(profiles.birth_year, 2000)`, claims.Sub)
			}
		}
	}
}

func useInvite(t *testing.T, h http.Handler, tok, code string) *httptest.ResponseRecorder {
	t.Helper()
	ensureAdultInviteUser(t, tok)
	return doJSON(t, h, http.MethodPost, "/v1/coach/invite", tok, map[string]any{
		"code":                   code,
		"coach_terms_consent":    true,
		"coach_terms_version":    "2026-12-23c",
		"coach_addendum_version": "coach-addendum-2026-12-23",
		"coach_terms_language":   "en",
	})
}

func inviteUsedAt(t *testing.T, code string) (used bool) {
	t.Helper()
	var count int
	queryRowArgs(t, `SELECT count(*) FROM coach_invite_codes WHERE code=$1 AND used_at IS NOT NULL`, []any{code}, &count)
	return count == 1
}

func approveApplicant(t *testing.T, h http.Handler, adminTok string, id uuid.UUID, tok string) {
	t.Helper()
	if rec := applyCoach(t, h, tok, coachApplicationBody()); rec.Code != http.StatusOK {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	withCoachPhoto(t, id)
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coach-applications/"+id.String()+"/approve", adminTok, nil); rec.Code != http.StatusOK {
		t.Fatalf("approve %d %s", rec.Code, rec.Body.String())
	}
}

// 受け取りの正常系：束ねの全項目が承認済みの応募になり、価格申請も作られる。
func TestCoachInviteUseCreatesApprovedProfile(t *testing.T) {
	var deleted []string
	fakeInviteCloud(t, &deleted)
	h := setup(t)
	tadmin := adminToken(t, h)
	photo := signInvitePhoto(t, h, tadmin)
	body := inviteBody(photo)
	body["desired_standard_price_yen"] = 3000
	body["desired_premium_price_yen"] = 5000
	code := createInvite(t, h, tadmin, body)

	user := uuid.New()
	tu := token(t, user)
	// デモコードと同じく、小文字とハイフン入りの入力も受け付ける。
	rec := useInvite(t, h, tu, strings.ToLower(code[:4])+"-"+code[4:])
	if rec.Code != http.StatusOK {
		t.Fatalf("use %d %s", rec.Code, rec.Body.String())
	}
	var used struct {
		Application inviteApplicationView `json:"application"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &used)
	app := used.Application
	if app.Status != "approved" || app.Name != "Elliot Jones" || app.CountryCode != "US" || !strings.Contains(app.PhotoURL, photo) || strings.Join(app.Events, ",") != "100m,200m" {
		t.Fatalf("application %+v", app)
	}
	if !inviteUsedAt(t, code) {
		t.Fatal("code not marked used")
	}
	// 海外コーチの招待では、コーチ条件と追加条項への同意が版・言語付きで記録される。
	var consentLogs int
	queryRowArgs(t, `SELECT count(*) FROM consent_logs WHERE user_id=$1 AND language='en' AND (
		(kind='coach_terms' AND version=$2) OR (kind='us_coach_addendum' AND version=$3))`,
		[]any{user, "2026-12-23c", "coach-addendum-2026-12-23"}, &consentLogs)
	if consentLogs != 2 {
		t.Fatalf("coach terms consent logs %d", consentLogs)
	}
	rec = doJSON(t, h, http.MethodGet, "/v1/coach/me", tu, nil)
	var me struct {
		Application *inviteApplicationView `json:"application"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &me)
	if me.Application == nil || me.Application.Status != "approved" || me.Application.CountryCode != "US" || !strings.Contains(me.Application.PhotoURL, photo) {
		t.Fatalf("me %+v", me.Application)
	}
	// 価格ありの束ねは、通常応募と同じ価格申請（審査待ち）を作る。
	var pendings, standardPrice int
	queryRowArgs(t, `SELECT count(*) FROM coach_price_applications WHERE coach_id=$1 AND status='pending'`, []any{user}, &pendings)
	queryRowArgs(t, `SELECT price_yen FROM coach_price_applications WHERE coach_id=$1 AND plan='standard'`, []any{user}, &standardPrice)
	if pendings != 2 || standardPrice != 3000 {
		t.Fatalf("price applications %d standard %d", pendings, standardPrice)
	}
	// 一覧には使用済みとして出る。
	rec = doJSON(t, h, http.MethodGet, "/v1/admin/coaching/invite-codes", tadmin, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), code) || !strings.Contains(rec.Body.String(), `"used_at":"`) {
		t.Fatalf("list %d %s", rec.Code, rec.Body.String())
	}
}

// 価格なしの束ねでは価格申請を作らない。使ったコードは2人目が使えない。
func TestCoachInviteUseWithoutPricesAndSingleUse(t *testing.T) {
	var deleted []string
	fakeInviteCloud(t, &deleted)
	h := setup(t)
	tadmin := adminToken(t, h)
	code := createInvite(t, h, tadmin, inviteBody(signInvitePhoto(t, h, tadmin)))

	user := uuid.New()
	tu := token(t, user)
	if rec := useInvite(t, h, tu, code); rec.Code != http.StatusOK {
		t.Fatalf("use %d %s", rec.Code, rec.Body.String())
	}
	var pendings int
	queryRowArgs(t, `SELECT count(*) FROM coach_price_applications WHERE coach_id=$1`, []any{user}, &pendings)
	if pendings != 0 {
		t.Fatalf("price applications %d", pendings)
	}
	other := token(t, uuid.New())
	if rec := useInvite(t, h, other, code); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"code"`) {
		t.Fatalf("reuse %d %s", rec.Code, rec.Body.String())
	}
}

// 存在しないコード・短いコードはフィールドエラーで、何も作られない。
func TestCoachInviteUseUnknownCode(t *testing.T) {
	h := setup(t)
	tu := token(t, uuid.New())
	if rec := useInvite(t, h, tu, "ZZZZZZZZ"); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"code"`) {
		t.Fatalf("unknown %d %s", rec.Code, rec.Body.String())
	}
	if rec := useInvite(t, h, tu, "ABC"); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("short %d %s", rec.Code, rec.Body.String())
	}
	rec := doJSON(t, h, http.MethodGet, "/v1/coach/me", tu, nil)
	if !strings.Contains(rec.Body.String(), `"application":null`) {
		t.Fatalf("me %s", rec.Body.String())
	}
}

// approved の人が入れてもコードは消費されず、今の応募がそのまま返る。
func TestCoachInviteApprovedKeepsCode(t *testing.T) {
	var deleted []string
	fakeInviteCloud(t, &deleted)
	h := setup(t)
	tadmin := adminToken(t, h)
	coach := uuid.New()
	tc := token(t, coach)
	approveApplicant(t, h, tadmin, coach, tc)
	code := createInvite(t, h, tadmin, inviteBody(signInvitePhoto(t, h, tadmin)))
	rec := useInvite(t, h, tc, code)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"name":"テストコーチ"`) {
		t.Fatalf("use by approved %d %s", rec.Code, rec.Body.String())
	}
	if inviteUsedAt(t, code) {
		t.Fatal("code consumed by approved coach")
	}
}

// suspended／ended の人は使えず、コードは消費されない。
func TestCoachInviteSuspendedAndEnded(t *testing.T) {
	var deleted []string
	fakeInviteCloud(t, &deleted)
	h := setup(t)
	tadmin := adminToken(t, h)
	for _, status := range []string{"suspended", "ended"} {
		coach := uuid.New()
		tc := token(t, coach)
		approveApplicant(t, h, tadmin, coach, tc)
		execSQLArgs(t, `UPDATE coach_profiles SET status=$2 WHERE profile_id=$1`, coach, status)
		code := createInvite(t, h, tadmin, inviteBody(signInvitePhoto(t, h, tadmin)))
		if rec := useInvite(t, h, tc, code); rec.Code != http.StatusConflict {
			t.Fatalf("%s use %d %s", status, rec.Code, rec.Body.String())
		}
		if inviteUsedAt(t, code) {
			t.Fatalf("%s code consumed", status)
		}
	}
}

// pending の自前応募は束ねで上書きされ、前の写真は消される。
func TestCoachInviteOverwritesPending(t *testing.T) {
	var deleted []string
	fakeInviteCloud(t, &deleted)
	h := setup(t)
	tadmin := adminToken(t, h)
	user := uuid.New()
	tu := token(t, user)
	if rec := applyCoach(t, h, tu, coachApplicationBody()); rec.Code != http.StatusOK {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	oldPhoto := "track-talk/" + uuid.NewString()
	execSQLArgs(t, `UPDATE coach_profiles SET photo_public_id=$2 WHERE profile_id=$1`, user, oldPhoto)
	code := createInvite(t, h, tadmin, inviteBody(signInvitePhoto(t, h, tadmin)))
	rec := useInvite(t, h, tu, code)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"approved"`) || !strings.Contains(rec.Body.String(), `"name":"Elliot Jones"`) {
		t.Fatalf("use %d %s", rec.Code, rec.Body.String())
	}
	found := false
	for _, id := range deleted {
		if id == oldPhoto {
			found = true
		}
	}
	if !found {
		t.Fatalf("old photo not deleted %v", deleted)
	}
}

// rejected／withdrawn の応募も束ねで上書きされて approved になる。
func TestCoachInviteOverwritesRejectedAndWithdrawn(t *testing.T) {
	var deleted []string
	fakeInviteCloud(t, &deleted)
	h := setup(t)
	tadmin := adminToken(t, h)

	rejected := uuid.New()
	tr := token(t, rejected)
	if rec := applyCoach(t, h, tr, coachApplicationBody()); rec.Code != http.StatusOK {
		t.Fatalf("apply %d", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coach-applications/"+rejected.String()+"/reject", tadmin, nil); rec.Code != http.StatusOK {
		t.Fatalf("reject %d %s", rec.Code, rec.Body.String())
	}
	code := createInvite(t, h, tadmin, inviteBody(signInvitePhoto(t, h, tadmin)))
	if rec := useInvite(t, h, tr, code); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"approved"`) {
		t.Fatalf("rejected use %d %s", rec.Code, rec.Body.String())
	}

	withdrawn := uuid.New()
	tw := token(t, withdrawn)
	if rec := applyCoach(t, h, tw, coachApplicationBody()); rec.Code != http.StatusOK {
		t.Fatalf("apply %d", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coach/me/withdraw", tw, map[string]any{"confirm": "コーチをやめる"}); rec.Code != http.StatusOK {
		t.Fatalf("withdraw %d %s", rec.Code, rec.Body.String())
	}
	code = createInvite(t, h, tadmin, inviteBody(signInvitePhoto(t, h, tadmin)))
	if rec := useInvite(t, h, tw, code); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"approved"`) {
		t.Fatalf("withdrawn use %d %s", rec.Code, rec.Body.String())
	}
}

// 発行の検証：写真・SNS・種目・価格・国コード・ラベル・写真の二重束ね。
func TestCoachInviteCreateValidation(t *testing.T) {
	var deleted []string
	fakeInviteCloud(t, &deleted)
	h := setup(t)
	tadmin := adminToken(t, h)
	photo := signInvitePhoto(t, h, tadmin)

	cases := []struct {
		name   string
		field  string
		mutate func(map[string]any)
	}{
		{"no photo", "photo_public_id", func(b map[string]any) { b["photo_public_id"] = "" }},
		{"no sns", "sns_urls", func(b map[string]any) { b["sns_urls"] = []string{} }},
		{"unknown event", "events", func(b map[string]any) { b["events"] = []string{"marathon"} }},
		{"price too low", "desired_standard_price_yen", func(b map[string]any) { b["desired_standard_price_yen"] = 400 }},
		{"bad country", "country_code", func(b map[string]any) { b["country_code"] = "USA" }},
		{"label too long", "label", func(b map[string]any) { b["label"] = strings.Repeat("あ", 81) }},
		// 本体 #2137：コーチ登録は国内外とも18歳以上。発行時の確認がなければ発行しない。
		{"age 18 not confirmed", "age_18_confirmed", func(b map[string]any) { b["age_18_confirmed"] = false }},
		{"age 18 confirmation missing", "age_18_confirmed", func(b map[string]any) { delete(b, "age_18_confirmed") }},
	}
	for _, tc := range cases {
		body := inviteBody(photo)
		tc.mutate(body)
		rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/invite-codes", tadmin, body)
		if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"`+tc.field+`"`) {
			t.Fatalf("%s: %d %s", tc.name, rec.Code, rec.Body.String())
		}
	}
	// 他人のアップロードの写真では発行できない。
	other := token(t, uuid.New())
	othersPhoto := signInvitePhoto(t, h, other)
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/invite-codes", tadmin, inviteBody(othersPhoto)); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"photo_public_id"`) {
		t.Fatalf("other's photo %d %s", rec.Code, rec.Body.String())
	}
	// 同じ写真を2つの未使用の束ねには使えない。
	createInvite(t, h, tadmin, inviteBody(photo))
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/invite-codes", tadmin, inviteBody(photo)); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"photo_public_id"`) {
		t.Fatalf("duplicate photo %d %s", rec.Code, rec.Body.String())
	}
}

// 発行・一覧・削除は運営だけ。削除は未使用のみで、写真も消える。使用済みは 409、無いコードは 404。
func TestCoachInviteAdminOnlyAndDelete(t *testing.T) {
	var deleted []string
	fakeInviteCloud(t, &deleted)
	h := setup(t)
	tadmin := adminToken(t, h)
	plain := token(t, uuid.New())
	photo := signInvitePhoto(t, h, tadmin)
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/invite-codes", plain, inviteBody(photo)); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin create %d", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodGet, "/v1/admin/coaching/invite-codes", plain, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin list %d", rec.Code)
	}
	code := createInvite(t, h, tadmin, inviteBody(photo))
	if rec := doJSON(t, h, http.MethodDelete, "/v1/admin/coaching/invite-codes/"+code, plain, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin delete %d", rec.Code)
	}
	rec := doJSON(t, h, http.MethodDelete, "/v1/admin/coaching/invite-codes/"+code, tadmin, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"deleted":true`) {
		t.Fatalf("delete %d %s", rec.Code, rec.Body.String())
	}
	found := false
	for _, id := range deleted {
		if id == photo {
			found = true
		}
	}
	if !found {
		t.Fatalf("photo not deleted %v", deleted)
	}
	if rec := doJSON(t, h, http.MethodDelete, "/v1/admin/coaching/invite-codes/"+code, tadmin, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("delete missing %d", rec.Code)
	}
	usedCode := createInvite(t, h, tadmin, inviteBody(signInvitePhoto(t, h, tadmin)))
	tu := token(t, uuid.New())
	if rec := useInvite(t, h, tu, usedCode); rec.Code != http.StatusOK {
		t.Fatalf("use %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodDelete, "/v1/admin/coaching/invite-codes/"+usedCode, tadmin, nil); rec.Code != http.StatusConflict {
		t.Fatalf("delete used %d %s", rec.Code, rec.Body.String())
	}
}

// 未使用の束ねの写真は、ストレージ掃除で消えない。
func TestCoachInvitePhotoSurvivesStorageCleanup(t *testing.T) {
	now := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	invitePhoto := cloudinary.NewPublicID()
	orphan := cloudinary.NewPublicID()
	var deleted []string
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			ids := r.URL.Query()["public_ids[]"]
			deleted = append(deleted, ids...)
			result := map[string]string{}
			for _, id := range ids {
				result[id] = "deleted"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"deleted": result})
			return
		}
		assets := []cloudinary.StoredAsset{}
		if strings.HasSuffix(r.URL.Path, "/image/upload") {
			for _, id := range []string{invitePhoto, orphan} {
				assets = append(assets, cloudinary.StoredAsset{PublicID: id, CreatedAt: now.Add(-8 * 24 * time.Hour)})
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"resources": assets})
	}))
	defer cloud.Close()
	h := setupConfig(t, func(c *config.Config) {
		c.StorageCleanupSecret = "storage-secret"
		c.Clock = func() time.Time { return now }
		c.CloudName = "demo"
		c.CloudAPIKey = "key"
		c.CloudAPISecret = "secret"
		c.CloudAPIBase = cloud.URL
	})
	execSQLArgs(t, `INSERT INTO coach_invite_codes(code, label, name, events, best_record, achievements, years, sns_urls, hitokoto, photo_public_id, country_code)
		VALUES('TESTCD01', '', '掃除テスト', ARRAY['100m'], '100m 10秒00', '実績あり', 0, ARRAY['https://example.com'], '', $1, 'JP')`, invitePhoto)
	if w := cleanupRequest(h, "storage-secret"); w.Code != http.StatusOK {
		t.Fatalf("cleanup %d %s", w.Code, w.Body.String())
	}
	joined := strings.Join(deleted, ",")
	if !strings.Contains(joined, orphan) {
		t.Fatalf("orphan not deleted %v", deleted)
	}
	if strings.Contains(joined, invitePhoto) {
		t.Fatalf("invite photo deleted %v", deleted)
	}
}

// 海外コーチの招待は、コーチ条件（Terms of Engagement と追加条項）への
// 同意がなければ登録できず、コードも消費されない。
func TestCoachInviteOverseasRequiresCoachTermsConsent(t *testing.T) {
	var deleted []string
	fakeInviteCloud(t, &deleted)
	h := setup(t)
	tadmin := adminToken(t, h)
	code := createInvite(t, h, tadmin, inviteBody(signInvitePhoto(t, h, tadmin)))

	user := uuid.New()
	tu := token(t, user)
	ensureAdultInviteUser(t, tu)
	rec := doJSON(t, h, http.MethodPost, "/v1/coach/invite", tu, map[string]any{"code": code})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "consent_version_changed") {
		t.Fatalf("without consent %d %s", rec.Code, rec.Body.String())
	}
	if inviteUsedAt(t, code) {
		t.Fatal("code consumed without coach terms consent")
	}
	// 同意を付ければ同じコードで登録できる。
	rec = useInvite(t, h, tu, code)
	if rec.Code != http.StatusOK {
		t.Fatalf("with consent %d %s", rec.Code, rec.Body.String())
	}
}

// 本体 #2137：コーチ登録は国内外とも18歳以上。直接申請画面に来ても、
// 未成年（の可能性がある人）は招待コードを消費せずに止まる。
func TestCoachInviteUseRequiresAdult(t *testing.T) {
	var deleted []string
	fakeInviteCloud(t, &deleted)
	h := setup(t)
	tadmin := adminToken(t, h)
	code := createInvite(t, h, tadmin, inviteBody(signInvitePhoto(t, h, tadmin)))

	for _, tc := range []struct {
		name      string
		birthYear *int
	}{
		{"minor", func() *int { y := time.Now().Year() - 15; return &y }()},
		{"birth year unknown", nil},
	} {
		id := uuid.New()
		if tc.birthYear != nil {
			execSQLArgs(t, `INSERT INTO profiles (id, birth_year) VALUES ($1, $2) ON CONFLICT (id) DO UPDATE SET birth_year = $2`, id, *tc.birthYear)
		} else {
			execSQLArgs(t, `INSERT INTO profiles (id) VALUES ($1) ON CONFLICT (id) DO NOTHING`, id)
		}
		// useInvite は生年未登録の利用者を成人として扱うため、ここでは直接叩く。
		rec := doJSON(t, h, http.MethodPost, "/v1/coach/invite", token(t, id), map[string]any{
			"code": code, "coach_terms_consent": true, "coach_terms_version": "2026-12-23c",
			"coach_addendum_version": "coach-addendum-2026-12-23", "coach_terms_language": "en",
		})
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"coach_adult_required"`) {
			t.Fatalf("%s: %d %s", tc.name, rec.Code, rec.Body.String())
		}
		if inviteUsedAt(t, code) {
			t.Fatalf("%s: code consumed", tc.name)
		}
	}

	// 成人は従来どおり使える。
	adult := uuid.New()
	if rec := useInvite(t, h, token(t, adult), code); rec.Code != http.StatusOK {
		t.Fatalf("adult use %d %s", rec.Code, rec.Body.String())
	}
}
