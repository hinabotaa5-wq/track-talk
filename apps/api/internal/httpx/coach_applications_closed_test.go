package httpx_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// 本体 #1202：コーチ登録は招待コードだけ。POST /v1/coach/applications は検証や DB 書き込みの前に 409 を返す。
func TestCoachSelfApplicationIsClosed(t *testing.T) {
	h := setup(t)

	// 未認証は従来どおりの認証エラー。
	if rec := doJSON(t, h, http.MethodPost, "/v1/coach/applications", "", coachApplicationBody()); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated %d %s", rec.Code, rec.Body.String())
	}

	// 応募なしの人が送っても 409 で、応募は作られない。中身が不正でも検証より先に 409 を返す。
	fresh := uuid.New()
	tf := token(t, fresh)
	for _, body := range []any{coachApplicationBody(), map[string]any{"tier": "pro"}} {
		rec := doJSON(t, h, http.MethodPost, "/v1/coach/applications", tf, body)
		if rec.Code != http.StatusConflict {
			t.Fatalf("fresh apply %d %s", rec.Code, rec.Body.String())
		}
		var res struct {
			Error struct{ Code, Message string } `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		if res.Error.Code != "coach_applications_closed" || res.Error.Message != "コーチの応募は招待コードからのみ受け付けています" {
			t.Fatalf("error %+v", res.Error)
		}
	}
	if rec := doJSON(t, h, http.MethodGet, "/v1/coach/me", tf, nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"application":null`) {
		t.Fatalf("fresh me %d %s", rec.Code, rec.Body.String())
	}

	// pending の人が送っても 409 で、既存の応募内容は変わらない。
	pending := uuid.New()
	tp := token(t, pending)
	if rec := applyCoach(t, h, tp, coachApplicationBody()); rec.Code != http.StatusOK {
		t.Fatalf("seed pending %d %s", rec.Code, rec.Body.String())
	}
	before := doJSON(t, h, http.MethodGet, "/v1/coach/me", tp, nil).Body.String()
	edit := coachApplicationBody()
	edit["name"] = "書き換えた名前"
	edit["achievements"] = "書き換えた成績"
	if rec := doJSON(t, h, http.MethodPost, "/v1/coach/applications", tp, edit); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "coach_applications_closed") {
		t.Fatalf("pending apply %d %s", rec.Code, rec.Body.String())
	}
	after := doJSON(t, h, http.MethodGet, "/v1/coach/me", tp, nil).Body.String()
	if after != before || strings.Contains(after, "書き換えた") || !strings.Contains(after, `"status":"pending"`) {
		t.Fatalf("pending application changed:\nbefore %s\nafter  %s", before, after)
	}
}
