package httpx_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestSenseSummaryRegenerate(t *testing.T) {
	for _, c := range []struct {
		name                                string
		version                             int
		source                              string
		status, want                        int
		code                                string
		noKey, daily, budget, claim, hidden bool
	}{
		{name: "本人の旧版", want: 200},
		{name: "現行版", version: 2, want: 409},
		{name: "元メモ無し", source: "null", want: 422},
		{name: "元メモ空", source: "[]", want: 422},
		{name: "日付不正", source: `[{"day":"not-a-date","body":"原文"}]`, want: 422},
		{name: "AI不正JSON", status: 200, want: 502, code: "summary_failed"},
		{name: "AI混雑", status: 429, want: 503, code: "summary_busy"},
		{name: "AI失敗", status: 500, want: 502, code: "summary_failed"},
		{name: "APIキー無し", noKey: true, want: 503, code: "summary_unavailable"},
		{name: "当日3回", daily: true, want: 429, code: "rate_limited"},
		{name: "予算上限", budget: true, want: 503, code: "summary_busy"},
		{name: "生成中", claim: true, want: 409},
		{name: "機能OFF", hidden: true, want: 404},
	} {
		t.Run(c.name, func(t *testing.T) {
			ai := &fakeClaude{reply: `{"overview":"新しい要約","good":["乗り込み"],"concerns":[],"next":[]}`}
			if c.status == 200 {
				ai.reply = "not json"
			} else {
				ai.status = c.status
			}
			endpoint := ai.serve(t)
			h := setupConfig(t, func(cfg *config.Config) {
				cfg.SenseSummaryEnabled = !c.hidden
				cfg.AnthropicAPIKey = "test"
				cfg.SenseSummaryDailyLimit = 1
				cfg.AnthropicEndpoint = endpoint
				if c.noKey {
					cfg.AnthropicAPIKey = ""
				}
				if c.budget {
					cfg.SenseSummaryDailyLimit = 1
				}
			})
			me := token(t, uuid.New())
			other := token(t, uuid.New())
			doJSON(t, h, http.MethodGet, "/v1/me", me, nil)
			id := uuid.New()
			author := tokenSubject(t, me)
			source := c.source
			if source == "" {
				source = `[{"id":"` + uuid.NewString() + `","day":"2026-12-01","event":"100m","event_label":"100m","body":"保存済みの乗り込み","created_at":"2026-12-01T01:02:03Z","updated_at":"2026-12-01T01:02:03Z"}]`
			}
			raw := `{"overview":"前の要約","good":[],"concerns":[],"next":[],"source_notes":` + source + `}`
			if c.version > 0 {
				raw = strings.TrimSuffix(raw, "}") + `,"prompt_version":2}`
			}
			execSQLArgs(t, `INSERT INTO sense_note_summaries (id,author_id,from_day,to_day,note_count,summary,created_at) VALUES ($1,$2,'2026-12-01','2026-12-06',6,$3::jsonb,'2026-12-07T12:00:00Z')`, id, author, raw)
			// 元のメモが編集・削除されても、保存された source_notes のみを使う。
			execSQLArgs(t, `INSERT INTO sense_notes (id,author_id,day,body) VALUES (gen_random_uuid(),$1,'2026-12-01','現在のメモは使わない')`, author)
			if c.daily {
				for i := 0; i < 3; i++ {
					execSQLArgs(t, `INSERT INTO sense_note_summaries (id,author_id,from_day,to_day,note_count,summary) VALUES (gen_random_uuid(),$1,current_date,current_date,6,'{}')`, author)
				}
			}
			if c.budget {
				execSQLArgs(t, `INSERT INTO sense_summary_attempts (attempted_at) VALUES (now())`)
			}
			if c.claim {
				execSQLArgs(t, `INSERT INTO sense_note_summary_claims (author_id,claimed_at) VALUES ($1,now())`, author)
			}
			pool, err := pgxpool.New(context.Background(), testDSN(t))
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			snapshot := func() string {
				var s string
				if err := pool.QueryRow(context.Background(), `SELECT row_to_json(s)::text FROM sense_note_summaries s WHERE id=$1`, id).Scan(&s); err != nil {
					t.Fatal(err)
				}
				return s
			}
			before := snapshot()
			if !c.hidden {
				for _, endpoint := range []string{"/v1/me/sense-notes/summary", "/v1/me/sense-notes/summaries"} {
					if rec := doJSON(t, h, http.MethodGet, endpoint, me, nil); rec.Code != 200 {
						t.Fatal(rec.Body.String())
					}
				}
				if len(ai.prompts) != 0 {
					t.Fatal("GET regenerated a summary automatically")
				}
			}

			path := "/v1/me/sense-notes/summaries/" + id.String() + "/regenerate"
			if !c.hidden {
				for _, url := range []string{path, "/v1/me/sense-notes/summaries/" + uuid.NewString() + "/regenerate"} {
					if rec := doJSON(t, h, http.MethodPost, url, other, nil); rec.Code != 404 {
						t.Fatalf("other/missing = %d %s", rec.Code, rec.Body.String())
					}
				}
			}
			rec := doJSON(t, h, http.MethodPost, path, me, nil)
			if rec.Code != c.want || (c.code != "" && !strings.Contains(rec.Body.String(), c.code)) {
				t.Fatalf("regenerate = %d %s", rec.Code, rec.Body.String())
			}
			after := snapshot()
			if c.want != 200 {
				if before != after {
					t.Fatal("failed regeneration changed the saved row")
				}
				return
			}
			var a, b map[string]any
			_ = json.Unmarshal([]byte(before), &a)
			_ = json.Unmarshal([]byte(after), &b)
			oldSummary := a["summary"].(map[string]any)
			updated := b["summary"].(map[string]any)
			oldSource, _ := json.Marshal(oldSummary["source_notes"])
			newSource, _ := json.Marshal(updated["source_notes"])
			if string(oldSource) != string(newSource) || updated["prompt_version"] != float64(2) || updated["overview"] != "新しい要約" {
				t.Fatalf("updated = %s", after)
			}
			delete(a, "summary")
			delete(b, "summary")
			aa, _ := json.Marshal(a)
			bb, _ := json.Marshal(b)
			if string(aa) != string(bb) {
				t.Fatal("row metadata changed")
			}
			if !strings.Contains(ai.prompts[0], "12/1(火) [100m] 保存済みの乗り込み") || strings.Contains(ai.prompts[0], "現在のメモは使わない") {
				t.Fatal("did not use saved source notes")
			}
			if !strings.Contains(rec.Body.String(), `"prompt_version":2`) || !strings.Contains(rec.Body.String(), `"stale":false`) {
				t.Fatal(rec.Body.String())
			}
			if rec := doJSON(t, h, http.MethodPost, path, me, nil); rec.Code != 409 {
				t.Fatalf("repeat = %d", rec.Code)
			}
			if len(ai.prompts) != 1 {
				t.Fatalf("AI calls = %d", len(ai.prompts))
			}
		})
	}
}

// 作り直し中は、同じ本人の新規作成・作り直しのどちらも同じ claim に止められる。
func TestSenseSummaryRegenerateSharesClaim(t *testing.T) {
	entered, finish := make(chan struct{}), make(chan struct{})
	ai := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-finish
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"msg_test","type":"message","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"text","text":"{\"overview\":\"更新\",\"good\":[],\"concerns\":[],\"next\":[]}"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`))
	}))
	defer ai.Close()
	var once sync.Once
	unblock := func() { once.Do(func() { close(finish) }) }
	defer unblock()
	h := setupConfig(t, func(c *config.Config) {
		c.SenseSummaryEnabled = true
		c.AnthropicAPIKey = "test"
		c.AnthropicEndpoint = ai.URL
	})
	me := token(t, uuid.New())
	writeSenseNotes(t, h, me, 0, 6)
	id := uuid.New()
	execSQLArgs(t, `INSERT INTO sense_note_summaries (id,author_id,from_day,to_day,note_count,summary,created_at) VALUES ($1,$2,'2026-12-01','2026-12-06',6,'{"overview":"old","source_notes":[{"day":"2026-12-01","body":"乗り込み"}]}',now()-interval '7 days')`, id, tokenSubject(t, me))
	path := "/v1/me/sense-notes/summaries/" + id.String() + "/regenerate"
	result := make(chan int, 1)
	go func() { result <- doJSON(t, h, http.MethodPost, path, me, nil).Code }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("AI not called")
	}
	for _, target := range []string{path, "/v1/me/sense-notes/summary"} {
		rec := doJSON(t, h, http.MethodPost, target, me, nil)
		if rec.Code != 409 {
			t.Fatalf("concurrent %s = %d %s", target, rec.Code, rec.Body.String())
		}
	}
	unblock()
	if code := <-result; code != 200 {
		t.Fatalf("regenerate = %d", code)
	}
}
