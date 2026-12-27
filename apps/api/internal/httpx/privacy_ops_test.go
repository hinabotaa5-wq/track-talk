package httpx_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

func privacyTokenWithEmail(t *testing.T, id uuid.UUID, email string) string {
	t.Helper()
	declareTestJPResidence(t, id)
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub": id.String(), "aud": "authenticated",
		"exp": time.Now().Add(time.Hour).Unix(), "email": email,
	})
	s, err := tok.SignedString([]byte(testJWTSecret()))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// A21: 権利請求の受付→伝播記録→完了、削除でも税務証拠・取引記録は
// 保持されること、販促配信停止の即時反映を確かめる。
func TestPrivacyOpsRightsAndSuppression(t *testing.T) {
	h := setup(t)
	user := uuid.New()
	tu := privacyTokenWithEmail(t, user, "privacy-user@example.com")
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tu, nil); rec.Code != http.StatusOK {
		t.Fatalf("me %d %s", rec.Code, rec.Body.String())
	}
	tadmin := adminToken(t, h)

	// 取引記録（税務証拠）を1件置く。削除請求の完了後も残ること。
	execSQLArgs(t, `INSERT INTO order_records
		(order_id, user_id, coach_id, product, contracted_at, declared_country,
		 currency, price_minor, charged_minor, retain_until)
		VALUES ($1, $2, $3, 'standard', now(), 'US', 'USD', 5000, 5000,
		        (now() + interval '7 years')::date)`,
		"a21-order-"+user.String(), user, uuid.New())

	rec := doJSON(t, h, http.MethodPost, "/v1/me/privacy-requests", tu,
		map[string]any{"kind": "deletion", "detail": "delete my data"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	var created map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	id, _ := created["id"].(string)
	if id == "" || created["tax_evidence_excluded"] != true {
		t.Fatalf("created %+v", created)
	}
	// 不正な種類は受け付けない。
	if rec := doJSON(t, h, http.MethodPost, "/v1/me/privacy-requests", tu,
		map[string]any{"kind": "bogus"}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bogus kind %d", rec.Code)
	}
	// 一般利用者は管理一覧を見られない。
	if rec := doJSON(t, h, http.MethodGet, "/v1/admin/privacy-requests", tu, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("admin list as user %d", rec.Code)
	}
	// 伝播記録が揃う前は完了できない。
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/privacy-requests/"+id+"/complete", tadmin, nil); rec.Code != http.StatusConflict {
		t.Fatalf("complete early %d %s", rec.Code, rec.Body.String())
	}
	for _, propagation := range []map[string]any{
		{"target": "coach", "method": "coach deletion confirmed"},
		{"target": "vendors", "vendor_name": "Cloudinary", "method": "vendor deletion confirmed"},
		{"target": "backup", "method": "backup expiry confirmed"},
	} {
		if rec := doJSON(t, h, http.MethodPost, "/v1/admin/privacy-requests/"+id+"/propagation", tadmin, propagation); rec.Code != http.StatusCreated {
			t.Fatalf("propagation %v: %d %s", propagation, rec.Code, rec.Body.String())
		}
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/privacy-requests/"+id+"/complete", tadmin, nil); rec.Code != http.StatusOK {
		t.Fatalf("complete %d %s", rec.Code, rec.Body.String())
	}
	// 税務証拠・取引記録は削除伝播後も保持される。
	var orders int
	queryRowArgs(t, `SELECT count(*) FROM order_records WHERE user_id=$1`, []any{user}, &orders)
	if orders != 1 {
		t.Fatalf("order_records after deletion propagation = %d, want 1", orders)
	}
	// 本人の一覧に完了が残る。
	rec = doJSON(t, h, http.MethodGet, "/v1/me/privacy-requests", tu, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list mine %d", rec.Code)
	}

	// 販促配信停止は即時反映される。
	rec = doJSON(t, h, http.MethodGet, "/v1/me/promotional-email", tu, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("promo status %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/me/promotional-email/opt-out", tu, nil); rec.Code != http.StatusOK {
		t.Fatalf("opt out %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodGet, "/v1/me/promotional-email", tu, nil)
	var status map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status["opted_out"] != true {
		t.Fatalf("opted_out %+v", status)
	}
	// M-13: メールアドレスを変更しても、user_id 単位で停止が引き継がれる。
	tuNew := privacyTokenWithEmail(t, user, "privacy-user-new@example.com")
	rec = doJSON(t, h, http.MethodGet, "/v1/me/promotional-email", tuNew, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("promo status after email change %d %s", rec.Code, rec.Body.String())
	}
	status = nil
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status["opted_out"] != true {
		t.Fatalf("opted_out after email change %+v", status)
	}
	// 現在のアドレスにも停止行が引き継がれている（送信側のアドレス確認でも止まる）。
	var carried int
	queryRowArgs(t, `SELECT count(*) FROM promotional_email_suppressions WHERE user_id=$1`, []any{user}, &carried)
	if carried != 2 {
		t.Fatalf("suppression rows for user = %d, want 2 (old and new address)", carried)
	}
	// 停止リストには原文メールを保持しない。
	var raw int
	queryRowArgs(t, `SELECT count(*) FROM promotional_email_suppressions WHERE recipient_hash LIKE '%@%'`, nil, &raw)
	if raw != 0 {
		t.Fatal("suppression list holds a raw email address")
	}
}

// A21: 拒否→異議申立ての流れ。
func TestPrivacyOpsDenyAndAppeal(t *testing.T) {
	h := setup(t)
	user := uuid.New()
	tu := token(t, user)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tu, nil); rec.Code != http.StatusOK {
		t.Fatalf("me %d", rec.Code)
	}
	if rec := doJSON(t, h, "POST", "/v1/me/consents/documents/refuse", tu, nil); rec.Code != 204 {
		t.Fatalf("refuse: %d %s", rec.Code, rec.Body)
	}
	execSQLArgs(t, "UPDATE video_retention_document_refusals SET version='old-version' WHERE user_id=$1", user)
	if rec := doJSON(t, h, http.MethodPatch, "/v1/me/locale", tu, map[string]any{"locale": "en"}); rec.Code != http.StatusOK {
		t.Fatalf("locale after old refusal: %d %s", rec.Code, rec.Body)
	}
	if rec := doJSON(t, h, http.MethodPatch, "/v1/me/locale", tu, map[string]any{"locale": "fr"}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad locale after refusal: %d %s", rec.Code, rec.Body)
	}
	for _, path := range []string{"/v1/coach/me", "/v1/me/privacy-requests"} {
		if rec := doJSON(t, h, "GET", path, tu, nil); rec.Code != 200 {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	tuEmail := privacyTokenWithEmail(t, user, "privacy-refused@example.com")
	if rec := doJSON(t, h, http.MethodGet, "/v1/me/promotional-email", tuEmail, nil); rec.Code != http.StatusOK {
		t.Fatalf("promotional status after refusal: %d %s", rec.Code, rec.Body)
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/me/promotional-email/opt-out", tuEmail, nil); rec.Code != http.StatusOK {
		t.Fatalf("promotional opt-out after refusal: %d %s", rec.Code, rec.Body)
	}
	for _, route := range []struct {
		method, path string
		want         int
	}{
		{"PATCH", "/v1/coach/me", 403},
		{"PATCH", "/v1/me", 403},
		{"GET", "/v1/me/coaching/requests", 403},
		{"POST", "/v1/me/privacy-requests/invalid/appeal", 403},
		{"POST", "/v1/me/privacy-requests/" + strings.ReplaceAll(uuid.NewString(), "-", "") + "/appeal", 403},
		// 未登録のパスとメソッドはミドルウェアの前にルーターが拒否する。
		{"POST", "/v1/me/privacy-requests/" + uuid.NewString() + "/appeal/extra", 404},
		{"DELETE", "/v1/me/privacy-requests", 405},
	} {
		if rec := doJSON(t, h, route.method, route.path, tu, nil); rec.Code != route.want {
			t.Errorf("%s %s: %d, want %d", route.method, route.path, rec.Code, route.want)
		}
	}
	tadmin := adminToken(t, h)
	rec := doJSON(t, h, http.MethodPost, "/v1/me/privacy-requests", tu,
		map[string]any{"kind": "access"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	var created map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	id, _ := created["id"].(string)
	if rec := doJSON(t, h, http.MethodPost, "/v1/me/privacy-requests/"+id+"/appeal", tu, nil); rec.Code != http.StatusConflict {
		t.Fatalf("appeal before deny %d", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/privacy-requests/"+id+"/processing", tu, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("processing as user %d", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/privacy-requests/"+id+"/processing", tadmin, nil); rec.Code != http.StatusOK {
		t.Fatalf("processing %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/privacy-requests/"+id+"/processing", tadmin, nil); rec.Code != http.StatusConflict {
		t.Fatalf("processing again %d", rec.Code)
	}
	rec = doJSON(t, h, http.MethodPost, "/v1/admin/privacy-requests/"+id+"/extend", tadmin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("extend %d %s", rec.Code, rec.Body.String())
	}
	var extended map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &extended); err != nil || extended["extended"] != true {
		t.Fatalf("extended %+v err=%v", extended, err)
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/privacy-requests/"+id+"/extend", tadmin, nil); rec.Code != http.StatusConflict {
		t.Fatalf("extend again %d", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/privacy-requests/"+id+"/deny", tadmin,
		map[string]any{"note": "identity could not be verified"}); rec.Code != http.StatusOK {
		t.Fatalf("deny %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/me/privacy-requests/"+id+"/appeal", tu, nil); rec.Code != http.StatusOK {
		t.Fatalf("appeal %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/privacy-requests/"+id+"/deny", tadmin,
		map[string]any{"note": "appeal denied"}); rec.Code != http.StatusOK {
		t.Fatalf("deny appeal %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/me/privacy-requests/"+id+"/appeal", tu, nil); rec.Code != http.StatusConflict {
		t.Fatalf("second appeal %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, "POST", "/v1/me/consents/documents", tu, map[string]any{"versions": documentVersions()}); rec.Code != 204 {
		t.Fatalf("accept: %d %s", rec.Code, rec.Body)
	}
	if rec := doJSON(t, h, "GET", "/v1/me/coaching/requests", tu, nil); rec.Code != 200 {
		t.Fatalf("after acceptance: %d %s", rec.Code, rec.Body)
	}
}
