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

// 本体 #1177：見本動画の「見どころ」（demo_video_note）。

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

// T1〜T3・T5（スタンダード）。
func TestReviewResponseDemoVideoNote(t *testing.T) {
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
	withDemo := func(note any) map[string]any {
		b := responseBody()
		b["demo_video_public_id"] = demo
		if note != nil {
			b["demo_video_note"] = note
		}
		return b
	}

	// T1：動画あり＋見どころなし（キーなし・空白だけ）は 422。
	for _, note := range []any{nil, "", "   "} {
		if code, raw := post(withDemo(note)); code != http.StatusUnprocessableEntity || !strings.Contains(raw, `"demo_video_note"`) || !strings.Contains(raw, "見本動画の見どころを入力してください") {
			t.Fatalf("T1 note=%q: %d %s", note, code, raw)
		}
	}
	// T2：動画なし＋見どころありは 422。
	noDemo := responseBody()
	noDemo["demo_video_note"] = "接地を見てください"
	if code, raw := post(noDemo); code != http.StatusUnprocessableEntity || !strings.Contains(raw, `"demo_video_note"`) {
		t.Fatalf("T2 note without demo: %d %s", code, raw)
	}
	// T3：301字・連絡先は不可。
	if code, raw := post(withDemo(strings.Repeat("あ", 301))); code != http.StatusUnprocessableEntity || !strings.Contains(raw, "300文字以内") {
		t.Fatalf("T3 301: %d %s", code, raw)
	}
	for _, c := range []string{"詳しくは LINE ID: coach123 まで", "https://instagram.com/coach_tt を見てください", "coach@example.com"} {
		if code, raw := post(withDemo(c)); code != http.StatusUnprocessableEntity || !strings.Contains(raw, `"demo_video_note"`) {
			t.Fatalf("T3 contact %q: %d %s", c, code, raw)
		}
	}
	// T1・T3：300字ちょうど（前後の空白は落とす）は保存され、選手・コーチ両方の JSON に返る。
	note := strings.Repeat("あ", 300)
	if code, raw := post(withDemo("  " + note + "\n")); code != http.StatusOK {
		t.Fatalf("T1 valid: %d %s", code, raw)
	}
	for _, v := range []demoNoteView{
		readDemoNote(t, h, "/v1/coaching/requests/"+id, tu),
		readDemoNote(t, h, "/v1/coach/requests/"+id, tc),
	} {
		if v.Response.DemoVideoNote == nil || *v.Response.DemoVideoNote != note || v.Response.DemoVideoURL == nil {
			t.Fatalf("T1 view %+v", v.Response)
		}
	}

	// T2：動画なし＋見どころなしは従来どおり作成でき、値は null。
	_, tu2 := demoRequester(t, h, tadmin)
	id2 := acceptedReview(t, h, tadmin, tc, tu2)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id2+"/response", tc, responseBody()); rec.Code != http.StatusOK {
		t.Fatalf("T2 no demo %d %s", rec.Code, rec.Body.String())
	}
	if v := readDemoNote(t, h, "/v1/coaching/requests/"+id2, tu2); v.Response.DemoVideoNote != nil || v.Response.DemoVideoURL != nil {
		t.Fatalf("T2 view %+v", v.Response)
	}

	// T5：000207 より前に作られた返答（列が NULL、動画あり）も壊れずに null で返る。
	_, tu3 := demoRequester(t, h, tadmin)
	id3 := acceptedReview(t, h, tadmin, tc, tu3)
	old := withDemo("接地を見てください")
	old["demo_video_public_id"] = signedCoachingVideo(t, h, tc)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id3+"/response", tc, old); rec.Code != http.StatusOK {
		t.Fatalf("T5 create %d %s", rec.Code, rec.Body.String())
	}
	execSQLArgs(t, `UPDATE review_responses SET demo_video_note = NULL WHERE request_id = $1`, id3)
	if v := readDemoNote(t, h, "/v1/coaching/requests/"+id3, tu3); v.Response.DemoVideoNote != nil || v.Response.DemoVideoURL == nil {
		t.Fatalf("T5 view %+v", v.Response)
	}
}

// T4：プレミアムの返却も同じ検証で、プレミアムの返答 JSON に返る。
func TestPremiumResponseDemoVideoNote(t *testing.T) {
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
	if code, raw := respond(map[string]any{"summary": premiumSummary(), "sections": premiumSections(1), "demo_video_public_id": demo}); code != 422 || !strings.Contains(raw, `"demo_video_note"`) {
		t.Fatalf("T4 missing note %d %s", code, raw)
	}
	if code, raw := respond(map[string]any{"summary": premiumSummary(), "sections": premiumSections(1), "demo_video_note": "腕振りを見てください"}); code != 422 || !strings.Contains(raw, `"demo_video_note"`) {
		t.Fatalf("T4 note without demo %d %s", code, raw)
	}
	if code, raw := respond(map[string]any{"summary": premiumSummary(), "sections": premiumSections(1), "demo_video_public_id": demo, "demo_video_note": "腕振りを見てください"}); code != 200 {
		t.Fatalf("T4 valid %d %s", code, raw)
	}
	for _, v := range []demoNoteView{
		readDemoNote(t, h, "/v1/coaching/requests/"+created.ID, tu),
		readDemoNote(t, h, "/v1/coach/requests/"+created.ID, tc),
	} {
		if v.Response.DemoVideoNote == nil || *v.Response.DemoVideoNote != "腕振りを見てください" {
			t.Fatalf("T4 view %+v", v.Response)
		}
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
