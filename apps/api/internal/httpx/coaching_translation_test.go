package httpx_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

// 海外コーチとのやり取りの自動翻訳（本体 #916）。Anthropic は AnthropicEndpoint の代役サーバーで確かめる（実 API は叩かない）。
// 訳は項目単位（対象レコード＋欄名の安定キー）で coaching_translation_items に持つ（本体 #1565）。

// 訳の対象レコードの種類と状態。実装側の非公開の定数と同じ値。
const (
	trReview       = "review"
	trConsultation = "consultation"
	trMessage      = "message"
	trDone         = "done"
	trFailed       = "failed"
)

// fakeTranslator は Claude の代役。既定では英訳を英語の固定文（原文ごとに異なる）、和訳を日本語の固定文で返す。
// 英訳に日本語原文を埋め込むと、原文返しを弾く検証（本体 #1879）に正しく棄却されるため埋め込まない。
type fakeTranslator struct {
	mu      sync.Mutex
	prompts []string
	models  []string
	efforts []string
	status  int
	// delay は応答までの待ち（書き込み応答が翻訳を待たないことの確認用）。
	delay time.Duration
	// stopReason は空でなければ stop_reason に入れる（refusal／max_tokens の確認用）。
	stopReason string
	// override が空でない文字列を返したら、その本文（JSON）をそのまま返す。
	override func(prompt string) string
}

func (f *fakeTranslator) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.prompts)
}

func (f *fakeTranslator) settings() ([]string, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.models...), append([]string(nil), f.efforts...)
}

// findPrompt は、指定の文字列を含む最初のプロンプトを返す。項目ごとに呼び出すため、直前の1件では確かめられない。
func findPrompt(ai *fakeTranslator, substr string) string {
	ai.mu.Lock()
	defer ai.mu.Unlock()
	for _, p := range ai.prompts {
		if strings.Contains(p, substr) {
			return p
		}
	}
	return ""
}

func translationSource(prompt string) string {
	i := strings.LastIndex(prompt, "<<<\n")
	j := strings.LastIndex(prompt, "\n>>>")
	if i < 0 || j < i {
		return ""
	}
	return prompt[i+len("<<<\n") : j]
}

// fakeEnglishTranslation は、原文ごとに異なる英語の固定文を返す。原文の数値は保持する
// （数値照合を通すため）。区別用の文字列は数字を含まない形にする（数値照合を壊さないため）。
func fakeEnglishTranslation(source string) string {
	sum := sha256.Sum256([]byte(source))
	var b strings.Builder
	for _, c := range hex.EncodeToString(sum[:6]) {
		if '0' <= c && c <= '9' {
			b.WriteRune('a' + (c - '0'))
		} else {
			b.WriteRune('k' + (c - 'a'))
		}
	}
	// 「11秒20」のような日本語の時刻表現は、数値照合と同じ形（11.20）に寄せて保持する。
	normalized := regexp.MustCompile(`(\d+)分(\d+)秒(\d+)`).ReplaceAllString(source, "$1:$2.$3")
	normalized = regexp.MustCompile(`(\d+)秒(\d+)`).ReplaceAllString(normalized, "$1.$2")
	numbers := regexp.MustCompile(`[+-]\d+(?:\.\d+)?|\d+:\d+(?:\.\d+)?|\d+\.\d+|\d+/\d+|\d+`).FindAllString(normalized, -1)
	if len(numbers) == 0 {
		return "English translation " + b.String()
	}
	return "English translation " + b.String() + " " + strings.Join(numbers, " ")
}

func fakeJapaneseTranslation(source string) string {
	// 日本語の時刻表現（11秒20）は数値照合と同じ形（11.20）に寄せて保持する（本体 #1912 の逆向きでも通すため）。
	normalized := regexp.MustCompile(`(\d+)分(\d+)秒(\d+)`).ReplaceAllString(source, "$1:$2.$3")
	normalized = regexp.MustCompile(`(\d+)秒(\d+)`).ReplaceAllString(normalized, "$1.$2")
	numbers := regexp.MustCompile(`\d+(?:\.\d+)?`).FindAllString(normalized, -1)
	if len(numbers) == 0 {
		return "日本語訳"
	}
	return "日本語訳 " + strings.Join(numbers, " ")
}

// defaultTranslation は、原文を1つの文字列として訳す形（{"text": ...}）で返す。
func defaultTranslation(prompt string) string {
	wrap := func(s string) string {
		if strings.Contains(prompt, "into English") {
			return fakeEnglishTranslation(s)
		}
		return fakeJapaneseTranslation(s)
	}
	b, _ := json.Marshal(map[string]any{"text": wrap(translationSource(prompt))})
	return string(b)
}

func (f *fakeTranslator) serve(t *testing.T) string {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Model        string `json:"model"`
			OutputConfig struct {
				Effort string `json:"effort"`
			} `json:"output_config"`
			Messages []struct {
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(raw, &body)
		prompt := body.Messages[0].Content[0].Text
		f.mu.Lock()
		f.prompts = append(f.prompts, prompt)
		f.models = append(f.models, body.Model)
		f.efforts = append(f.efforts, body.OutputConfig.Effort)
		status, override, delay, stopReason := f.status, f.override, f.delay, f.stopReason
		f.mu.Unlock()
		if delay > 0 {
			time.Sleep(delay)
		}
		w.Header().Set("Content-Type", "application/json")
		if status != 0 {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"type":"error","error":{"type":"api_error","message":"boom"}}`))
			return
		}
		text := ""
		if override != nil {
			text = override(prompt)
		}
		if text == "" {
			text = defaultTranslation(prompt)
		}
		payload, _ := json.Marshal(map[string]any{
			"id": "msg_test", "type": "message", "role": "assistant", "model": body.Model,
			"content": []any{map[string]string{"type": "text", "text": text}},
			"stop_reason": func() string {
				if stopReason != "" {
					return stopReason
				}
				return "end_turn"
			}(),
			"usage": map[string]int{"input_tokens": 1, "output_tokens": 1},
		})
		_, _ = w.Write(payload)
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func translationConfig(endpoint string, mutate func(*config.Config)) func(*config.Config) {
	return func(c *config.Config) {
		c.CoachingTranslationEnabled = true
		c.AnthropicAPIKey = "test"
		c.AnthropicEndpoint = endpoint
		if mutate != nil {
			mutate(c)
		}
	}
}

// setupTranslationStripe は、決済の代役つきのサーバー（添削・追加質問用）。
// grantTranslationConsentForTests は、翻訳同意（本体 #2023 で申込単位に変更）済みの申込みとして
// 既存の翻訳テストを回すための下ごしらえ。DB へ直接入れる申込み（review / contract / consultation）にも
// 申込単位の記録が入るよう、作成時に記録を入れるトリガーをテストDBにだけ置き、終了時に外す。
// API 経由の申込みは実クライアントと同じくチェック＋版を送る（translationConsentBody）。
// 同意なしの確認は、記録を消す・トリガーを置かない形で別テストが行う。
func grantTranslationConsentForTests(t *testing.T) {
	t.Helper()
	execSQLArgs(t, `CREATE OR REPLACE FUNCTION test_grant_translation_consent() RETURNS trigger AS $$
	DECLARE ref text := TG_ARGV[0];
	BEGIN
		IF NEW.requester_id IS NOT NULL AND NOT EXISTS (
			SELECT 1 FROM consent_logs WHERE user_id = NEW.requester_id AND kind = 'translation'
				AND declared_value->>'ref_type' = ref AND declared_value->>'ref_id' = NEW.id::text) THEN
			INSERT INTO consent_logs (user_id, kind, version, language, declared_value, judgment_result)
			VALUES (NEW.requester_id, 'translation', 'translation-2026-12-18', 'ja',
				jsonb_build_object('ref_type', ref, 'ref_id', NEW.id::text), 'consented');
		END IF;
		RETURN NEW;
	END $$ LANGUAGE plpgsql`)
	for _, tc := range [][2]string{{"review_requests", "review"}, {"coaching_contracts", "contract"}, {"coaching_consultations", "consultation"}} {
		execSQLArgs(t, `DROP TRIGGER IF EXISTS test_grant_translation_consent ON `+tc[0])
		execSQLArgs(t, `CREATE TRIGGER test_grant_translation_consent AFTER INSERT ON `+tc[0]+`
			FOR EACH ROW EXECUTE FUNCTION test_grant_translation_consent('`+tc[1]+`')`)
	}
	t.Cleanup(func() {
		for _, table := range []string{"review_requests", "coaching_contracts", "coaching_consultations"} {
			execSQLArgs(t, `DROP TRIGGER IF EXISTS test_grant_translation_consent ON `+table)
		}
		execSQLArgs(t, `DROP FUNCTION IF EXISTS test_grant_translation_consent()`)
	})
}

// translationConsentBody は、言語が異なるコーチへの申込みで実クライアントが送る翻訳同意の欄（本体 #2023）。
func translationConsentBody(body map[string]any) map[string]any {
	body["translation_consent"] = true
	body["translation_consent_version"] = "translation-2026-12-18"
	return body
}

func setupTranslationStripe(t *testing.T, ai *fakeTranslator, mutate func(*config.Config)) http.Handler {
	t.Helper()
	h, _ := setupStripeConfig(t, translationConfig(ai.serve(t), mutate))
	execSQLArgs(t, `TRUNCATE coaching_translation_attempts`)
	grantTranslationConsentForTests(t)
	return h
}

// setupTranslation は、決済なしのサーバー（やりとり欄用）。
func setupTranslation(t *testing.T, ai *fakeTranslator, mutate func(*config.Config)) http.Handler {
	t.Helper()
	h := setupConfig(t, translationConfig(ai.serve(t), mutate))
	execSQLArgs(t, `TRUNCATE coaching_translation_attempts`)
	grantTranslationConsentForTests(t)
	return h
}

// setLocale は表示言語を決める。コーチの言語判定は登録国基準（本体 #2097）なので、
// コーチ登録がある相手は登録国も言語に合わせる（en=GB、ja=JP）。
// ブラウザ言語と登録国をずらして確かめるテストは setBrowserLocale / setCoachCountry を使う。
func setLocale(t *testing.T, id any, locale string) {
	t.Helper()
	execSQLArgs(t, `UPDATE profiles SET locale = $2 WHERE id = $1`, id, locale)
	country := "JP"
	if locale == "en" {
		country = "GB"
	}
	execSQLArgs(t, `UPDATE coach_profiles SET country_code = $2 WHERE profile_id = $1`, id, country)
}

// setBrowserLocale は profiles.locale（ブラウザ言語）だけを変える。
func setBrowserLocale(t *testing.T, id any, locale string) {
	t.Helper()
	execSQLArgs(t, `UPDATE profiles SET locale = $2 WHERE id = $1`, id, locale)
}

// foreignCoachConsentBody は、海外コーチ指名の申込みで実クライアントが送る特定同意の欄。
func foreignCoachConsentBody(body map[string]any) map[string]any {
	body["foreign_coach_consent"] = true
	body["foreign_coach_consent_version"] = "foreign-coach-2026-12f"
	return body
}

// jsonText は、応答の JSON の中に現れる形（< や > はエスケープされる）の文字列リテラル。
func jsonText(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func sourceHash(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

// arrayKey は、配列要素の安定キー（原文のハッシュ16桁＋同じ原文の出現順）。実装側の arrayKeys と同じ形。
func arrayKey(prefix, source string, occ int) string {
	return fmt.Sprintf("%s.%s.%d", prefix, sourceHash(source)[:16], occ)
}

// itemRow は coaching_translation_items の1項目（該当なしは Rows=0）。
type itemRow struct {
	Rows        int
	Translation string
	SourceHash  string
	State       string
	Version     int32
}

// storedItem は、1つの項目の保存内容を引く。
func storedItem(t *testing.T, refType, id, key string) itemRow {
	t.Helper()
	var r itemRow
	queryRowArgs(t, `SELECT count(*)::int, coalesce(max(translation),''), coalesce(max(source_hash),''),
		coalesce(max(state),''), coalesce(max(translation_version),0)
		FROM coaching_translation_items WHERE ref_type=$1 AND ref_id=$2 AND item_key=$3`,
		[]any{refType, id, key}, &r.Rows, &r.Translation, &r.SourceHash, &r.State, &r.Version)
	return r
}

// countItems は、キーの前方一致と状態で項目の数を数える。
func countItems(t *testing.T, refType, id, keyLike, state string) int {
	t.Helper()
	var n int
	queryRowArgs(t, `SELECT count(*)::int FROM coaching_translation_items WHERE ref_type=$1 AND ref_id=$2 AND item_key LIKE $3 AND state=$4`,
		[]any{refType, id, keyLike, state}, &n)
	return n
}

// storedItems は、対象レコードの項目の総数を数える。
func storedItems(t *testing.T, refType, id string) int {
	t.Helper()
	var n int
	queryRowArgs(t, `SELECT count(*)::int FROM coaching_translation_items WHERE ref_type=$1 AND ref_id=$2`, []any{refType, id}, &n)
	return n
}

type backfillReport struct {
	Translated, Skipped, Failed, None, Deferred, Remaining int
	FailureKinds                                           map[string]int `json:"failure_kinds"`
}

// 生成は非同期（本体 #1567）。書き込み応答は待たないので、テストでは完了を待ってから確かめる。
func waitForCondition(t *testing.T, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", desc)
}

func waitForCalls(t *testing.T, ai *fakeTranslator, want int) {
	t.Helper()
	waitForCondition(t, "translation calls", func() bool { return ai.calls() >= want })
	if ai.calls() != want {
		t.Fatalf("calls %d, want %d", ai.calls(), want)
	}
}

func waitForItem(t *testing.T, refType, id, key, state string) itemRow {
	t.Helper()
	var got itemRow
	waitForCondition(t, "item "+key+" "+state, func() bool {
		got = storedItem(t, refType, id, key)
		return got.State == state
	})
	return got
}

// runBackfill は管理者として backfill を呼び、内訳を返す。
func runBackfill(t *testing.T, h http.Handler, tok string) backfillReport {
	t.Helper()
	rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching-translations/backfill", tok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("backfill %d %s", rec.Code, rec.Body.String())
	}
	var r backfillReport
	_ = json.Unmarshal(rec.Body.Bytes(), &r)
	return r
}

const (
	translationQuestion = "スタートの出だしで腰が落ちる気がします。100m 11秒20 です"
	translationInfo     = "動画のどの区間（スタートか中盤か後半か）を見てほしいのか、具体的に教えてください。"
	// 申込の選手情報欄（動画の中でどの選手か）。reviewBodyFor が入れる。
	translationSubject = "3レーン、青いユニフォーム"
)

// 文字数下限（本体 #1924）を満たす翻訳テスト用の回答本文。
var (
	translationGoodPoint = longJP("1台目までの8歩が安定しています。", 120)
	translationFixPoint  = longJP("踏切が近いので半足ぶん手前で踏み切りましょう。", 160)
	translationDrill     = longJP("ミニハードル5台を1.5m間隔で3セット行いましょう。", 120)
	translationHitokoto  = longJP("次は抜き脚だけ意識してみましょう。", 120)
)

// englishResponseBody は文字数下限（本体 #1924・#2093、英語170 words）を満たす英語の回答。
func englishResponseBody() map[string]any {
	longEN := func(prefix string, words int) string {
		body := prefix
		for len(strings.Fields(body)) < words {
			body += " Keep your hips tall, strike the ground under your body, and switch your arms and legs quickly together."
		}
		return body
	}
	return map[string]any{
		"good_point":       longEN("Your first eight steps are stable.", 60),
		"fix_points":       []string{longEN("Take off half a foot earlier and lift the trail knee higher.", 90)},
		"drill":            longEN("Mini hurdles, 5 hurdles at 1.5m spacing, 3 sets.", 60),
		"hitokoto":         longEN("Focus only on the trail leg next time.", 60),
		"cue":              "Push the ground straight down.",
		"success_criteria": "The knee lines up above the ankle at touchdown.",
		"next_video":       "From the side, 5m away, hurdles 1 to 3.",
	}
}

func translationResponseBody() map[string]any {
	return map[string]any{
		"good_point": translationGoodPoint,
		"fix_points": []string{translationFixPoint, "抜き脚の膝を高く"},
		"drill":      translationDrill,
		"hitokoto":   translationHitokoto,
		// 回答の新しい型（本体 #1013）の3欄。本変更で訳の対象になった（本体 #1565）。
		"cue":              "地面を真下に押す",
		"success_criteria": "接地の瞬間に膝が足首の真上にそろって見える",
		"next_video":       "真横・5m離れて、1台目から3台目まで",
	}
}

// translationReview は、カードで依頼して担当コーチ（locale を指定）が決まった添削を作る。
func translationReview(t *testing.T, h http.Handler, locale string) (owner, coach string, coachID uuid.UUID, id string) {
	t.Helper()
	return translationReviewLocales(t, h, locale, "ja")
}

// translationReviewLocales は、コーチと選手側の locale を依頼作成前に決めて添削を作る（本体 #1897）。
func translationReviewLocales(t *testing.T, h http.Handler, coachLocale, athleteLocale string) (owner, coach string, coachID uuid.UUID, id string) {
	t.Helper()
	admin := adminToken(t, h)
	coachID, coach = onDutyCoach(t, h, admin)
	setLocale(t, coachID, coachLocale)
	ownerID, owner := demoRequester(t, h, admin)
	setLocale(t, ownerID, athleteLocale)
	body := reviewBodyFor(t, h, owner)
	body["method"] = "card"
	body["question"] = translationQuestion
	// 海外コーチは自動割当の対象外（特定同意が前提）なので指名で申し込む。
	body["requested_coach_id"] = coachID.String()
	body = foreignCoachConsentBody(translationConsentBody(body))
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", owner, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	var out struct{ ID string }
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	id = out.ID
	authorizeReview(t, h, id, "pi_translation_"+id)
	if r := doJSON(t, h, http.MethodPost, "/v1/coach/requests/"+id+"/start", coach, nil); r.Code != http.StatusOK {
		t.Fatalf("start %d %s", r.Code, r.Body.String())
	}
	return
}

type reviewTranslationView struct {
	Question             string  `json:"question"`
	QuestionEn           *string `json:"question_en"`
	QuestionEnState      string  `json:"question_en_translation_state"`
	SubjectDescription   string  `json:"subject_description"`
	SubjectDescriptionEn *string `json:"subject_description_en"`
	SubjectEnState       string  `json:"subject_description_en_translation_state"`
	InfoJa               *string `json:"info_request_ja"`
	InfoJaState          string  `json:"info_request_ja_translation_state"`
	InfoRequest          *struct {
		Body string `json:"body"`
	} `json:"info_request"`
	Response *struct {
		GoodPoint        string   `json:"good_point"`
		GoodPointJa      *string  `json:"good_point_ja"`
		GoodPointJaState string   `json:"good_point_ja_translation_state"`
		FixPointsJa      []string `json:"fix_points_ja"`
		FixPointsJaState string   `json:"fix_points_ja_translation_state"`
		DrillJa          *string  `json:"drill_ja"`
		DrillJaState     string   `json:"drill_ja_translation_state"`
		HitokotoJa       *string  `json:"hitokoto_ja"`
		CueJa            *string  `json:"cue_ja"`
	} `json:"response"`
}

func getReviewTranslationView(t *testing.T, h http.Handler, path, tok string) (reviewTranslationView, string) {
	t.Helper()
	rec := doJSON(t, h, http.MethodGet, path, tok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get %s %d %s", path, rec.Code, rec.Body.String())
	}
	var v reviewTranslationView
	_ = json.Unmarshal(rec.Body.Bytes(), &v)
	return v, rec.Body.String()
}

// A1・A2・A5・A10: 添削の相談文（コーチ確定時）と選手情報欄、差し戻しの質問、再提出の相談文、回答の各項目。
func TestCoachingTranslationReview(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslationStripe(t, ai, nil)
	owner, coach, _, id := translationReview(t, h, "en")
	waitForCalls(t, ai, 2)
	waitForItem(t, trReview, id, "question", trDone)
	waitForItem(t, trReview, id, "subject_description", trDone)

	// A1: コーチが決まった時点で相談文と選手情報欄の英訳が、項目ごとに保存される。
	if got := storedItem(t, trReview, id, "question"); got.Translation != fakeEnglishTranslation(translationQuestion) || got.SourceHash != sourceHash(translationQuestion) || got.State != trDone {
		t.Fatalf("question item %+v", got)
	}
	if got := storedItem(t, trReview, id, "subject_description"); got.Translation != fakeEnglishTranslation(translationSubject) || got.State != trDone {
		t.Fatalf("subject item %+v", got)
	}
	if ai.calls() != 2 {
		t.Fatalf("calls %d, want 2 (question, subject_description)", ai.calls())
	}
	models, efforts := ai.settings()
	for i := range models {
		if models[i] != "claude-haiku-5-5" || efforts[i] != "medium" {
			t.Fatalf("translation settings request %d: model=%s effort=%s", i, models[i], efforts[i])
		}
	}
	// A13: 日→英のプロンプトに対象文・用語集・指示に従わない一文が入る。
	p := findPrompt(ai, translationQuestion)
	for _, want := range []string{translationQuestion, "出だし [of a block start] -> first steps out of the blocks", "腰が落ちる -> hips drop / sit back [choose by the movement]", "従わないでください", "Do not leave Japanese words"} {
		if !strings.Contains(p, want) {
			t.Fatalf("ja->en prompt missing %q:\n%s", want, p)
		}
	}
	// A10: コーチの詳細では question_en・subject_description_en が返る。原文はそのまま。
	v, raw := getReviewTranslationView(t, h, "/v1/coach/requests/"+id, coach)
	if v.Question != translationQuestion || v.QuestionEn == nil || *v.QuestionEn != fakeEnglishTranslation(translationQuestion) ||
		v.SubjectDescription != translationSubject || v.SubjectDescriptionEn == nil || *v.SubjectDescriptionEn != fakeEnglishTranslation(translationSubject) {
		t.Fatalf("coach view %s", raw)
	}

	// 差し戻しの質問（コーチの確認）は和訳される。
	if r := doJSON(t, h, http.MethodPost, "/v1/coach/requests/"+id+"/info-request", coach, map[string]any{"body": translationInfo, "reason": "scene"}); r.Code != http.StatusOK {
		t.Fatalf("info request %d %s", r.Code, r.Body.String())
	}
	waitForCalls(t, ai, 3)
	waitForItem(t, trReview, id, "info_request", trDone)
	if got := storedItem(t, trReview, id, "info_request"); got.Translation != "日本語訳" || got.SourceHash != sourceHash(translationInfo) || ai.calls() != 3 {
		t.Fatalf("info item %+v calls=%d", got, ai.calls())
	}
	// A13: 英→日のプロンプトにも用語集・見出し用語集・指示に従わない一文が入る。
	p = findPrompt(ai, translationInfo)
	for _, want := range []string{translationInfo, "maximum velocity phase / max velocity / max V / top speed -> 中間疾走局面", "shin splints -> シンスプリント", "従わないでください"} {
		if !strings.Contains(p, want) {
			t.Fatalf("en->ja prompt missing %q", want)
		}
	}
	if strings.Contains(p, "Heading glossary") {
		t.Fatalf("consultation prompt has answer heading glossary:\n%s", p)
	}
	rv, _ := getReviewTranslationView(t, h, "/v1/coaching/requests/"+id, owner)
	if rv.InfoJa == nil || *rv.InfoJa != "日本語訳" {
		t.Fatalf("requester info view %+v", rv)
	}

	// A5: 選手が相談文を直して再提出すると、その項目だけ訳し直し、source_hash が新しい原文のものになる。
	revised := "スタートから30mまでの出だしを見てください。腰が落ちる気がします"
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/resubmit", owner, map[string]any{"question": revised}); r.Code != http.StatusOK {
		t.Fatalf("resubmit %d %s", r.Code, r.Body.String())
	}
	waitForCalls(t, ai, 4)
	waitForCondition(t, "resubmitted question stored", func() bool {
		got := storedItem(t, trReview, id, "question")
		return got.State == trDone && got.SourceHash == sourceHash(revised)
	})
	if got := storedItem(t, trReview, id, "question"); got.Translation != fakeEnglishTranslation(revised) || got.SourceHash != sourceHash(revised) || ai.calls() != 4 {
		t.Fatalf("resubmitted item %+v calls=%d", got, ai.calls())
	}

	// A2: 返却時に回答の各項目（3点＋ひとこと＋新しい型の3欄）が項目ごとに訳される。
	body := translationResponseBody()
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", coach, body); r.Code != http.StatusOK {
		t.Fatalf("response %d %s", r.Code, r.Body.String())
	}
	// 回答の訳す項目は8つ（good_point・fix_points×2・drill・hitokoto・cue・success_criteria・next_video）。
	waitForCalls(t, ai, 12)
	waitForCondition(t, "response items stored", func() bool {
		return countItems(t, trReview, id, "response.%", trDone) == 8
	})
	if ai.calls() != 12 {
		t.Fatalf("response calls = %d, want 12", ai.calls())
	}
	fixes := body["fix_points"].([]string)
	for key, want := range map[string]string{
		"response.good_point": fakeJapaneseTranslation(translationGoodPoint),
		"response.drill":      fakeJapaneseTranslation(translationDrill),
		"response.hitokoto":   "日本語訳",
		"response.cue":        "日本語訳",
	} {
		if got := storedItem(t, trReview, id, key); got.Translation != want || got.State != trDone {
			t.Fatalf("item %s %+v", key, got)
		}
	}
	if got := storedItem(t, trReview, id, arrayKey("response.fix_points", fixes[1], 0)); got.Translation != fakeJapaneseTranslation("抜き脚の膝を高く") {
		t.Fatalf("fix_point item %+v", got)
	}
	rv, raw = getReviewTranslationView(t, h, "/v1/coaching/requests/"+id, owner)
	if rv.Response == nil || rv.Response.GoodPoint != translationGoodPoint || rv.Response.GoodPointJa == nil ||
		len(rv.Response.FixPointsJa) != 2 || rv.Response.DrillJa == nil || rv.Response.HitokotoJa == nil || rv.Response.CueJa == nil {
		t.Fatalf("requester response view %s", raw)
	}
	p = findPrompt(ai, "1台目までの8歩が安定しています")
	if !strings.Contains(p, "Good points / What went well -> 良い点") {
		t.Fatalf("answer prompt missing heading glossary:\n%s", p)
	}
	// 自分の文（相談文）の英訳は選手本人には出さない（表示状態は対象外）。
	if rv.QuestionEn != nil || rv.QuestionEnState != "not_applicable" {
		t.Fatalf("requester question_en should be hidden %s", raw)
	}
	if rv.Response.GoodPointJaState != "ready" {
		t.Fatalf("good_point state %s", raw)
	}

	// 版数だけ古い項目は、新訳ができるまで旧訳を表示し続け（表示状態 ready）、
	// 表示取得をきっかけに遅延再生成される（本体 #1567）。
	execSQLArgs(t, `UPDATE coaching_translation_items SET translation_version=0
		WHERE ref_type=$1 AND ref_id=$2 AND item_key='question'`, trReview, id)
	v, raw = getReviewTranslationView(t, h, "/v1/coach/requests/"+id, coach)
	if v.QuestionEn == nil || *v.QuestionEn != fakeEnglishTranslation(revised) || v.QuestionEnState != "ready" {
		t.Fatalf("old-version question should remain visible %s", raw)
	}
	waitForCalls(t, ai, 13)
	waitForCondition(t, "question version restored", func() bool {
		return storedItem(t, trReview, id, "question").Version == 5
	})

	// A5・A11: 原文が変わらなければ backfill でも API を呼ばない（全て skipped）。対象外は無い。
	tadmin := adminToken(t, h)
	rep := runBackfill(t, h, tadmin)
	if rep.Translated != 0 || rep.Skipped != 11 || rep.Failed != 0 || rep.None != 0 {
		t.Fatalf("backfill %+v", rep)
	}
	if ai.calls() != 13 {
		t.Fatalf("backfill called API: %d", ai.calls())
	}

	// A6・B: 原文が変わったあとに生成が失敗したら、古い訳は公開 API に出ない（他の項目の訳は残る）。
	execSQLArgs(t, `UPDATE review_requests SET question = 'なおした相談文です' WHERE id = $1`, id)
	ai.mu.Lock()
	ai.status = http.StatusInternalServerError
	ai.mu.Unlock()
	rep = runBackfill(t, h, tadmin)
	if rep.Failed != 1 || rep.Translated != 0 || rep.Skipped != 10 || rep.None != 0 {
		t.Fatalf("backfill after change %+v", rep)
	}
	// コーチ画面では古い訳は出ず、表示状態は failed（再試行時刻前）。
	v, raw = getReviewTranslationView(t, h, "/v1/coach/requests/"+id, coach)
	if v.QuestionEn != nil || v.QuestionEnState != "failed" {
		t.Fatalf("stale question_en exposed %s", raw)
	}
	rv, raw = getReviewTranslationView(t, h, "/v1/coaching/requests/"+id, owner)
	if rv.Response == nil || rv.Response.GoodPointJa == nil {
		t.Fatalf("current response translation should remain %s", raw)
	}
}

func TestCoachingTranslationLegacyFallback(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslationStripe(t, ai, nil)
	owner, coach, _, id := translationReview(t, h, "en")
	body := translationResponseBody()
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", coach, body); r.Code != http.StatusOK {
		t.Fatalf("response %d %s", r.Code, r.Body.String())
	}
	// 回答送信で始まった非同期翻訳が全項目（good_point・fix_points×2・drill・
	// hitokoto・cue・success_criteria・next_video の8件）終わるまで待つ。
	// good_point だけ待って削除すると、残りの生成が削除のあとで項目を
	// 書き戻し、旧形式 fallback を通らずに新しい訳が返ることがある（#2031）。
	waitForCondition(t, "all response items done", func() bool {
		return countItems(t, trReview, id, "response.%", trDone) >= 8
	})

	execSQLArgs(t, `DELETE FROM coaching_translation_items
		WHERE ref_type=$1 AND ref_id=$2 AND item_key LIKE 'response.%'`, trReview, id)
	good := body["good_point"].(string)
	fixes := body["fix_points"].([]string)
	drill := body["drill"].(string)
	execSQLArgs(t, `INSERT INTO review_translations
		(request_id, good_point_ja, fix_points_ja, drill_ja, response_source_hash)
		VALUES ($1, 'LEGACY_GOOD', $2, 'LEGACY_DRILL', $3)`,
		id, fixes, sourceHash(good, strings.Join(fixes, "\x00"), drill))

	v, raw := getReviewTranslationView(t, h, "/v1/coaching/requests/"+id, owner)
	if v.Response == nil || v.Response.GoodPointJa == nil || *v.Response.GoodPointJa != "LEGACY_GOOD" ||
		v.Response.DrillJa == nil || *v.Response.DrillJa != "LEGACY_DRILL" ||
		len(v.Response.FixPointsJa) != len(fixes) {
		t.Fatalf("legacy response fallback %s", raw)
	}
	// 表示取得で遅延再生成が走るので、完了を待ってから終える。
	waitForItem(t, trReview, id, "response.good_point", trDone)
}

func TestCoachingTranslationPremiumVideoIDKeys(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslationStripe(t, ai, nil)
	admin := adminToken(t, h)
	coachID, coach := onDutyCoach(t, h, admin)
	setPremiumPrice(t, coachID, 8000)
	setLocale(t, coachID, "en")
	_, owner := demoRequester(t, h, admin)
	body := foreignCoachConsentBody(translationConsentBody(premiumBody(t, h, owner, coachID, g("race", 1))))
	created := createPremium(t, h, owner, body, "pi_card_premium_translation_video_id")
	premiumStart(t, h, coach, created.ID)

	videoID := premiumVideosOf(body)[0]
	if got := waitForItem(t, trReview, created.ID, "video."+videoID+".subject_description", trDone); got.State != trDone {
		t.Fatalf("video-id subject item %+v", got)
	}
	if n := countItems(t, trReview, created.ID, "video.1.subject_description", trDone); n != 0 {
		t.Fatalf("position-based subject item count %d", n)
	}
}

// A1・A10: コーチ ja × 選手側 ja（同言語ペア）では生成が走らず、訳の項目は全て null（本体 #1912）。
// コーチ ja でも選手側 en なら対象になる（双方向テスト側で確認）。
func TestCoachingTranslationSkipsDomesticCoach(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslationStripe(t, ai, nil)
	owner, coach, _, id := translationReview(t, h, "ja")
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", coach, translationResponseBody()); r.Code != http.StatusOK {
		t.Fatalf("response %d %s", r.Code, r.Body.String())
	}
	if ai.calls() != 0 {
		t.Fatalf("domestic coach called API %d times", ai.calls())
	}
	if n := storedItems(t, trReview, id); n != 0 {
		t.Fatalf("domestic coach stored %d items", n)
	}
	// 訳の行があっても、対象外のペアでは使わない。
	execSQLArgs(t, `INSERT INTO coaching_translation_items (ref_type, ref_id, item_key, source_hash, translation, state, translation_version)
		VALUES ($1, $2, 'question', $3, 'leaked', 'done', 1)`, trReview, id, sourceHash(translationQuestion))
	for _, path := range []string{"/v1/coaching/requests/" + id, "/v1/coach/requests/" + id} {
		tok := owner
		if strings.HasPrefix(path, "/v1/coach/") {
			tok = coach
		}
		v, raw := getReviewTranslationView(t, h, path, tok)
		if v.QuestionEn != nil || v.SubjectDescriptionEn != nil || v.InfoJa != nil || v.Response == nil || v.Response.GoodPointJa != nil || v.Response.FixPointsJa != nil || v.Response.DrillJa != nil {
			t.Fatalf("domestic view has translations %s", raw)
		}
		for _, key := range []string{`"question_en":null`, `"question_ja":null`, `"subject_description_en":null`, `"subject_description_ja":null`, `"info_request_ja":null`, `"info_request_en":null`, `"good_point_ja":null`, `"good_point_en":null`, `"fix_points_ja":null`, `"fix_points_en":null`, `"drill_ja":null`, `"drill_en":null`} {
			if !strings.Contains(raw, key) {
				t.Fatalf("missing %s in %s", key, raw)
			}
		}
	}
	// backfill も ja/ja ペアは対象にせず、件数にも数えない。
	rep := runBackfill(t, h, adminToken(t, h))
	if rep.Translated != 0 || rep.Skipped != 0 || rep.Failed != 0 || rep.None != 0 || ai.calls() != 0 {
		t.Fatalf("backfill domestic %+v calls=%d", rep, ai.calls())
	}
}

// A6・A13: 生成の失敗（500・不正な JSON・上限超え・キー欠け・型違い・空白のみ）でも返却は成功し、訳は保存されない。
func TestCoachingTranslationFailuresFailOpen(t *testing.T) {
	fakeCoachingCloudinary(t)
	cases := map[string]func(string) string{
		"status 500":   nil,
		"invalid json": func(string) string { return "not json" },
		"too long":     func(string) string { return `{"text":"` + strings.Repeat("あ", 30001) + `"}` },
		"missing key":  func(string) string { return `{"x":"a"}` },
		"wrong type":   func(string) string { return `{"text":1}` },
		"blank":        func(string) string { return `{"text":"   "}` },
	}
	for name, override := range cases {
		t.Run(name, func(t *testing.T) {
			ai := &fakeTranslator{}
			h := setupTranslationStripe(t, ai, nil)
			owner, coach, _, id := translationReview(t, h, "en")
			waitForCalls(t, ai, 2)
			ai.mu.Lock()
			if override == nil {
				ai.status = http.StatusInternalServerError
			} else {
				ai.override = override
			}
			ai.mu.Unlock()
			before := ai.calls()
			if r := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", coach, translationResponseBody()); r.Code != http.StatusOK {
				t.Fatalf("response must succeed: %d %s", r.Code, r.Body.String())
			}
			waitForCalls(t, ai, before+8)
			waitForCondition(t, "failed items recorded", func() bool {
				return countItems(t, trReview, id, "response.%", trFailed) == 8
			})
			// 失敗した項目は生成済みにならず、次回の backfill で作り直せる。
			if n := countItems(t, trReview, id, "response.%", trDone); n != 0 {
				t.Fatalf("done items after failure %d", n)
			}
			if n := countItems(t, trReview, id, "response.%", trFailed); n != 8 {
				t.Fatalf("failed items %d, want 8", n)
			}
			v, raw := getReviewTranslationView(t, h, "/v1/coaching/requests/"+id, owner)
			if v.Response == nil || v.Response.GoodPointJa != nil || v.Response.FixPointsJa != nil || v.Response.DrillJa != nil {
				t.Fatalf("view after failure %s", raw)
			}
		})
	}
}

// A7: フラグ OFF、または API キーが空なら生成せず、本体の書き込みは成功する。コーチプロフィール翻訳のフラグとは独立。
func TestCoachingTranslationFlagAndKey(t *testing.T) {
	fakeCoachingCloudinary(t)
	for name, mutate := range map[string]func(*config.Config){
		"flag off, coach profile flag on": func(c *config.Config) {
			c.CoachingTranslationEnabled = false
			c.CoachProfileTranslationEnabled = true
		},
		"no api key": func(c *config.Config) { c.AnthropicAPIKey = "" },
	} {
		t.Run(name, func(t *testing.T) {
			ai := &fakeTranslator{}
			h := setupTranslationStripe(t, ai, mutate)
			owner, coach, _, id := translationReview(t, h, "en")
			if r := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", coach, translationResponseBody()); r.Code != http.StatusOK {
				t.Fatalf("response %d %s", r.Code, r.Body.String())
			}
			// コーチプロフィール翻訳のフラグが開いていると承認時にそちらは呼ばれうるので、やり取りの訳の呼び出しだけを数える。
			for _, p := range ai.prompts {
				if strings.Contains(p, "source:\n<<<") {
					t.Fatalf("coaching translation called: %s", p)
				}
			}
			if n := storedItems(t, trReview, id); n != 0 {
				t.Fatalf("stored %d items", n)
			}
			v, _ := getReviewTranslationView(t, h, "/v1/coaching/requests/"+id, owner)
			if v.QuestionEn != nil || v.Response == nil || v.Response.GoodPointJa != nil {
				t.Fatalf("view %+v", v)
			}
			// フラグOFFの backfill は、対象の項目を対象外として数える（全て0の報告にしない）。
			if rep := runBackfill(t, h, adminToken(t, h)); rep.Translated != 0 || rep.Skipped != 0 || rep.Failed != 0 {
				t.Fatalf("backfill %+v", rep)
			}
		})
	}
	// コーチプロフィール翻訳のフラグが閉じていても、本機能のフラグが開いていれば訳す。
	ai := &fakeTranslator{}
	h := setupTranslationStripe(t, ai, func(c *config.Config) { c.CoachProfileTranslationEnabled = false })
	_, _, _, id := translationReview(t, h, "en")
	if got := waitForItem(t, trReview, id, "question", trDone); got.Translation == "" {
		t.Fatal("translation should run independently of coach profile flag")
	}
}

// A8: 予約上限（300/日・30/分）を超えたら生成を諦め、本体の書き込みは成功する。
func TestCoachingTranslationBudget(t *testing.T) {
	fakeCoachingCloudinary(t)
	for name, seed := range map[string]string{
		"daily":  `INSERT INTO coaching_translation_attempts (attempted_at) SELECT now() - interval '2 hours' FROM generate_series(1, 300)`,
		"minute": `INSERT INTO coaching_translation_attempts (attempted_at) SELECT clock_timestamp() FROM generate_series(1, 30)`,
	} {
		t.Run(name, func(t *testing.T) {
			ai := &fakeTranslator{}
			h := setupTranslationStripe(t, ai, nil)
			owner, coach, _, id := translationReview(t, h, "en")
			waitForCalls(t, ai, 2)
			execSQLArgs(t, `TRUNCATE coaching_translation_attempts`)
			execSQLArgs(t, seed)
			before := ai.calls()
			if r := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", coach, translationResponseBody()); r.Code != http.StatusOK {
				t.Fatalf("response %d %s", r.Code, r.Body.String())
			}
			// 予算不可は生成権を解放して失敗（種類 budget）として記録される。API は呼ばれない。
			waitForCondition(t, "budget-denied items recorded", func() bool {
				return countItems(t, trReview, id, "response.%", trFailed) == 8
			})
			if ai.calls() != before {
				t.Fatalf("API called over budget")
			}
			if n := countItems(t, trReview, id, "response.%", trDone); n != 0 {
				t.Fatal("stored over budget")
			}
			if v, _ := getReviewTranslationView(t, h, "/v1/coaching/requests/"+id, owner); v.Response == nil || v.Response.GoodPointJa != nil {
				t.Fatalf("view %+v", v)
			}
		})
	}
}

// A9・5: 連絡先らしさによる drop は廃止した。競技の表記（@100%・@24.5・@200m・ID: 2）を含む訳もそのまま保存・表示する。
func TestCoachingTranslationKeepsCompetitionNotation(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslationStripe(t, ai, nil)
	owner, coach, _, id := translationReview(t, h, "en")
	waitForCalls(t, ai, 2)
	text := "全力は @100%、@24.5 m/s、@200m のレース、ID: 2 の選手を見てください"
	body := translationResponseBody()
	goodPoint := body["good_point"].(string)
	ai.mu.Lock()
	ai.override = func(p string) string {
		if translationSource(p) == goodPoint {
			return `{"text":"` + text + `"}`
		}
		return ""
	}
	ai.mu.Unlock()
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", coach, body); r.Code != http.StatusOK {
		t.Fatalf("response %d %s", r.Code, r.Body.String())
	}
	if got := waitForItem(t, trReview, id, "response.good_point", trDone); got.Translation != text || got.State != trDone {
		t.Fatalf("contact-like translation dropped %+v", got)
	}
	v, raw := getReviewTranslationView(t, h, "/v1/coaching/requests/"+id, owner)
	if v.Response == nil || v.Response.GoodPointJa == nil || *v.Response.GoodPointJa != text {
		t.Fatalf("view %s", raw)
	}
}

type consultationTranslationView struct {
	ID                 string  `json:"id"`
	Question           string  `json:"question"`
	QuestionEn         *string `json:"question_en"`
	AnswerJa           *string `json:"answer_ja"`
	ClarifyBodyEn      *string `json:"clarify_body_en"`
	ClarificationJa    *string `json:"clarification_ja"`
	QuestionEnState    string  `json:"question_en_translation_state"`
	AnswerJaState      string  `json:"answer_ja_translation_state"`
	ClarifyBodyEnState string  `json:"clarify_body_en_translation_state"`
	ClarificationState string  `json:"clarification_ja_translation_state"`
}

func consultationRoomTranslations(t *testing.T, h http.Handler, tok, path string) []consultationTranslationView {
	t.Helper()
	rec := doJSON(t, h, http.MethodGet, path, tok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("room %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Consultations []consultationTranslationView `json:"consultations"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out.Consultations
}

// A3・A10: 追加質問。下書きでは訳さず、送信で質問、回答・確認・補足でそれぞれを訳す。
// 確認（clarify_body）は選手、補足回答（clarification）はコーチが書く（実物の向き）。
func TestCoachingTranslationConsultation(t *testing.T) {
	ai := &fakeTranslator{}
	h := setupTranslationStripe(t, ai, nil)
	owner, coach, root := endedCashRoom(t, h)
	var coachID uuid.UUID
	queryRowArgs(t, `SELECT coach_id FROM coaching_contracts WHERE id=$1`, []any{root}, &coachID)
	setLocale(t, coachID, "en")
	path := "/v1/coaching/contracts/" + root + "/consultations"
	question := "大会前の調整で、流しは何本がいいですか"
	c := consultationDraft(t, h, owner, path, uuid.NewString(), question)
	if ai.calls() != 0 {
		t.Fatalf("draft called API %d", ai.calls())
	}
	submitted := doJSON(t, h, http.MethodPost, "/v1/coaching/consultations/"+c.ID+"/submit", owner, foreignCoachConsentBody(translationConsentBody(map[string]any{"guardian_permission": true})))
	// 書き込み応答は翻訳を待たない。自分の文の英訳は本人には出ない。
	if submitted.Code != http.StatusOK || strings.Contains(submitted.Body.String(), `"question_en":`+jsonText(fakeEnglishTranslation(question))) {
		t.Fatalf("submit %d %s", submitted.Code, submitted.Body.String())
	}
	waitForCalls(t, ai, 1)
	if code := payConsultation(t, h, c.ID, 1200); code != 200 {
		t.Fatalf("pay %d", code)
	}
	consultationAction(t, h, coach, c.ID, "accept", nil)
	answer := "Do 3 relaxed runs at submaximal effort."
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/consultations/"+c.ID+"/answer", coach, map[string]any{"body": answer}); r.Code != 200 {
		t.Fatalf("answer %d %s", r.Code, r.Body.String())
	}
	waitForCalls(t, ai, 2)
	clarify := "流しの距離も教えてください"
	consultationAction(t, h, owner, c.ID, "clarify", map[string]any{"body": clarify})
	clarification := "Each run should be about 100m."
	consultationAction(t, h, coach, c.ID, "clarification", map[string]any{"body": clarification})
	waitForCalls(t, ai, 4)
	for _, key := range []string{"question", "answer", "clarify_body", "clarification"} {
		waitForItem(t, trConsultation, c.ID, key, trDone)
	}
	if ai.calls() != 4 {
		t.Fatalf("calls %d, want 4", ai.calls())
	}
	for key, want := range map[string]string{
		"question":      fakeEnglishTranslation(question),
		"answer":        fakeJapaneseTranslation(answer),
		"clarify_body":  fakeEnglishTranslation(clarify),
		"clarification": fakeJapaneseTranslation(clarification),
	} {
		if got := storedItem(t, trConsultation, c.ID, key); got.Translation != want || got.State != trDone {
			t.Fatalf("item %s %+v", key, got)
		}
	}
	// A10: ルームの一覧では相手の文の訳だけが返る。自分の文・表示言語と合わない訳は出ない（本体 #1567）。
	rows := consultationRoomTranslations(t, h, owner, path)
	if len(rows) != 1 || rows[0].Question != question || rows[0].QuestionEn != nil || rows[0].QuestionEnState != "not_applicable" ||
		rows[0].AnswerJa == nil || rows[0].AnswerJaState != "ready" || rows[0].ClarifyBodyEn != nil ||
		rows[0].ClarificationJa == nil || *rows[0].ClarificationJa != fakeJapaneseTranslation(clarification) {
		t.Fatalf("owner room view %+v", rows)
	}
	rows = consultationRoomTranslations(t, h, coach, path)
	if len(rows) != 1 || rows[0].QuestionEn == nil || *rows[0].QuestionEn != fakeEnglishTranslation(question) ||
		rows[0].AnswerJa != nil || rows[0].ClarifyBodyEn == nil || rows[0].ClarificationJa != nil {
		t.Fatalf("coach room view %+v", rows)
	}
	// A11: 新しい訳はスキップされる。
	if rep := runBackfill(t, h, adminToken(t, h)); rep.Translated != 0 || rep.Skipped != 4 || rep.Failed != 0 || rep.None != 0 {
		t.Fatalf("backfill %+v", rep)
	}
	// 旧形式の訳（consultation_translations）には書き込まれず、行があっても表示に使われない。
	if n := legacyConsultationTranslationCount(t, c.ID); n != 0 {
		t.Fatalf("legacy consultation translations written %d", n)
	}
	seedLegacyConsultationTranslation(t, c.ID)
	for _, tok := range []string{owner, coach} {
		if r := doJSON(t, h, http.MethodGet, path, tok, nil); r.Code != 200 || strings.Contains(r.Body.String(), "LEGACY") {
			t.Fatalf("legacy translation read %d %s", r.Code, r.Body.String())
		}
	}
	if rows = consultationRoomTranslations(t, h, coach, path); len(rows) != 1 || rows[0].QuestionEn == nil || *rows[0].QuestionEn != fakeEnglishTranslation(question) {
		t.Fatalf("coach room view after legacy seed %+v", rows)
	}
}

type messageTranslationView struct {
	ID         string          `json:"id"`
	SenderRole string          `json:"sender_role"`
	Body       string          `json:"body"`
	BodyEn     *string         `json:"body_en"`
	BodyJa     *string         `json:"body_ja"`
	Menu       json.RawMessage `json:"menu"`
	MenuJa     json.RawMessage `json:"menu_ja"`
	BodyState  string          `json:"body_translation_state"`
	MenuState  string          `json:"menu_translation_state"`
}

func messageTranslations(t *testing.T, h http.Handler, tok, id string) ([]messageTranslationView, string) {
	t.Helper()
	rec := doJSON(t, h, http.MethodGet, "/v1/coaching/contracts/"+id+"/messages", tok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Messages []messageTranslationView `json:"messages"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out.Messages, rec.Body.String()
}

// A4・A10・A11: やりとり欄。選手と保護者の文は英訳、コーチの文とメニューは和訳。
func TestCoachingTranslationMessages(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslation(t, ai, nil)
	tc, tu, id := activeContract(t, h)
	var coachID uuid.UUID
	queryRowArgs(t, `SELECT coach_id FROM coaching_contracts WHERE id=$1`, []any{id}, &coachID)
	setLocale(t, coachID, "en")
	path := "/v1/coaching/contracts/" + id + "/messages"
	userBody := "今週は流しを5本やりました"
	rec := doJSON(t, h, http.MethodPost, path, tu, map[string]any{"body": userBody})
	// 送信応答は翻訳を待たない。自分の文の英訳は本人には出ない。
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"body_en":null`) || !strings.Contains(rec.Body.String(), `"body_ja":null`) {
		t.Fatalf("user send %d %s", rec.Code, rec.Body.String())
	}
	waitForCalls(t, ai, 1)
	menu := map[string]any{"title": "Week 1", "period": "12/1-12/7", "days": []map[string]any{{"day": "Mon", "content": "Strides 100m x5"}, {"day": "Wed", "content": "A-skip 3 sets"}, {"day": "Sat", "content": "Rest"}}}
	coachBody := "Here is your menu for week 1."
	if rec := doJSON(t, h, http.MethodPost, path, tc, map[string]any{"body": coachBody, "menu": menu}); rec.Code != http.StatusCreated {
		t.Fatalf("coach send %d %s", rec.Code, rec.Body.String())
	}
	// 選手の本文1件と、コーチの本文1件＋メニューの各欄（title・period・3日分の day/content）8件で10回。
	waitForCalls(t, ai, 10)
	waitForCondition(t, "message items stored", func() bool {
		var n int
		queryRowArgs(t, `SELECT count(*)::int FROM coaching_translation_items WHERE ref_type=$1 AND state=$2`, []any{trMessage, trDone}, &n)
		return n == 10
	})
	if ai.calls() != 10 {
		t.Fatalf("calls %d, want 10 (user body, coach body, menu fields)", ai.calls())
	}
	// 保護者の文（今の API では送れない既存の行）は backfill で英訳される。
	guardianBody := "保護者です。よろしくお願いします"
	execSQLArgs(t, `INSERT INTO coaching_messages (id, contract_id, sender_id, sender_role, body) VALUES ($1, $2, NULL, 'guardian', $3)`, uuid.New(), id, guardianBody)
	if rep := runBackfill(t, h, adminToken(t, h)); rep.Translated != 1 || rep.Skipped != 10 || rep.Failed != 0 || rep.None != 0 {
		t.Fatalf("backfill %+v", rep)
	}

	msgs, raw := messageTranslations(t, h, tu, id)
	if len(msgs) != 3 {
		t.Fatalf("messages %s", raw)
	}
	byRole := map[string]messageTranslationView{}
	for _, m := range msgs {
		byRole[m.SenderRole] = m
	}
	// 選手（ja）には自分の文・保護者の文の英訳は出ない（自分の文／表示言語と不一致）。
	if m := byRole["requester"]; m.Body != userBody || m.BodyEn != nil || m.BodyJa != nil || m.BodyState != "not_applicable" {
		t.Fatalf("requester message %+v", m)
	}
	if m := byRole["guardian"]; m.BodyEn != nil || m.BodyJa != nil || m.BodyState != "not_applicable" {
		t.Fatalf("guardian message %+v", m)
	}
	// コーチ（en）には選手・保護者の文の英訳が出て、自分の文の和訳・メニュー和訳は出ない。
	coachMsgs, coachRaw := messageTranslations(t, h, tc, id)
	coachByRole := map[string]messageTranslationView{}
	for _, m := range coachMsgs {
		coachByRole[m.SenderRole] = m
	}
	if m := coachByRole["requester"]; m.BodyEn == nil || *m.BodyEn != fakeEnglishTranslation(userBody) || m.BodyState != "ready" {
		t.Fatalf("coach view requester message %s", coachRaw)
	}
	if m := coachByRole["guardian"]; m.BodyEn == nil || *m.BodyEn != fakeEnglishTranslation(guardianBody) {
		t.Fatalf("coach view guardian message %s", coachRaw)
	}
	if m := coachByRole["coach"]; m.BodyJa != nil || string(m.MenuJa) != "null" || m.BodyState != "not_applicable" {
		t.Fatalf("coach view own message %s", coachRaw)
	}
	m := byRole["coach"]
	if m.BodyJa == nil || *m.BodyJa != fakeJapaneseTranslation(coachBody) || m.BodyEn != nil || len(m.MenuJa) == 0 || m.BodyState != "ready" || m.MenuState != "ready" {
		t.Fatalf("coach message %+v", m)
	}
	var menuJa struct {
		Title string `json:"title"`
		Days  []struct {
			Day     string `json:"day"`
			Content string `json:"content"`
		} `json:"days"`
	}
	_ = json.Unmarshal(m.MenuJa, &menuJa)
	if menuJa.Title != fakeJapaneseTranslation("Week 1") || len(menuJa.Days) != 3 || menuJa.Days[0].Day != fakeJapaneseTranslation("Mon") ||
		menuJa.Days[1].Content != fakeJapaneseTranslation("A-skip 3 sets") || menuJa.Days[2].Content != fakeJapaneseTranslation("Rest") {
		t.Fatalf("menu_ja %s", m.MenuJa)
	}
	// 本文の項目にも正しい source_hash を持つ行がある。
	if got := storedItem(t, trMessage, m.ID, "body"); got.SourceHash != sourceHash(coachBody) || got.Translation != fakeJapaneseTranslation(coachBody) {
		t.Fatalf("message body item %+v", got)
	}

	// 1項目の失敗で他の項目の訳を失わない。日「Thu」の訳だけ失敗しても、本文と他の欄は訳される（本体 #1565）。
	ai.mu.Lock()
	ai.override = func(p string) string {
		if translationSource(p) == "Thu" {
			return "not json"
		}
		return ""
	}
	ai.mu.Unlock()
	// やりとり欄の分次上限に当たらないよう、枠の経過を模す。
	execSQLArgs(t, `UPDATE coaching_translation_attempts SET attempted_at = now() - interval '2 minutes'`)
	menu2 := map[string]any{"title": "Week 2", "days": []map[string]any{{"day": "Thu", "content": "Tempo 400m"}, {"day": "Fri", "content": "Rest"}}}
	rec = doJSON(t, h, http.MethodPost, path, tc, map[string]any{"body": "次のメニューです", "menu": menu2})
	if rec.Code != http.StatusCreated {
		t.Fatalf("coach send 2 %d %s", rec.Code, rec.Body.String())
	}
	// 本文＋メニュー5項目のうち Thu の訳だけ失敗する。成功分は保存・表示される（本体 #1567 テスト10）。
	waitForCondition(t, "second menu items settled", func() bool {
		var done, failed int
		queryRowArgs(t, `SELECT count(*) FILTER (WHERE state='done')::int, count(*) FILTER (WHERE state='failed')::int
			FROM coaching_translation_items WHERE ref_type=$1 AND item_key LIKE 'menu.%'
			AND ref_id IN (SELECT id FROM coaching_messages WHERE contract_id=$2)`, []any{trMessage, id}, &done, &failed)
		return failed == 1 && done >= 12
	})
	msgs2, raw2 := messageTranslations(t, h, tu, id)
	var last messageTranslationView
	for _, m := range msgs2 {
		if m.SenderRole == "coach" {
			last = m // 並びは古い順。最後のコーチの文が2通目。
		}
	}
	var menuJa2 struct {
		Title string `json:"title"`
		Days  []struct {
			Day     string `json:"day"`
			Content string `json:"content"`
		} `json:"days"`
	}
	_ = json.Unmarshal(last.MenuJa, &menuJa2)
	if last.BodyJa == nil || *last.BodyJa != "日本語訳" || last.BodyState != "ready" {
		t.Fatalf("body_ja with one failed item %s", raw2)
	}
	if menuJa2.Title != fakeJapaneseTranslation("Week 2") || len(menuJa2.Days) != 2 || menuJa2.Days[0].Day != "Thu" || menuJa2.Days[1].Day != fakeJapaneseTranslation("Fri") {
		t.Fatalf("menu_ja with one failed item %s", last.MenuJa)
	}
	if last.MenuState != "failed" {
		t.Fatalf("menu state with one failed item %s", raw2)
	}
}

func TestCoachingTranslationLegacyMessageFallback(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslation(t, ai, nil)
	tc, tu, id := activeContract(t, h)
	var coachID uuid.UUID
	queryRowArgs(t, `SELECT coach_id FROM coaching_contracts WHERE id=$1`, []any{id}, &coachID)
	setLocale(t, coachID, "en")
	body := "今週は流しを5本やりました"
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/contracts/"+id+"/messages", tu, map[string]any{"body": body}); r.Code != http.StatusCreated {
		t.Fatalf("send %d %s", r.Code, r.Body.String())
	}
	waitForCalls(t, ai, 1)
	var messageID uuid.UUID
	queryRowArgs(t, `SELECT id FROM coaching_messages WHERE contract_id=$1 AND sender_role='requester'`, []any{id}, &messageID)
	execSQLArgs(t, `DELETE FROM coaching_translation_items WHERE ref_type=$1 AND ref_id=$2`, trMessage, messageID)
	execSQLArgs(t, `INSERT INTO coaching_message_translations (message_id, body_en, source_hash)
		VALUES ($1, 'LEGACY_BODY', $2)`, messageID, sourceHash(body, ""))

	// 選手本人の文の英訳はコーチ画面でだけ出る。
	msgs, raw := messageTranslations(t, h, tc, id)
	if len(msgs) != 1 || msgs[0].BodyEn == nil || *msgs[0].BodyEn != "LEGACY_BODY" || msgs[0].BodyState != "ready" {
		t.Fatalf("legacy message fallback %s", raw)
	}
	waitForItem(t, trMessage, messageID.String(), "body", trDone)
}

// A11: backfill は管理者だけが呼べる。1件失敗しても残りを続け、件数を返す。
func TestCoachingTranslationBackfill(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslation(t, ai, func(c *config.Config) { c.CoachingTranslationEnabled = true })
	tc, tu, id := activeContract(t, h)
	// まだ ja のコーチのうちに送る（訳は作られない）。
	for _, b := range []string{"一通目です", "二通目です", "三通目です"} {
		if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/contracts/"+id+"/messages", tu, map[string]any{"body": b}); rec.Code != http.StatusCreated {
			t.Fatalf("send %d", rec.Code)
		}
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/contracts/"+id+"/messages", tc, map[string]any{"body": "コーチの返信です"}); rec.Code != http.StatusCreated {
		t.Fatalf("coach send %d", rec.Code)
	}
	if ai.calls() != 0 {
		t.Fatal("ja coach translated")
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching-translations/backfill", tu, nil); rec.Code != http.StatusForbidden && rec.Code != http.StatusNotFound {
		t.Fatalf("non-admin backfill %d", rec.Code)
	}
	tadmin := adminToken(t, h)
	// ja のコーチのペアは対象外。
	if rep := runBackfill(t, h, tadmin); rep.Translated != 0 || rep.Skipped != 0 || rep.Failed != 0 || rep.None != 0 || ai.calls() != 0 {
		t.Fatalf("ja backfill %+v calls=%d", rep, ai.calls())
	}
	var coachID uuid.UUID
	queryRowArgs(t, `SELECT coach_id FROM coaching_contracts WHERE id=$1`, []any{id}, &coachID)
	setLocale(t, coachID, "en")
	// 2通目だけ失敗させる。残りは続けて処理される。
	ai.mu.Lock()
	ai.override = func(p string) string {
		if strings.Contains(p, "二通目です") {
			return "not json"
		}
		return ""
	}
	ai.mu.Unlock()
	if rep := runBackfill(t, h, tadmin); rep.Translated != 3 || rep.Skipped != 0 || rep.Failed != 1 || rep.None != 0 {
		t.Fatalf("backfill %+v", rep)
	}
	ai.mu.Lock()
	ai.override = nil
	ai.mu.Unlock()
	if rep := runBackfill(t, h, tadmin); rep.Translated != 1 || rep.Skipped != 3 || rep.Failed != 0 || rep.None != 0 {
		t.Fatalf("second backfill %+v", rep)
	}
	msgs, raw := messageTranslations(t, h, tc, id)
	for _, m := range msgs {
		if m.SenderRole == "requester" && m.BodyEn == nil {
			t.Fatalf("missing translation %s", raw)
		}
	}
	msgs, raw = messageTranslations(t, h, tu, id)
	for _, m := range msgs {
		if m.SenderRole == "coach" && m.BodyJa == nil {
			t.Fatalf("missing translation %s", raw)
		}
	}
}

// ---- 選手・コーチとも英語のペア（本体 #1897）----

// contractAthleteID は契約の選手側 ID を引く。
func contractAthleteID(t *testing.T, contractID string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	queryRowArgs(t, `SELECT requester_id FROM coaching_contracts WHERE id=$1`, []any{contractID}, &id)
	return id
}

// テスト1: en/en ペアの添削では生成が走らず、選手・コーチとも原文だけ・全項目 not_applicable。
func TestCoachingTranslationSkipsEnglishEnglishReview(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslationStripe(t, ai, nil)
	owner, coach, _, id := translationReviewLocales(t, h, "en", "en")
	body := englishResponseBody()
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", coach, body); r.Code != http.StatusOK {
		t.Fatalf("response %d %s", r.Code, r.Body.String())
	}
	time.Sleep(100 * time.Millisecond)
	if ai.calls() != 0 {
		t.Fatalf("en/en review called API %d times", ai.calls())
	}
	if n := storedItems(t, trReview, id); n != 0 {
		t.Fatalf("en/en review stored %d items", n)
	}
	for _, tc := range []struct{ path, tok string }{
		{"/v1/coaching/requests/" + id, owner},
		{"/v1/coach/requests/" + id, coach},
	} {
		v, raw := getReviewTranslationView(t, h, tc.path, tc.tok)
		if v.Question != translationQuestion || v.QuestionEn != nil || v.QuestionEnState != "not_applicable" ||
			v.SubjectDescriptionEn != nil || v.SubjectEnState != "not_applicable" ||
			v.InfoJa != nil || v.InfoJaState != "not_applicable" ||
			v.Response == nil || v.Response.GoodPoint != body["good_point"] ||
			v.Response.GoodPointJa != nil || v.Response.GoodPointJaState != "not_applicable" ||
			v.Response.FixPointsJa != nil || v.Response.FixPointsJaState != "not_applicable" ||
			v.Response.DrillJa != nil || v.Response.DrillJaState != "not_applicable" ||
			v.Response.HitokotoJa != nil || v.Response.CueJa != nil {
			t.Fatalf("en/en review view %s", raw)
		}
		if strings.Contains(raw, `"pending"`) || strings.Contains(raw, `"failed"`) {
			t.Fatalf("en/en review view has pending/failed state %s", raw)
		}
	}
	// backfill も対象にせず、件数にも数えない。
	if rep := runBackfill(t, h, adminToken(t, h)); rep.Translated != 0 || rep.Skipped != 0 || rep.Failed != 0 || rep.None != 0 || rep.Deferred != 0 || rep.Remaining != 0 || ai.calls() != 0 {
		t.Fatalf("backfill en/en review %+v calls=%d", rep, ai.calls())
	}
}

// テスト2: en/en ペアの追加質問でも両方向とも生成・表示しない。
func TestCoachingTranslationSkipsEnglishEnglishConsultation(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslationStripe(t, ai, nil)

	// 追加質問。
	owner, coach, root := endedCashRoom(t, h)
	var coachID uuid.UUID
	queryRowArgs(t, `SELECT coach_id FROM coaching_contracts WHERE id=$1`, []any{root}, &coachID)
	setLocale(t, coachID, "en")
	setLocale(t, contractAthleteID(t, root), "en")
	path := "/v1/coaching/contracts/" + root + "/consultations"
	question := "How many strides should I do before the meet?"
	c := consultationDraft(t, h, owner, path, uuid.NewString(), question)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/consultations/"+c.ID+"/submit", owner, foreignCoachConsentBody(translationConsentBody(map[string]any{"guardian_permission": true}))); rec.Code != http.StatusOK {
		t.Fatalf("submit %d %s", rec.Code, rec.Body.String())
	}
	if code := payConsultation(t, h, c.ID, 1200); code != 200 {
		t.Fatalf("pay %d", code)
	}
	consultationAction(t, h, coach, c.ID, "accept", nil)
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/consultations/"+c.ID+"/answer", coach, map[string]any{"body": "Do 3 relaxed runs."}); r.Code != 200 {
		t.Fatalf("answer %d %s", r.Code, r.Body.String())
	}
	consultationAction(t, h, owner, c.ID, "clarify", map[string]any{"body": "How long should each run be?"})
	consultationAction(t, h, coach, c.ID, "clarification", map[string]any{"body": "About 100m each."})
	time.Sleep(100 * time.Millisecond)
	if ai.calls() != 0 {
		t.Fatalf("en/en consultation called API %d times", ai.calls())
	}
	if n := storedItems(t, trConsultation, c.ID); n != 0 {
		t.Fatalf("en/en consultation stored %d items", n)
	}
	for _, tok := range []string{owner, coach} {
		rows := consultationRoomTranslations(t, h, tok, path)
		if len(rows) != 1 || rows[0].Question != question || rows[0].QuestionEn != nil || rows[0].QuestionEnState != "not_applicable" ||
			rows[0].AnswerJa != nil || rows[0].AnswerJaState != "not_applicable" ||
			rows[0].ClarifyBodyEn != nil || rows[0].ClarifyBodyEnState != "not_applicable" ||
			rows[0].ClarificationJa != nil || rows[0].ClarificationState != "not_applicable" {
			t.Fatalf("en/en consultation view %+v", rows)
		}
	}

	// backfill も対象にせず、件数にも数えない。
	if rep := runBackfill(t, h, adminToken(t, h)); rep.Translated != 0 || rep.Skipped != 0 || rep.Failed != 0 || rep.None != 0 || rep.Deferred != 0 || rep.Remaining != 0 || ai.calls() != 0 {
		t.Fatalf("backfill en/en consultation %+v calls=%d", rep, ai.calls())
	}
}

// テスト2: en/en ペアのやりとり欄（メニュー付き）でも両方向とも生成・表示しない。
func TestCoachingTranslationSkipsEnglishEnglishMessages(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslation(t, ai, nil)
	tc, tu, contractID := activeContract(t, h)
	var msgCoachID uuid.UUID
	queryRowArgs(t, `SELECT coach_id FROM coaching_contracts WHERE id=$1`, []any{contractID}, &msgCoachID)
	setLocale(t, msgCoachID, "en")
	setLocale(t, contractAthleteID(t, contractID), "en")
	msgPath := "/v1/coaching/contracts/" + contractID + "/messages"
	if rec := doJSON(t, h, http.MethodPost, msgPath, tu, map[string]any{"body": "I did 5 strides this week."}); rec.Code != http.StatusCreated {
		t.Fatalf("user send %d %s", rec.Code, rec.Body.String())
	}
	menu := map[string]any{"title": "Week 1", "period": "12/1-12/7", "days": []map[string]any{{"day": "Mon", "content": "Strides 100m x5"}, {"day": "Wed", "content": "Rest"}}}
	if rec := doJSON(t, h, http.MethodPost, msgPath, tc, map[string]any{"body": "Here is your menu.", "menu": menu}); rec.Code != http.StatusCreated {
		t.Fatalf("coach send %d %s", rec.Code, rec.Body.String())
	}
	time.Sleep(100 * time.Millisecond)
	if ai.calls() != 0 {
		t.Fatalf("en/en messages called API %d times", ai.calls())
	}
	var itemCount int
	queryRowArgs(t, `SELECT count(*)::int FROM coaching_translation_items WHERE ref_type=$1
		AND ref_id IN (SELECT id FROM coaching_messages WHERE contract_id=$2)`, []any{trMessage, contractID}, &itemCount)
	if itemCount != 0 {
		t.Fatalf("en/en messages stored %d items", itemCount)
	}
	for _, tok := range []string{tu, tc} {
		msgs, raw := messageTranslations(t, h, tok, contractID)
		if len(msgs) != 2 {
			t.Fatalf("en/en messages %s", raw)
		}
		for _, m := range msgs {
			if m.BodyEn != nil || m.BodyJa != nil || string(m.MenuJa) != "null" ||
				m.BodyState != "not_applicable" || m.MenuState != "not_applicable" {
				t.Fatalf("en/en message view %s", raw)
			}
		}
	}
	// backfill も対象にせず、件数にも数えない。
	if rep := runBackfill(t, h, adminToken(t, h)); rep.Translated != 0 || rep.Skipped != 0 || rep.Failed != 0 || rep.None != 0 || rep.Deferred != 0 || rep.Remaining != 0 || ai.calls() != 0 {
		t.Fatalf("backfill en/en messages %+v calls=%d", rep, ai.calls())
	}
}

// テスト3: 既存訳がある状態で選手側 locale が en になると表示・生成が止まり（データ保持）、
// ja に戻ると既存訳が再び表示され、未生成分は遅延再生成の対象になる。
func TestCoachingTranslationEnglishEnglishLocaleSwitch(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslation(t, ai, nil)
	tc, tu, id, _ := enContract(t, h)
	athleteID := contractAthleteID(t, id)
	userBody := "今週は流しを5本やりました"
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/contracts/"+id+"/messages", tu, map[string]any{"body": userBody}); rec.Code != http.StatusCreated {
		t.Fatalf("user send %d %s", rec.Code, rec.Body.String())
	}
	var firstID uuid.UUID
	queryRowArgs(t, `SELECT id FROM coaching_messages WHERE contract_id=$1 AND sender_role='requester'`, []any{id}, &firstID)
	waitForItem(t, trMessage, firstID.String(), "body", trDone)
	msgs, raw := messageTranslations(t, h, tc, id)
	if len(msgs) != 1 || msgs[0].BodyEn == nil || msgs[0].BodyState != "ready" {
		t.Fatalf("ja athlete coach view %s", raw)
	}

	// 選手側が en になると、既存訳も表示されず、新規生成もしない。データは残る。
	setLocale(t, athleteID, "en")
	msgs, raw = messageTranslations(t, h, tc, id)
	if len(msgs) != 1 || msgs[0].Body != userBody || msgs[0].BodyEn != nil || msgs[0].BodyState != "not_applicable" {
		t.Fatalf("en/en coach view should hide existing translation %s", raw)
	}
	if got := storedItem(t, trMessage, firstID.String(), "body"); got.State != trDone || got.Translation == "" {
		t.Fatalf("translation data must be kept %+v", got)
	}
	before := ai.calls()
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/contracts/"+id+"/messages", tu, map[string]any{"body": "I did strides again."}); rec.Code != http.StatusCreated {
		t.Fatalf("user send en %d", rec.Code)
	}
	coachMsgID := sendCoachMessage(t, h, tc, id, "Good work this week.")
	time.Sleep(100 * time.Millisecond)
	if ai.calls() != before {
		t.Fatalf("generation while en/en: calls %d -> %d", before, ai.calls())
	}
	if n := storedItems(t, trMessage, coachMsgID); n != 0 {
		t.Fatalf("en/en coach message stored %d items", n)
	}

	// ja に戻ると既存訳が再び表示され、未生成分は表示取得で遅延再生成される。
	setLocale(t, athleteID, "ja")
	msgs, raw = messageTranslations(t, h, tc, id)
	var first *messageTranslationView
	for i := range msgs {
		if msgs[i].ID == firstID.String() {
			first = &msgs[i]
		}
	}
	if first == nil || first.BodyEn == nil || first.BodyState != "ready" {
		t.Fatalf("back to ja coach view %s", raw)
	}
	waitForItem(t, trMessage, coachMsgID, "body", trDone)
	if m := lastCoachMessageView(t, h, tu, id); m.BodyJa == nil || m.BodyState != "ready" {
		t.Fatalf("lazy recovery after back to ja %+v", m)
	}
}

// テスト4: backfill は en/en ペアだけなら全件数0。ja 選手 × en コーチが混ざればそちらだけ生成する。
func TestCoachingTranslationBackfillSkipsEnglishEnglish(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslation(t, ai, nil)
	tc, tu, id, _ := enContract(t, h)
	setLocale(t, contractAthleteID(t, id), "en")
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/contracts/"+id+"/messages", tu, map[string]any{"body": "I did strides."}); rec.Code != http.StatusCreated {
		t.Fatalf("user send %d", rec.Code)
	}
	_ = sendCoachMessage(t, h, tc, id, "Keep it relaxed.")
	tadmin := adminToken(t, h)
	if rep := runBackfill(t, h, tadmin); rep.Translated != 0 || rep.Skipped != 0 || rep.Failed != 0 || rep.None != 0 || rep.Deferred != 0 || rep.Remaining != 0 || ai.calls() != 0 {
		t.Fatalf("backfill en/en only %+v calls=%d", rep, ai.calls())
	}

	// ja 選手 × en コーチのペアを混ぜる。コーチが ja のうちに送り、en にしてから backfill する。
	tc2, tu2, id2 := activeContract(t, h)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/contracts/"+id2+"/messages", tu2, map[string]any{"body": "流しをしました"}); rec.Code != http.StatusCreated {
		t.Fatalf("ja user send %d", rec.Code)
	}
	_ = tc2
	var coach2ID uuid.UUID
	queryRowArgs(t, `SELECT coach_id FROM coaching_contracts WHERE id=$1`, []any{id2}, &coach2ID)
	setLocale(t, coach2ID, "en")
	if rep := runBackfill(t, h, tadmin); rep.Translated != 1 || rep.Skipped != 0 || rep.Failed != 0 || rep.None != 0 || ai.calls() != 1 {
		t.Fatalf("backfill mixed %+v calls=%d", rep, ai.calls())
	}
}

// テスト5: 旧形式テーブルの訳があっても en/en ペアでは表示されない（review / message）。
func TestCoachingTranslationLegacyFallbackHiddenForEnglishEnglish(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslationStripe(t, ai, nil)
	owner, coach, _, id := translationReviewLocales(t, h, "en", "en")
	body := englishResponseBody()
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", coach, body); r.Code != http.StatusOK {
		t.Fatalf("response %d %s", r.Code, r.Body.String())
	}
	good := body["good_point"].(string)
	fixes := body["fix_points"].([]string)
	drill := body["drill"].(string)
	execSQLArgs(t, `INSERT INTO review_translations
		(request_id, good_point_ja, fix_points_ja, drill_ja, response_source_hash)
		VALUES ($1, 'LEGACY_GOOD', $2, 'LEGACY_DRILL', $3)`,
		id, fixes, sourceHash(good, strings.Join(fixes, "\x00"), drill))
	// 項目単位の既存訳があっても表示しない。
	execSQLArgs(t, `INSERT INTO coaching_translation_items (ref_type, ref_id, item_key, source_hash, translation, state, translation_version)
		VALUES ($1, $2, 'question', $3, 'LEGACY_ITEM', 'done', 4)`, trReview, id, sourceHash(translationQuestion))
	for _, tc := range []struct{ path, tok string }{
		{"/v1/coaching/requests/" + id, owner},
		{"/v1/coach/requests/" + id, coach},
	} {
		v, raw := getReviewTranslationView(t, h, tc.path, tc.tok)
		if v.QuestionEn != nil || v.QuestionEnState != "not_applicable" ||
			v.Response == nil || v.Response.GoodPointJa != nil || v.Response.DrillJa != nil || v.Response.FixPointsJa != nil ||
			strings.Contains(raw, "LEGACY") {
			t.Fatalf("en/en legacy review leaked %s", raw)
		}
	}

}

// テスト5: やりとり欄の旧形式テーブルの訳があっても en/en ペアでは表示されない。
func TestCoachingTranslationLegacyMessageFallbackHiddenForEnglishEnglish(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslation(t, ai, nil)
	tc, tu, contractID := activeContract(t, h)
	var msgCoachID uuid.UUID
	queryRowArgs(t, `SELECT coach_id FROM coaching_contracts WHERE id=$1`, []any{contractID}, &msgCoachID)
	setLocale(t, msgCoachID, "en")
	setLocale(t, contractAthleteID(t, contractID), "en")
	userBody := "I did 5 strides this week."
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/contracts/"+contractID+"/messages", tu, map[string]any{"body": userBody}); rec.Code != http.StatusCreated {
		t.Fatalf("user send %d", rec.Code)
	}
	var messageID uuid.UUID
	queryRowArgs(t, `SELECT id FROM coaching_messages WHERE contract_id=$1 AND sender_role='requester'`, []any{contractID}, &messageID)
	execSQLArgs(t, `INSERT INTO coaching_message_translations (message_id, body_en, source_hash)
		VALUES ($1, 'LEGACY_BODY', $2)`, messageID, sourceHash(userBody, ""))
	msgs, raw := messageTranslations(t, h, tc, contractID)
	if len(msgs) != 1 || msgs[0].BodyEn != nil || msgs[0].BodyState != "not_applicable" || strings.Contains(raw, "LEGACY") {
		t.Fatalf("en/en legacy message leaked %s", raw)
	}
	if ai.calls() != 0 {
		t.Fatalf("en/en legacy called API %d times", ai.calls())
	}
}

// テスト6: requester_id が null の追加質問は en/en ペアとみなさず、従来どおり翻訳が有効。
func TestCoachingTranslationConsultationNullRequester(t *testing.T) {
	ai := &fakeTranslator{}
	h := setupTranslationStripe(t, ai, nil)
	owner, coach, root := endedCashRoom(t, h)
	var coachID uuid.UUID
	queryRowArgs(t, `SELECT coach_id FROM coaching_contracts WHERE id=$1`, []any{root}, &coachID)
	setLocale(t, coachID, "en")
	path := "/v1/coaching/contracts/" + root + "/consultations"
	question := "大会前の調整で、流しは何本がいいですか"
	c := consultationDraft(t, h, owner, path, uuid.NewString(), question)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/consultations/"+c.ID+"/submit", owner, foreignCoachConsentBody(translationConsentBody(map[string]any{"guardian_permission": true}))); rec.Code != http.StatusOK {
		t.Fatalf("submit %d %s", rec.Code, rec.Body.String())
	}
	waitForCalls(t, ai, 1)
	waitForItem(t, trConsultation, c.ID, "question", trDone)
	if code := payConsultation(t, h, c.ID, 1200); code != 200 {
		t.Fatalf("pay %d", code)
	}
	consultationAction(t, h, coach, c.ID, "accept", nil)
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/consultations/"+c.ID+"/answer", coach, map[string]any{"body": "Do 3 relaxed runs."}); r.Code != 200 {
		t.Fatalf("answer %d %s", r.Code, r.Body.String())
	}
	waitForCalls(t, ai, 2)
	// requester を null にして訳を消すと、翻訳同意（#1955）の主体がいないため
	// backfill でも再生成されず、外部呼び出しも増えない（原文のみ）。
	execSQLArgs(t, `UPDATE coaching_consultations SET requester_id = NULL WHERE id = $1`, c.ID)
	execSQLArgs(t, `DELETE FROM coaching_translation_items WHERE ref_type=$1 AND ref_id=$2`, trConsultation, c.ID)
	callsBefore := ai.calls()
	if rep := runBackfill(t, h, adminToken(t, h)); rep.Translated != 0 || rep.Failed != 0 {
		t.Fatalf("backfill null requester %+v", rep)
	}
	if ai.calls() != callsBefore {
		t.Fatalf("null requester must not call translator: %d -> %d", callsBefore, ai.calls())
	}
	if got := storedItem(t, trConsultation, c.ID, "question"); got.Rows != 0 {
		t.Fatalf("null requester item %+v", got)
	}
}
