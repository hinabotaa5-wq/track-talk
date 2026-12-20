package httpx_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/hinata/track-talk/apps/api/internal/config"
)

// 本体 #2101: テスト用コーチは公開一覧・詳細・特集に出ず、一般利用者の指名候補にも出ない。
// 運営（admin）の指名候補にだけ出て、口座未登録でも申込みテストができる。
// 実コーチの公開・受付は従来どおり。
func TestTestCoachHiddenFromPublicButAdminCanNominate(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripeConfig(t, func(c *config.Config) { c.CoachingCoachList = true })
	admin := adminToken(t, h)
	real, _ := onDutyCoach(t, h, admin)
	testCoach, testTok := onDutyCoach(t, h, admin)
	// 口座未登録の国内テストコーチにする（受付ONのまま）。
	execSQLArgs(t, `UPDATE coach_profiles SET stripe_account_id = NULL, payouts_enabled = false WHERE profile_id = $1`, testCoach)
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+testCoach.String()+"/test-flag", admin, map[string]any{"is_test": true}); rec.Code != http.StatusOK {
		t.Fatalf("test-flag %d %s", rec.Code, rec.Body.String())
	}
	// is_test 化で特集から外れている。
	wantFeatured(t, "test coach featured cleared", testCoach, nil, 0)

	for _, path := range []string{"/v1/coaches", "/v1/coaching/featured-coaches"} {
		body := doJSON(t, h, http.MethodGet, path, "", nil).Body.String()
		if !strings.Contains(body, real.String()) || strings.Contains(body, testCoach.String()) {
			t.Fatalf("%s real/test mismatch: %s", path, body)
		}
	}
	if rec := doJSON(t, h, http.MethodGet, "/v1/coaches/"+testCoach.String(), "", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("test coach detail %d %s", rec.Code, rec.Body.String())
	}
	_, tu := demoRequester(t, h, admin)
	if body := doJSON(t, h, http.MethodGet, "/v1/coaching/nominees?event=100m", tu, nil).Body.String(); strings.Contains(body, testCoach.String()) || !strings.Contains(body, real.String()) {
		t.Fatalf("general nominees: %s", body)
	}
	if body := doJSON(t, h, http.MethodGet, "/v1/coaching/nominees?event=100m", admin, nil).Body.String(); !strings.Contains(body, testCoach.String()) {
		t.Fatalf("admin nominees should include test coach: %s", body)
	}
	// 受付の実効表示: テストコーチは口座未登録でも accepting、実コーチで口座を外すと accepting でない。
	if body := doJSON(t, h, http.MethodGet, "/v1/coach/me", testTok, nil).Body.String(); !strings.Contains(body, `"accepting":true`) || !strings.Contains(body, `"is_test":true`) {
		t.Fatalf("test coach me: %s", body)
	}
	realTok := token(t, real)
	execSQLArgs(t, `UPDATE coach_profiles SET stripe_account_id = NULL, payouts_enabled = false WHERE profile_id = $1`, real)
	if body := doJSON(t, h, http.MethodGet, "/v1/coach/me", realTok, nil).Body.String(); !strings.Contains(body, `"on_duty":true`) || !strings.Contains(body, `"accepting":false`) {
		t.Fatalf("real coach me on_duty/accepting mismatch: %s", body)
	}
	// 管理画面の一覧にも on_duty・is_test・accepting が乗り、表示が実態と一致する。
	var adminList struct {
		Applications []struct {
			ProfileID string `json:"profile_id"`
			OnDuty    bool   `json:"on_duty"`
			IsTest    bool   `json:"is_test"`
			Accepting bool   `json:"accepting"`
		} `json:"applications"`
	}
	rec := doJSON(t, h, http.MethodGet, "/v1/admin/coach-applications?status=approved&per_page=100", admin, nil)
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &adminList) != nil {
		t.Fatalf("admin list %d %s", rec.Code, rec.Body.String())
	}
	byID := map[string]struct{ OnDuty, IsTest, Accepting bool }{}
	for _, a := range adminList.Applications {
		byID[a.ProfileID] = struct{ OnDuty, IsTest, Accepting bool }{a.OnDuty, a.IsTest, a.Accepting}
	}
	if got := byID[testCoach.String()]; !got.OnDuty || !got.IsTest || !got.Accepting {
		t.Fatalf("admin list test coach: %+v", got)
	}
	if got := byID[real.String()]; !got.OnDuty || got.IsTest || got.Accepting {
		t.Fatalf("admin list real coach without payout: %+v", got)
	}
	// テストコーチは特集にできない。
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+testCoach.String()+"/featured", admin, map[string]any{"is_featured": true, "featured_order": 11}); rec.Code != http.StatusBadRequest {
		t.Fatalf("feature test coach %d %s", rec.Code, rec.Body.String())
	}
}

// 本体 #2101: 特集の並び順は空欄で末尾に入り、11番目のような明示番号もそのまま保存できる。
// テスト用コーチは承認時に特集へ自動投入されない。
func TestFeaturedBlankOrderAppendsAndExplicit11Saves(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	admin := adminToken(t, h)
	a, _ := approvedReviewCoach(t, h, admin)
	setFeaturedForTest(t, a, 10)
	b, _ := approvedReviewCoach(t, h, admin)
	unsetFeaturedForTest(t, b)
	// 空欄（featured_order なし）で末尾（11）に入る。
	rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+b.String()+"/featured", admin, map[string]any{"is_featured": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("blank order %d %s", rec.Code, rec.Body.String())
	}
	wantFeatured(t, "blank appends", b, rec, 11)
	// 既に特集で空欄のまま保存し直しても今の順番のまま成功する。
	rec = doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+b.String()+"/featured", admin, map[string]any{"is_featured": true, "featured_order": nil})
	if rec.Code != http.StatusOK {
		t.Fatalf("blank resave %d %s", rec.Code, rec.Body.String())
	}
	wantFeatured(t, "blank resave keeps", b, rec, 11)
	// 明示した11も保存できる。
	c, _ := approvedReviewCoach(t, h, admin)
	unsetFeaturedForTest(t, c)
	rec = doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+c.String()+"/featured", admin, map[string]any{"is_featured": true, "featured_order": 11})
	if rec.Code != http.StatusOK {
		t.Fatalf("explicit 11 %d %s", rec.Code, rec.Body.String())
	}
	wantFeatured(t, "explicit 11", c, rec, 11)

	// 承認前に is_test を付けたコーチは、承認しても特集に入らない。
	id, _ := pendingCoachWithPhoto(t, h)
	execSQLArgs(t, `UPDATE coach_profiles SET is_test = true WHERE profile_id = $1`, id)
	rec = approveCoachApplication(t, h, admin, id)
	if rec.Code != http.StatusOK {
		t.Fatalf("approve test coach %d %s", rec.Code, rec.Body.String())
	}
	wantFeatured(t, "test coach not auto featured", id, rec, 0)
}
