package httpx_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

// Wise 本人確認の印の失効（本体 #1161、migration 000206）。
// 失効は DB トリガーだけで行い、次の3つでだけ消える：
//   T1 実効の公表名（coach_profiles.name）が変わったとき
//   T2 rejected／withdrawn から pending へ戻る再応募のとき
//   T3 coach_profiles.name が空のコーチが profiles.nickname を変えたとき
// それ以外（名前以外の項目、同名の再送、承認・停止・再開、nickname_public・locale）では消えない。

func wiseVerifiedAt(t *testing.T, coach uuid.UUID) *time.Time {
	t.Helper()
	var at *time.Time
	queryRowArgs(t, `SELECT wise_identity_verified_at FROM coach_profiles WHERE profile_id = $1`, []any{coach}, &at)
	return at
}

// markWise は、印の時刻を過去の固定値で置き、「変わっていない」ことを時刻の一致で確かめられるようにする。
func markWise(t *testing.T, coach uuid.UUID) time.Time {
	t.Helper()
	at := time.Now().Add(-time.Hour).UTC().Truncate(time.Microsecond)
	execSQLArgs(t, `UPDATE coach_profiles SET wise_identity_verified_at = $2 WHERE profile_id = $1`, coach, at)
	return at
}

func requireWiseKept(t *testing.T, coach uuid.UUID, want time.Time, label string) {
	t.Helper()
	got := wiseVerifiedAt(t, coach)
	if got == nil || !got.Equal(want) {
		t.Fatalf("%s: wise_identity_verified_at = %v, want kept %v", label, got, want)
	}
}

func requireWiseCleared(t *testing.T, coach uuid.UUID, label string) {
	t.Helper()
	if got := wiseVerifiedAt(t, coach); got != nil {
		t.Fatalf("%s: wise_identity_verified_at = %v, want NULL", label, got)
	}
}

func coachStatus(t *testing.T, coach uuid.UUID) string {
	t.Helper()
	var status string
	queryRowArgs(t, `SELECT status FROM coach_profiles WHERE profile_id = $1`, []any{coach}, &status)
	return status
}

// #3・#4・#9・#10：本人のプロフィール更新（PUT /coach/me/profile）。
func TestWiseIdentityExpiresOnCoachNameChange(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setupConfig(t, func(c *config.Config) { c.CoachingCoachList = true })
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	setCoachIdentityState(t, coach, false, false, false)
	at := markWise(t, coach)
	if got := identityVerifierOf(t, h, coach); got != "wise" {
		t.Fatalf("before: %v", got)
	}

	// #4 非発火：同じ名前を送る・名前を送らない・名前以外だけ変える、のいずれでも残る。
	body := profileUpdateBody()
	body["name"] = "テストコーチ"
	if rec := doJSON(t, h, http.MethodPut, "/v1/coach/me/profile", tc, body); rec.Code != http.StatusOK {
		t.Fatalf("same name %d %s", rec.Code, rec.Body.String())
	}
	requireWiseKept(t, coach, at, "same name")
	delete(body, "name")
	body["hitokoto"] = "名前は変えずにひとことだけ変える"
	body["best_record"] = "100m 10秒90（2026年）"
	body["achievements"] = "日本選手権 100m 出場"
	body["sns_urls"] = []string{"https://example-club.jp/coach"}
	body["events"] = []string{"100m", "200m"}
	if rec := doJSON(t, h, http.MethodPut, "/v1/coach/me/profile", tc, body); rec.Code != http.StatusOK {
		t.Fatalf("other fields %d %s", rec.Code, rec.Body.String())
	}
	requireWiseKept(t, coach, at, "name omitted, other fields changed")
	if got := identityVerifierOf(t, h, coach); got != "wise" {
		t.Fatalf("after non-name update: %v", got)
	}

	// #3 T1：名前を変えると、レスポンス・DB・公開面のすべてで消える。
	body["name"] = "改名コーチ"
	rec := doJSON(t, h, http.MethodPut, "/v1/coach/me/profile", tc, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("rename %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Application map[string]any `json:"application"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if v, ok := resp.Application["wise_identity_verified_at"]; !ok || v != nil {
		t.Fatalf("response after rename: %v", resp.Application)
	}
	requireWiseCleared(t, coach, "rename")
	if got := identityVerifierOf(t, h, coach); got != nil {
		t.Fatalf("public after rename: %v", got)
	}
	if status := coachStatus(t, coach); status != "approved" {
		t.Fatalf("status changed: %s", status)
	}

	// #9 再確認：運営が付け直すと新しい時刻が入り、"wise" に戻る。
	before := time.Now().Add(-time.Minute)
	url := "/v1/admin/coaching/coaches/" + coach.String() + "/wise-identity"
	if rec := doJSON(t, h, http.MethodPost, url, admin, map[string]any{"verified": true}); rec.Code != http.StatusOK {
		t.Fatalf("reverify %d %s", rec.Code, rec.Body.String())
	}
	if got := wiseVerifiedAt(t, coach); got == nil || got.Before(before) {
		t.Fatalf("reverified at %v", got)
	}
	if got := identityVerifierOf(t, h, coach); got != "wise" {
		t.Fatalf("public after reverify: %v", got)
	}

	// #10 Stripe 優先の非回帰：Stripe の条件を満たすコーチは、名前変更で Wise の印が消えても "stripe" のまま。
	setCoachIdentityState(t, coach, true, true, false)
	markWise(t, coach)
	if got := identityVerifierOf(t, h, coach); got != "stripe" {
		t.Fatalf("stripe before rename: %v", got)
	}
	body["name"] = "再改名コーチ"
	if rec := doJSON(t, h, http.MethodPut, "/v1/coach/me/profile", tc, body); rec.Code != http.StatusOK {
		t.Fatalf("rename with stripe %d %s", rec.Code, rec.Body.String())
	}
	requireWiseCleared(t, coach, "rename with stripe")
	if got := identityVerifierOf(t, h, coach); got != "stripe" {
		t.Fatalf("stripe after rename: %v", got)
	}
}

// #5・#6：名前が空のコーチは表示名が nickname に倒れるので、nickname の変更で消える。名前があるコーチは消えない。
func TestWiseIdentityExpiresOnNicknameFallback(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setupConfig(t, func(c *config.Config) { c.CoachingCoachList = true })
	admin := adminToken(t, h)
	patchMe := func(tok string, body map[string]any) {
		t.Helper()
		if rec := doJSON(t, h, http.MethodPatch, "/v1/me", tok, body); rec.Code != http.StatusOK {
			t.Fatalf("patch me %d %s", rec.Code, rec.Body.String())
		}
	}

	// #6 非発火：名前のあるコーチ。
	named, tnamed := onDutyCoach(t, h, admin)
	setCoachIdentityState(t, named, false, false, false)
	execSQLArgs(t, `UPDATE profiles SET event = '100m', events = ARRAY['100m'], birth_year = 1990 WHERE id = $1`, named)
	namedAt := markWise(t, named)
	patchMe(tnamed, map[string]any{"nickname": "なまえあり1", "nickname_public": true})
	patchMe(tnamed, map[string]any{"nickname": "なまえあり2", "nickname_public": true})
	requireWiseKept(t, named, namedAt, "named coach nickname change")
	if got := identityVerifierOf(t, h, named); got != "wise" {
		t.Fatalf("named coach public: %v", got)
	}

	// 名前が空のコーチ（名前を空にしてから印を付ける。空にする更新そのものは T1 で消えるため順序を守る）。
	blank, tblank := onDutyCoach(t, h, admin)
	setCoachIdentityState(t, blank, false, false, false)
	execSQLArgs(t, `UPDATE profiles SET event = '100m', events = ARRAY['100m'], birth_year = 1990 WHERE id = $1`, blank)
	patchMe(tblank, map[string]any{"nickname": "からなまえ", "nickname_public": true})
	execSQLArgs(t, `UPDATE coach_profiles SET name = '' WHERE profile_id = $1`, blank)
	at := markWise(t, blank)
	var updatedAt time.Time
	queryRowArgs(t, `SELECT updated_at FROM coach_profiles WHERE profile_id = $1`, []any{blank}, &updatedAt)

	// #6 非発火：nickname が同じまま nickname_public・locale だけを変えても残る。
	// 本体 #1205 で API は nickname_public を常に false で保存するため、API 経由では列の値が変わらない。
	// トリガーが列 nickname_public の変化で発火しないことは、DB を直接更新して確かめる。
	patchMe(tblank, map[string]any{"nickname": "からなまえ", "nickname_public": false})
	patchMe(tblank, map[string]any{"nickname": "からなまえ", "nickname_public": true, "locale": "en"})
	execSQLArgs(t, `UPDATE profiles SET nickname_public = true WHERE id = $1`, blank)
	execSQLArgs(t, `UPDATE profiles SET nickname_public = false WHERE id = $1`, blank)
	requireWiseKept(t, blank, at, "nickname_public / locale only")
	if got := identityVerifierOf(t, h, blank); got != "wise" {
		t.Fatalf("blank coach public before: %v", got)
	}

	// #5 T3：nickname を変えると消え、公開面は null。coach_profiles.updated_at は変えない。
	patchMe(tblank, map[string]any{"nickname": "あたらしいなまえ", "nickname_public": true})
	requireWiseCleared(t, blank, "nickname change with blank name")
	if got := identityVerifierOf(t, h, blank); got != nil {
		t.Fatalf("blank coach public after: %v", got)
	}
	var updatedAfter time.Time
	queryRowArgs(t, `SELECT updated_at FROM coach_profiles WHERE profile_id = $1`, []any{blank}, &updatedAfter)
	if !updatedAfter.Equal(updatedAt) {
		t.Fatalf("coach updated_at changed %v -> %v", updatedAt, updatedAfter)
	}
	// 他のコーチの印には触れない。
	requireWiseKept(t, named, namedAt, "other coach")
}

// #7・#8：再応募（POST /coach/applications）。
func TestWiseIdentityExpiresOnReapplication(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setupConfig(t, func(c *config.Config) { c.CoachingCoachList = true })
	admin := adminToken(t, h)

	// #7 withdrawn → pending：やめた時点では残り、再応募で消える（同じ名前でも）。
	coach, tc := onDutyCoach(t, h, admin)
	at := markWise(t, coach)
	if rec := doJSON(t, h, http.MethodPost, coachWithdrawPath, tc, withdrawCoachBody()); rec.Code != http.StatusOK {
		t.Fatalf("withdraw %d %s", rec.Code, rec.Body.String())
	}
	if status := coachStatus(t, coach); status != "withdrawn" {
		t.Fatalf("status %s", status)
	}
	requireWiseKept(t, coach, at, "withdraw")
	if rec := applyCoach(t, h, tc, coachApplicationBody()); rec.Code != http.StatusOK {
		t.Fatalf("reapply %d %s", rec.Code, rec.Body.String())
	}
	if status := coachStatus(t, coach); status != "pending" {
		t.Fatalf("status after reapply %s", status)
	}
	requireWiseCleared(t, coach, "withdrawn reapply with same name")

	// #8 rejected → pending でも消える。
	rejected := uuid.New()
	tr := token(t, rejected)
	if rec := applyCoach(t, h, tr, coachApplicationBody()); rec.Code != http.StatusOK {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	at = markWise(t, rejected)
	// #8 pending のままの書き直し：同名なら残る。
	if rec := applyCoach(t, h, tr, coachApplicationBody()); rec.Code != http.StatusOK {
		t.Fatalf("pending rewrite %d %s", rec.Code, rec.Body.String())
	}
	requireWiseKept(t, rejected, at, "pending rewrite with same name")
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coach-applications/"+rejected.String()+"/reject", admin, nil); rec.Code != http.StatusOK {
		t.Fatalf("reject %d %s", rec.Code, rec.Body.String())
	}
	requireWiseKept(t, rejected, at, "reject")
	if rec := applyCoach(t, h, tr, coachApplicationBody()); rec.Code != http.StatusOK {
		t.Fatalf("reapply after reject %d %s", rec.Code, rec.Body.String())
	}
	requireWiseCleared(t, rejected, "rejected reapply")

	// #8 pending のままの書き直しで名前を変えると T1 で消える。
	at = markWise(t, rejected)
	renamed := coachApplicationBody()
	renamed["name"] = "書き直しコーチ"
	if rec := applyCoach(t, h, tr, renamed); rec.Code != http.StatusOK {
		t.Fatalf("pending rename %d %s", rec.Code, rec.Body.String())
	}
	requireWiseCleared(t, rejected, "pending rewrite with new name")

	// #7 再応募で名前欄が空（既存名を保持）でも消える。HTTP は空の名前を 422 にするため、
	// SubmitCoachApplication と同じ INSERT … ON CONFLICT DO UPDATE を直接流して確かめる（ON CONFLICT でも UPDATE トリガーが動くことの実証）。
	execSQLArgs(t, `UPDATE coach_profiles SET status = 'withdrawn', reviewed_at = now() WHERE profile_id = $1`, rejected)
	markWise(t, rejected)
	execSQLArgs(t, `INSERT INTO coach_profiles (profile_id, tier, events, best_record, achievements, years, sns_urls, hitokoto, name)
		SELECT profile_id, tier, events, best_record, achievements, years, sns_urls, hitokoto, '' FROM coach_profiles WHERE profile_id = $1
		ON CONFLICT (profile_id) DO UPDATE
		SET name = COALESCE(NULLIF(EXCLUDED.name, ''), coach_profiles.name), status = 'pending', applied_at = now(), reviewed_at = NULL, updated_at = now()
		WHERE coach_profiles.status IN ('pending', 'rejected', 'withdrawn')`, rejected)
	var name string
	queryRowArgs(t, `SELECT name FROM coach_profiles WHERE profile_id = $1`, []any{rejected}, &name)
	if name != "書き直しコーチ" || coachStatus(t, rejected) != "pending" {
		t.Fatalf("blank-name reapply: name=%q status=%s", name, coachStatus(t, rejected))
	}
	requireWiseCleared(t, rejected, "reapply with blank name")
}

// #11：承認・停止・再開では消えず、承認で付きもしない。
func TestWiseIdentityKeptAcrossStatusTransitions(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setupConfig(t, func(c *config.Config) { c.CoachingCoachList = true })
	admin := adminToken(t, h)

	// 承認では付かない。
	applicant := uuid.New()
	ta := token(t, applicant)
	applyApproveCoach(t, h, applicant, ta)
	if got := wiseVerifiedAt(t, applicant); got != nil {
		t.Fatalf("approval set wise %v", got)
	}

	// 審査待ちで付けた印は、承認で消えない。
	pending := uuid.New()
	tp := token(t, pending)
	if rec := applyCoach(t, h, tp, coachApplicationBody()); rec.Code != http.StatusOK {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	withCoachPhoto(t, pending)
	at := markWise(t, pending)
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coach-applications/"+pending.String()+"/approve", admin, nil); rec.Code != http.StatusOK {
		t.Fatalf("approve %d %s", rec.Code, rec.Body.String())
	}
	requireWiseKept(t, pending, at, "approve")

	// 停止→再開でも残る。
	coach, _ := onDutyCoach(t, h, admin)
	setCoachIdentityState(t, coach, false, false, false)
	at = markWise(t, coach)
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+coach.String()+"/suspend", admin, nil); rec.Code != http.StatusOK {
		t.Fatalf("suspend %d %s", rec.Code, rec.Body.String())
	}
	requireWiseKept(t, coach, at, "suspend")
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+coach.String()+"/resume", admin, nil); rec.Code != http.StatusOK {
		t.Fatalf("resume %d %s", rec.Code, rec.Body.String())
	}
	requireWiseKept(t, coach, at, "resume")
	if coachStatus(t, coach) != "approved" {
		t.Fatalf("status after resume %s", coachStatus(t, coach))
	}
}

// #12：HTTP を経由しない直接の SQL 更新でも消える（アプリ側の処理ではなく DB トリガーであることの実証）。
func TestWiseIdentityExpiryIsDatabaseTrigger(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setupConfig(t, func(c *config.Config) { c.CoachingCoachList = true })
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)

	markWise(t, coach)
	execSQLArgs(t, `UPDATE coach_profiles SET name = '直接改名' WHERE profile_id = $1`, coach)
	requireWiseCleared(t, coach, "direct name update")

	// 名前以外の列（hitokoto）と、同じ値への name の更新では消えない。
	at := markWise(t, coach)
	execSQLArgs(t, `UPDATE coach_profiles SET hitokoto = 'ひとこと', name = name WHERE profile_id = $1`, coach)
	requireWiseKept(t, coach, at, "direct same-name update")

	// 名前が空なら、nickname の直接更新で消える。名前が入っていれば消えない。
	execSQLArgs(t, `UPDATE profiles SET nickname = 'ちょくせつ1' WHERE id = $1`, coach)
	requireWiseKept(t, coach, at, "direct nickname update with name")
	execSQLArgs(t, `UPDATE coach_profiles SET name = '' WHERE profile_id = $1`, coach)
	markWise(t, coach)
	execSQLArgs(t, `UPDATE profiles SET nickname = 'ちょくせつ2' WHERE id = $1`, coach)
	requireWiseCleared(t, coach, "direct nickname update with blank name")

	// 直接の status 更新でも、withdrawn → pending で消え、pending → approved では消えない。
	at = markWise(t, coach)
	execSQLArgs(t, `UPDATE coach_profiles SET status = 'withdrawn', on_duty = false WHERE profile_id = $1`, coach)
	requireWiseKept(t, coach, at, "direct approved -> withdrawn")
	execSQLArgs(t, `UPDATE coach_profiles SET status = 'pending' WHERE profile_id = $1`, coach)
	requireWiseCleared(t, coach, "direct withdrawn -> pending")
	at = markWise(t, coach)
	execSQLArgs(t, `UPDATE coach_profiles SET status = 'approved', reviewed_at = now() WHERE profile_id = $1`, coach)
	requireWiseKept(t, coach, at, "direct pending -> approved")
}
