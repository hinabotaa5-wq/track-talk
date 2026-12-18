package httpx_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// 本体 #1177：見本動画の「見どころ」（demo_video_note）。本体 #2052 で新しい回答では廃止し、既存分の表示だけ残す。

type demoNoteView struct {
	Response *struct {
		DemoVideoURL  *string `json:"demo_video_url"`
		DemoVideoNote *string `json:"demo_video_note"`
	} `json:"response"`
}

func readDemoNote(t *testing.T, h http.Handler, path, tok string) demoNoteView {
	t.Helper()
	rec := doJSON(t, h, http.MethodGet, path, tok, nil)
	var got demoNoteView
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK || got.Response == nil {
		t.Fatalf("get %s %d %v %s", path, rec.Code, err, rec.Body.String())
	}
	return got
}

// 本体 #2052：回答への見本動画・見どころの添付は廃止（注釈写真に置き換え）。新しい回答では欄ごとに 422 になり、
// 廃止前に作られた回答（列に見本動画・見どころが残る）は、選手・コーチの両方でこれまでどおり表示される。
func TestReviewResponseDemoVideoRetired(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	tadmin := adminToken(t, h)
	_, tc := onDutyCoach(t, h, tadmin)
	_, tu := demoRequester(t, h, tadmin)
	id := acceptedReview(t, h, tadmin, tc, tu)
	post := func(body map[string]any) (int, string) {
		t.Helper()
		rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, body)
		return rec.Code, rec.Body.String()
	}
	demo := signedCoachingVideo(t, h, tc)
	withDemo := responseBody()
	withDemo["demo_video_public_id"] = demo
	withDemo["demo_video_note"] = "接地を見てください"
	if code, raw := post(withDemo); code != http.StatusUnprocessableEntity || !strings.Contains(raw, `"demo_video_public_id"`) || !strings.Contains(raw, `"demo_video_note"`) || !strings.Contains(raw, "注釈写真") {
		t.Fatalf("demo rejected: %d %s", code, raw)
	}
	noteOnly := responseBody()
	noteOnly["demo_video_note"] = "接地を見てください"
	if code, raw := post(noteOnly); code != http.StatusUnprocessableEntity || !strings.Contains(raw, `"demo_video_note"`) {
		t.Fatalf("note rejected: %d %s", code, raw)
	}
	// 空の値は古い画面が送っても通る（何も付けないのと同じ）。
	empty := responseBody()
	empty["demo_video_public_id"], empty["demo_video_note"] = "", "  "
	if code, raw := post(empty); code != http.StatusOK {
		t.Fatalf("empty demo fields: %d %s", code, raw)
	}
	if v := readDemoNote(t, h, "/v1/coaching/requests/"+id, tu); v.Response.DemoVideoNote != nil || v.Response.DemoVideoURL != nil {
		t.Fatalf("new response has demo %+v", v.Response)
	}
	// 廃止前の回答は表示に残す。
	execSQLArgs(t, `UPDATE review_responses SET demo_video_public_id = $2, demo_video_note = '接地を見てください' WHERE request_id = $1`, id, demo)
	for _, v := range []demoNoteView{
		readDemoNote(t, h, "/v1/coaching/requests/"+id, tu),
		readDemoNote(t, h, "/v1/coach/requests/"+id, tc),
	} {
		if v.Response.DemoVideoNote == nil || *v.Response.DemoVideoNote != "接地を見てください" || v.Response.DemoVideoURL == nil {
			t.Fatalf("legacy view %+v", v.Response)
		}
	}
}

// 本体 #2052：プレミアムの返却でも見本動画・見どころは 422。
func TestPremiumResponseDemoVideoRetired(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	setPremiumPrice(t, coach, 8000)
	_, tu := demoRequester(t, h, admin)
	created := createPremium(t, h, tu, premiumBody(t, h, tu, coach, g("race", 1)), "pi_card_premium_demo_note")
	premiumStart(t, h, tc, created.ID)
	demo := signedCoachingVideo(t, h, tc)
	respond := func(body map[string]any) (int, string) {
		rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+created.ID+"/response", tc, body)
		return rec.Code, rec.Body.String()
	}
	if code, raw := respond(map[string]any{"summary": premiumSummary(), "sections": premiumSections(1), "demo_video_public_id": demo, "demo_video_note": "腕振りを見てください"}); code != 422 || !strings.Contains(raw, `"demo_video_public_id"`) || !strings.Contains(raw, `"demo_video_note"`) {
		t.Fatalf("premium demo rejected %d %s", code, raw)
	}
	if code, raw := respond(map[string]any{"summary": premiumSummary(), "sections": premiumSections(1)}); code != 200 {
		t.Fatalf("premium without demo %d %s", code, raw)
	}
}

// T9：migration 000207 の down で列と CHECK が落ち、up で付き直す（300字まで・空文字は不可）。
func TestDemoVideoNoteMigrationRoundTrip(t *testing.T) {
	_ = setup(t)
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	run := func(direction string) {
		t.Helper()
		source, err := os.ReadFile("../../migrations/000207_review_response_demo_video_note." + direction + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, string(source)); err != nil {
			t.Fatalf("%s: %v", direction, err)
		}
	}
	columns := func() int {
		t.Helper()
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_name='review_responses' AND column_name='demo_video_note'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	run("down")
	if n := columns(); n != 0 {
		t.Fatalf("after down %d", n)
	}
	run("up")
	if n := columns(); n != 1 {
		t.Fatalf("after up %d", n)
	}
	requester, coach, request := uuid.New(), uuid.New(), uuid.New()
	if _, err := tx.Exec(ctx, `INSERT INTO profiles (id) VALUES ($1), ($2)`, requester, coach); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO review_requests (id, requester_id, tier, event, focus, video_public_id, status, due_at, coach_id, returned_at)
		VALUES ($1, $2, 'coach', '100m', ARRAY['start'], $3, 'returned', now(), $4, now())`, request, requester, coachingVideoID(), coach); err != nil {
		t.Fatal(err)
	}
	insert := func(note any) error {
		if _, err := tx.Exec(ctx, `SAVEPOINT s`); err != nil {
			t.Fatal(err)
		}
		_, err := tx.Exec(ctx, `INSERT INTO review_responses (request_id, coach_id, good_point, fix_points, drill, demo_video_note) VALUES ($1, $2, '良い', ARRAY['直す'], 'ドリル', $3)`, request, coach, note)
		if _, rerr := tx.Exec(ctx, `ROLLBACK TO SAVEPOINT s`); rerr != nil {
			t.Fatal(rerr)
		}
		return err
	}
	if err := insert(""); err == nil {
		t.Fatal("empty note accepted")
	}
	if err := insert(strings.Repeat("あ", 301)); err == nil {
		t.Fatal("301 chars accepted")
	}
	for _, ok := range []any{nil, strings.Repeat("あ", 300)} {
		if err := insert(ok); err != nil {
			t.Fatalf("insert %v: %v", ok, err)
		}
	}
}
