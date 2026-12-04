package httpx_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/httpx"
	"github.com/jackc/pgx/v5/pgxpool"
)

// applyCoach は、テストでコーチの応募（pending）を作る・書き直す。
// 本体 #1202 で POST /v1/coach/applications は 409（coach_applications_closed）で閉じたので、本番経路は開けずに、
// 従来の検証・保存処理（saveCoachApplication）を直接呼ぶ。プロフィールは GET /v1/coach/me で用意する。
// 成功したら GET /v1/coach/me の応答（"application" を含む）を、失敗なら従来どおりのエラー応答（422・400・409）を返す。
// 自力応募の運営者通知は送らない（本番で到達しない処理のため）。
func applyCoach(t *testing.T, h http.Handler, tok string, body any) *httptest.ResponseRecorder {
	t.Helper()
	if me := doJSON(t, h, http.MethodGet, "/v1/coach/me", tok, nil); me.Code != http.StatusOK {
		return me
	}
	claims := jwt.MapClaims{}
	if _, _, err := jwt.NewParser().ParseUnverified(tok, claims); err != nil {
		t.Fatalf("parse token: %v", err)
	}
	sub, _ := claims["sub"].(string)
	id, err := uuid.Parse(sub)
	if err != nil {
		t.Fatalf("token sub: %v", err)
	}
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/coach/applications", &buf)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	if !httpx.SaveCoachApplicationForTest(rec, req, coachApplyPool(t), id) {
		return rec
	}
	return doJSON(t, h, http.MethodGet, "/v1/coach/me", tok, nil)
}

func coachApplyPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), testDSN(t))
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}
