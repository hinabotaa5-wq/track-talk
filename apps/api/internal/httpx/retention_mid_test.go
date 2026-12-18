package httpx_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

// 穴調査 6-5：申告者が退会しても、未解決の通報は申告者IDだけ外して残し、対応済みの通報は消す。
func TestWithdrawKeepsOpenReportsWithoutReporter(t *testing.T) {
	h := setup(t)
	reporterID, authorID := uuid.New(), uuid.New()
	reporter, author := token(t, reporterID), token(t, authorID)
	var posts []string
	for _, title := range []string{"未解決のまま", "対応済み"} {
		rec := doJSON(t, h, http.MethodPost, "/v1/posts", author, map[string]any{"title": title, "body": "通報される本文です"})
		if rec.Code != http.StatusCreated {
			t.Fatalf("post %d %s", rec.Code, rec.Body.String())
		}
		var p struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &p)
		posts = append(posts, p.ID)
		if rec := doJSON(t, h, http.MethodPost, "/v1/reports", reporter, map[string]string{
			"target_type": "post", "target_id": p.ID, "reason": "harassment", "detail": "証拠として残したい",
		}); rec.Code != http.StatusCreated {
			t.Fatalf("report %d %s", rec.Code, rec.Body.String())
		}
	}
	execSQLArgs(t, `UPDATE reports SET status='reviewed' WHERE target_id=$1`, posts[1])

	withdrawExpect(t, h, reporter, http.StatusOK)

	var open, openWithReporter, reviewed int
	queryRowArgs(t, `SELECT count(*)::int, count(reporter_id)::int FROM reports WHERE target_id=$1 AND status='open'`, []any{posts[0]}, &open, &openWithReporter)
	queryRowArgs(t, `SELECT count(*)::int FROM reports WHERE target_id=$1`, []any{posts[1]}, &reviewed)
	if open != 1 || openWithReporter != 0 {
		t.Fatalf("open report kept=%d with reporter=%d", open, openWithReporter)
	}
	if reviewed != 0 {
		t.Fatalf("reviewed report remains %d", reviewed)
	}
	// 運営の一覧に出る（申告者は空）。
	tadmin := adminToken(t, h)
	if rec := doJSON(t, h, http.MethodGet, "/v1/admin/reports", tadmin, nil); rec.Code != http.StatusOK {
		t.Fatalf("admin reports %d %s", rec.Code, rec.Body.String())
	}
}

// 穴調査 6-3：同意ログ・年齢判定の記録は、退会済みで文書同意の記録も消えた人の分だけ、5年を過ぎたら消す。
func TestStorageCleanupConsentLogsAndAgeAssessments(t *testing.T) {
	now := time.Date(2035, 11, 19, 0, 0, 0, 0, time.UTC)
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"resources": []any{}})
	}))
	defer cloud.Close()
	h := setupConfig(t, func(c *config.Config) {
		c.StorageCleanupSecret = "consent-cleanup"
		c.Clock = func() time.Time { return now }
		c.CloudName = "demo"
		c.CloudAPIKey = "key"
		c.CloudAPISecret = "secret"
		c.CloudAPIBase = cloud.URL
	})
	execSQLArgs(t, `DELETE FROM consent_logs`)
	execSQLArgs(t, `DELETE FROM age_assessments`)
	old, recent := now.AddDate(-5, 0, -1), now.AddDate(-4, 0, 0)
	gone, withDocs, active, goneRecent := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	execSQLArgs(t, `INSERT INTO profiles (id) VALUES ($1) ON CONFLICT (id) DO NOTHING`, active)
	execSQLArgs(t, `INSERT INTO document_consents(user_id,document,version,consented_at,account_deleted_at) VALUES($1,'terms','test',$2,$2)`, withDocs, now)
	type row struct {
		user    *uuid.UUID
		at      time.Time
		deleted bool
	}
	rows := []row{
		{&gone, old, true},
		{&withDocs, old, false},
		{&active, old, false},
		{&goneRecent, recent, false},
	}
	for _, r := range rows {
		execSQLArgs(t, `INSERT INTO consent_logs(user_id,kind,version,consented_at) VALUES($1,'terms','test',$2)`, *r.user, r.at)
		execSQLArgs(t, `INSERT INTO age_assessments(user_id,declared_country,threshold_age,result,method,terms_version,assessed_at) VALUES($1,'US',18,'adult','self_declared_dob','test',$2)`, *r.user, r.at)
	}
	// user_id の無い年齢判定は、判定から5年で消す。
	execSQLArgs(t, `INSERT INTO age_assessments(user_id,declared_country,threshold_age,result,method,terms_version,assessed_at) VALUES(NULL,'US',18,'adult','self_declared_dob','test',$1)`, old)
	execSQLArgs(t, `INSERT INTO age_assessments(user_id,declared_country,threshold_age,result,method,terms_version,assessed_at) VALUES(NULL,'US',18,'adult','self_declared_dob','test',$1)`, recent)

	rec := cleanupRequest(h, "consent-cleanup")
	var body struct {
		ConsentLogs    int64 `json:"consent_logs_deleted"`
		AgeAssessments int64 `json:"age_assessments_deleted"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK || body.ConsentLogs != 1 || body.AgeAssessments != 2 {
		t.Fatalf("cleanup %d %s %v", rec.Code, rec.Body.String(), err)
	}
	var left int
	queryRowArgs(t, `SELECT count(*)::int FROM consent_logs WHERE user_id=$1`, []any{gone}, &left)
	if left != 0 {
		t.Fatal("expired consent log of withdrawn user remains")
	}
	queryRowArgs(t, `SELECT count(*)::int FROM consent_logs WHERE user_id = ANY($1)`, []any{[]uuid.UUID{withDocs, active, goneRecent}}, &left)
	if left != 3 {
		t.Fatalf("kept consent logs %d", left)
	}
}

// 穴調査 12-10：000273 の CHECK 制約は 000290 で検証済みになる（テストDBは違反行が無い）。
func TestCouponTermsChecksAreValidated(t *testing.T) {
	_ = setup(t)
	var notValid int
	queryRowArgs(t, `SELECT count(*)::int FROM pg_constraint WHERE conname IN
		('coaching_coupons_amount_yen_check','coaching_coupons_terms_check','commerce_coupon_pairs_terms_check','commerce_coupons_terms_check')
		AND NOT convalidated`, nil, &notValid)
	if notValid != 0 {
		t.Fatalf("%d constraints still NOT VALID", notValid)
	}
}

// 穴調査 6-7：選手が退会したら、相談の文章は「終了から1年」を待たず、日次削除の保護条件が外れた時点で消す
// （削除期限を退会時刻に前倒しする。保護条件の判定は ListConsultationsToPurge のまま）。
func TestWithdrawBringsConsultationTextDeadlineForward(t *testing.T) {
	h := setup(t)
	athleteID, coachID := uuid.New(), uuid.New()
	athlete := token(t, athleteID)
	execSQLArgs(t, `INSERT INTO profiles (id) VALUES ($1),($2) ON CONFLICT (id) DO NOTHING`, athleteID, coachID)
	id := uuid.New()
	execSQLArgs(t, `INSERT INTO coaching_consultations (id, request_key, review_request_id, requester_id, coach_id, minor, funding, price_yen, share_percent,
			status, question, answer, answered_at, closed_at, text_retention_policy)
		VALUES ($1, gen_random_uuid(), gen_random_uuid(), $2, $3, false, 'cash', 500, 70,
			'answered', '相談の本文', '回答の本文', now(), now(), 'until_withdrawal')`, id, athleteID, coachID)
	var before time.Time
	queryRowArgs(t, `SELECT text_legacy_delete_at FROM coaching_consultations WHERE id=$1`, []any{id}, &before)
	if !before.After(time.Now().Add(300 * 24 * time.Hour)) {
		t.Fatalf("fixture deadline %v", before)
	}
	withdrawExpect(t, h, athlete, http.StatusOK)
	var policy string
	var after time.Time
	queryRowArgs(t, `SELECT text_retention_policy, text_legacy_delete_at FROM coaching_consultations WHERE id=$1`, []any{id}, &policy, &after)
	if policy != "legacy1y" || after.After(time.Now()) {
		t.Fatalf("after withdrawal policy=%s deadline=%v", policy, after)
	}
}
