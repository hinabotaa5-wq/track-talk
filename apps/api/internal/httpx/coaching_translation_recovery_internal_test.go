package httpx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/claude"
	"github.com/hinata/track-talk/apps/api/internal/db"
)

// 本体 #1567 の判定ロジック（予算・再試行・失敗分類・表示状態）の単体テスト。

func TestTranslationBudgetBoundaries(t *testing.T) {
	cases := []struct {
		name    string
		purpose translationPurpose
		counts  translationBudgetCounts
		want    bool
	}{
		{"priority under total", purposePriority, translationBudgetCounts{totalDay: 299, totalMinute: 29}, true},
		{"priority at daily total", purposePriority, translationBudgetCounts{totalDay: 300}, false},
		{"priority at minute total", purposePriority, translationBudgetCounts{totalMinute: 30}, false},
		{"priority uses reserve", purposePriority, translationBudgetCounts{totalDay: 250, totalMinute: 25}, true},
		{"chat at reserve boundary day", purposeChat, translationBudgetCounts{totalDay: 200}, false},
		{"chat just under reserve day", purposeChat, translationBudgetCounts{totalDay: 199, purposeDay: 10}, true},
		{"chat at reserve boundary minute", purposeChat, translationBudgetCounts{totalMinute: 20}, false},
		{"chat just under reserve minute", purposeChat, translationBudgetCounts{totalMinute: 19, purposeMinute: 1}, true},
		{"consultation at own daily cap", purposeConsultation, translationBudgetCounts{purposeDay: 100}, false},
		{"consultation just under own daily cap", purposeConsultation, translationBudgetCounts{purposeDay: 99}, true},
		{"consultation at own minute cap", purposeConsultation, translationBudgetCounts{purposeMinute: 10}, false},
		{"chat at own daily cap", purposeChat, translationBudgetCounts{purposeDay: 150}, false},
		{"chat at pair daily cap", purposeChat, translationBudgetCounts{pairDay: 60}, false},
		{"chat just under pair daily cap", purposeChat, translationBudgetCounts{pairDay: 59}, true},
		{"backfill at own daily cap", purposeBackfill, translationBudgetCounts{purposeDay: 60}, false},
		{"backfill at own minute cap", purposeBackfill, translationBudgetCounts{purposeMinute: 5}, false},
		{"backfill just under caps", purposeBackfill, translationBudgetCounts{purposeDay: 59, purposeMinute: 4}, true},
		{"backfill cannot invade reserve", purposeBackfill, translationBudgetCounts{totalDay: 200, purposeDay: 1}, false},
	}
	for _, tc := range cases {
		if got := translationBudgetAllowed(tc.purpose, tc.counts); got != tc.want {
			t.Errorf("%s: allowed=%t, want %t", tc.name, got, tc.want)
		}
	}
}

func TestTranslationRetryDelayAndPurpose(t *testing.T) {
	if !(translationRetryDelay(1) < translationRetryDelay(2) &&
		translationRetryDelay(2) < translationRetryDelay(3) &&
		translationRetryDelay(3) < translationRetryDelay(4)) {
		t.Fatal("retry delay must grow")
	}
	if translationMaxAttempts != 5 {
		t.Fatalf("max attempts %d", translationMaxAttempts)
	}
	for refKey, want := range map[[2]string]translationPurpose{
		{refTypeReview, "response.good_point"}:    purposePriority,
		{refTypeReview, "question"}:               purposePriority,
		{refTypeReview, "clarify_body"}:           purposeConsultation,
		{refTypeReview, "clarify_body@ja"}:        purposeConsultation,
		{refTypeReview, "response.good_point@en"}: purposePriority,
		{refTypeConsultation, "answer"}:           purposeConsultation,
		{refTypeMessage, "body"}:                  purposeChat,
		{refTypeMessage, "menu.title"}:            purposeChat,
	} {
		if got := purposeForUnit(refKey[0], refKey[1]); got != want {
			t.Errorf("purpose %v = %s, want %s", refKey, got, want)
		}
	}
}

func TestClassifyTranslationFailure(t *testing.T) {
	cases := map[error]failureKind{
		errTranslationBudget:      failureBudget,
		claude.ErrRateLimited:     failureRateLimit,
		context.DeadlineExceeded:  failureTimeout,
		errTranslationInvalidJSON: failureInvalidJSON,
		claude.ErrRefusal:         failureRefusal,
		claude.ErrTruncated:       failureTruncated,
		errTranslationValidation:  failureValidation,
		errors.New("boom"):        failureOther,
	}
	for err, want := range cases {
		if got := classifyTranslationFailure(err); got != want {
			t.Errorf("classify %v = %s, want %s", err, got, want)
		}
	}
	// parse / validate の失敗が種類に結びつくこと。
	if _, err := parseTextTranslation("not json"); classifyTranslationFailure(err) != failureInvalidJSON {
		t.Errorf("invalid json classified as %s", classifyTranslationFailure(err))
	}
	if err := validateCoachingTranslation(toJapanese, "Run 100m in 11.20", "日本語訳"); classifyTranslationFailure(err) != failureValidation {
		t.Errorf("validation classified as %s", classifyTranslationFailure(err))
	}
	if err := validateCoachingTranslation(toEnglish, "流し", "   "); classifyTranslationFailure(err) != failureValidation {
		t.Errorf("empty classified as %s", classifyTranslationFailure(err))
	}
}

func TestTranslationFailureLogHasNoSourceText(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	defer slog.SetDefault(old)
	w := translationWork{
		refType: refTypeMessage, refID: uuid.New(), purpose: purposeChat,
		unit: translationUnit{key: "body", source: "SECRET_SOURCE_TEXT"},
	}
	logTranslationFailure(w, failureTimeout, 0)
	out := buf.String()
	if strings.Contains(out, "SECRET_SOURCE_TEXT") {
		t.Fatalf("source text leaked into log: %s", out)
	}
	if !strings.Contains(out, `"kind":"timeout"`) || !strings.Contains(out, `"purpose":"chat"`) {
		t.Fatalf("kind/purpose missing for daily aggregation: %s", out)
	}
}

func TestDisplayStateFor(t *testing.T) {
	now := time.Now()
	// コーチ en×選手側 ja（既存方向）とコーチ ja×選手側 en（逆向き、本体 #1912）。
	ja := translationViewer{consent: true, locale: "ja", flagOn: true, pair: translationPair{coachLocale: "en", athleteLocale: "ja"}}
	en := translationViewer{consent: true, locale: "en", flagOn: true, pair: translationPair{coachLocale: "en", athleteLocale: "ja"}}
	jaCoachEnAthlete := translationViewer{consent: true, locale: "en", flagOn: true, pair: translationPair{coachLocale: "ja", athleteLocale: "en"}}
	jaCoachJaViewer := translationViewer{consent: true, locale: "ja", flagOn: true, pair: translationPair{coachLocale: "ja", athleteLocale: "en"}}
	coachUnit := translationUnit{key: "body", base: "body", dir: toJapanese, writer: writerCoach, source: "Run strides"}
	athleteUnit := translationUnit{key: "body", base: "body", dir: toEnglish, writer: writerAthlete, source: "流しをしました"}
	coachJaUnit := translationUnit{key: "body@en", base: "body", dir: toEnglish, writer: writerCoach, source: "流しをしましょう"}
	athleteEnUnit := translationUnit{key: "body@ja", base: "body", dir: toJapanese, writer: writerAthlete, source: "I did strides"}
	done := db.CoachingTranslationItem{
		SourceHash: itemSourceHash(coachUnit.source), State: itemStateDone,
		Translation: strPtr("流しをしましょう"), TranslationVersion: translationVersion,
	}
	stale := done
	stale.TranslationVersion = translationVersion - 1
	future := now.Add(time.Hour)
	failed := db.CoachingTranslationItem{
		SourceHash: itemSourceHash(coachUnit.source), State: itemStateFailed,
		AttemptCount: 1, NextRetryAt: &future, FailureKind: strPtr(string(failureTimeout)),
	}
	maxed := failed
	maxed.AttemptCount = translationMaxAttempts
	maxed.NextRetryAt = nil
	budgetFailed := failed
	budgetFailed.FailureKind = strPtr(string(failureBudget))
	generating := db.CoachingTranslationItem{SourceHash: itemSourceHash(coachUnit.source), State: itemStateGenerating}

	cases := []struct {
		name   string
		viewer translationViewer
		unit   translationUnit
		own    bool
		ex     db.CoachingTranslationItem
		ok     bool
		want   string
		show   bool
	}{
		{"ready", ja, coachUnit, false, done, true, displayReady, true},
		{"stale version still ready", ja, coachUnit, false, stale, true, displayReady, true},
		{"missing pending", ja, coachUnit, false, db.CoachingTranslationItem{}, false, displayPending, false},
		{"generating pending", ja, coachUnit, false, generating, true, displayPending, false},
		{"failed before retry", ja, coachUnit, false, failed, true, displayFailed, false},
		{"failed maxed", ja, coachUnit, false, maxed, true, displayFailed, false},
		{"budget failed is pending", ja, coachUnit, false, budgetFailed, true, displayPending, false},
		{"own not applicable", ja, coachUnit, true, done, true, displayNotApplicable, false},
		{"locale mismatch", en, coachUnit, false, done, true, displayNotApplicable, false},
		{"athlete text for en viewer", en, athleteUnit, false, db.CoachingTranslationItem{
			SourceHash: itemSourceHash(athleteUnit.source), State: itemStateDone,
			Translation: strPtr("I did strides"), TranslationVersion: translationVersion,
		}, true, displayReady, true},
		{"untranslated japanese done is pending", en, athleteUnit, false, db.CoachingTranslationItem{
			SourceHash: itemSourceHash(athleteUnit.source), State: itemStateDone,
			Translation: strPtr(athleteUnit.source), TranslationVersion: translationVersion,
		}, true, displayPending, false},
		{"untranslated english done is pending", ja, coachUnit, false, db.CoachingTranslationItem{
			SourceHash: itemSourceHash(coachUnit.source), State: itemStateDone,
			Translation: strPtr(coachUnit.source), TranslationVersion: translationVersion,
		}, true, displayPending, false},
		{"no consent hides existing", translationViewer{locale: "ja", flagOn: true, pair: translationPair{coachLocale: "en", athleteLocale: "ja"}}, coachUnit, false, done, true, displayNotApplicable, false},
		{"flag off hides existing", translationViewer{locale: "ja", flagOn: false, pair: translationPair{coachLocale: "en", athleteLocale: "ja"}}, coachUnit, false, done, true, displayNotApplicable, false},
		// 同言語ペア（ja/ja・en/en）は生成も表示もしない。管理者（locale ja）閲覧でも既存訳を出さない。
		{"ja/ja pair hides existing", translationViewer{locale: "ja", flagOn: true, pair: translationPair{coachLocale: "ja", athleteLocale: "ja"}}, coachUnit, false, done, true, displayNotApplicable, false},
		{"en/en pair hides existing for ja viewer", translationViewer{locale: "ja", flagOn: true, pair: translationPair{coachLocale: "en", athleteLocale: "en"}}, coachUnit, false, done, true, displayNotApplicable, false},
		{"en/en pair hides existing for en viewer", translationViewer{locale: "en", flagOn: true, pair: translationPair{coachLocale: "en", athleteLocale: "en"}}, athleteUnit, false, db.CoachingTranslationItem{
			SourceHash: itemSourceHash(athleteUnit.source), State: itemStateDone,
			Translation: strPtr("I did strides"), TranslationVersion: translationVersion,
		}, true, displayNotApplicable, false},
		{"en/en pair missing is not pending", translationViewer{locale: "en", flagOn: true, pair: translationPair{coachLocale: "en", athleteLocale: "en"}}, athleteUnit, false, db.CoachingTranslationItem{}, false, displayNotApplicable, false},
		{"coach locale unknown hides existing", translationViewer{locale: "ja", flagOn: true, pair: translationPair{athleteLocale: "ja"}}, coachUnit, false, done, true, displayNotApplicable, false},
		// 逆向き（コーチ ja×選手側 en、本体 #1912）：コーチの文は英訳を en 閲覧者へ、選手側の文は和訳を ja 閲覧者へ。
		{"ja coach text for en viewer", jaCoachEnAthlete, coachJaUnit, false, db.CoachingTranslationItem{
			SourceHash: itemSourceHash(coachJaUnit.source), State: itemStateDone,
			Translation: strPtr("Do strides"), TranslationVersion: translationVersion,
		}, true, displayReady, true},
		{"en athlete text for ja viewer", jaCoachJaViewer, athleteEnUnit, false, db.CoachingTranslationItem{
			SourceHash: itemSourceHash(athleteEnUnit.source), State: itemStateDone,
			Translation: strPtr("流しをしました"), TranslationVersion: translationVersion,
		}, true, displayReady, true},
		{"ja coach text missing is pending for en viewer", jaCoachEnAthlete, coachJaUnit, false, db.CoachingTranslationItem{}, false, displayPending, false},
		{"ja coach text own not applicable", jaCoachJaViewer, coachJaUnit, true, db.CoachingTranslationItem{
			SourceHash: itemSourceHash(coachJaUnit.source), State: itemStateDone,
			Translation: strPtr("Do strides"), TranslationVersion: translationVersion,
		}, true, displayNotApplicable, false},
	}
	for _, tc := range cases {
		state, show := tc.viewer.displayStateFor(tc.unit, tc.own, tc.ex, tc.ok, false, now)
		if state != tc.want || show != tc.show {
			t.Errorf("%s: state=%s show=%t, want %s/%t", tc.name, state, show, tc.want, tc.show)
		}
	}
	if got := aggregateDisplayState([]string{displayReady, displayFailed}); got != displayFailed {
		t.Errorf("aggregate ready+failed = %s", got)
	}
	if got := aggregateDisplayState([]string{displayReady, displayPending, displayFailed}); got != displayPending {
		t.Errorf("aggregate with pending = %s", got)
	}
	if got := aggregateDisplayState([]string{displayNotApplicable}); got != displayNotApplicable {
		t.Errorf("aggregate na = %s", got)
	}
}

func strPtr(s string) *string { return &s }

func TestGenerationEligible(t *testing.T) {
	now := time.Now()
	u := translationUnit{key: "body", dir: toJapanese, source: "Run"}
	future := now.Add(time.Hour)
	past := now.Add(-time.Hour)
	cases := []struct {
		name   string
		ex     db.CoachingTranslationItem
		ok     bool
		bypass bool
		want   bool
	}{
		{"missing", db.CoachingTranslationItem{}, false, false, true},
		{"done current", db.CoachingTranslationItem{SourceHash: itemSourceHash("Run"), State: itemStateDone, Translation: strPtr("走る"), TranslationVersion: translationVersion}, true, false, false},
		{"done stale", db.CoachingTranslationItem{SourceHash: itemSourceHash("Run"), State: itemStateDone, Translation: strPtr("走る"), TranslationVersion: 1}, true, false, true},
		{"done untranslated current", db.CoachingTranslationItem{SourceHash: itemSourceHash("Run"), State: itemStateDone, Translation: strPtr("Run"), TranslationVersion: translationVersion}, true, false, true},
		{"failed before retry", db.CoachingTranslationItem{SourceHash: itemSourceHash("Run"), State: itemStateFailed, AttemptCount: 1, NextRetryAt: &future}, true, false, false},
		{"failed before retry bypassed by backfill", db.CoachingTranslationItem{SourceHash: itemSourceHash("Run"), State: itemStateFailed, AttemptCount: 1, NextRetryAt: &future}, true, true, true},
		{"failed maxed even for backfill", db.CoachingTranslationItem{SourceHash: itemSourceHash("Run"), State: itemStateFailed, AttemptCount: translationMaxAttempts, NextRetryAt: &past}, true, true, false},
		{"generating not expired", db.CoachingTranslationItem{SourceHash: itemSourceHash("Run"), State: itemStateGenerating, ClaimExpiresAt: &future}, true, false, false},
		{"generating expired", db.CoachingTranslationItem{SourceHash: itemSourceHash("Run"), State: itemStateGenerating, ClaimExpiresAt: &past}, true, false, true},
		{"source changed", db.CoachingTranslationItem{SourceHash: itemSourceHash("Old"), State: itemStateGenerating, ClaimExpiresAt: &future}, true, false, true},
	}
	for _, tc := range cases {
		if got := generationEligible(u, tc.ex, tc.ok, now, tc.bypass); got != tc.want {
			t.Errorf("%s: eligible=%t, want %t", tc.name, got, tc.want)
		}
	}
}

// メニューは保存時に正規化（trim）されるため、項目のハッシュは正規化後の内容から計算される。
func TestMessageMenuHashUsesNormalizedContent(t *testing.T) {
	menu := planMenu{Title: " Week 1 ", Days: []planMenuDay{{Day: " Mon ", Content: " Strides "}}}
	if e := menu.normalize(); e != "" {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(menu)
	units := messageUnits(db.CoachingMessage{SenderRole: "coach", Body: "menu", Menu: raw}, translationPair{coachLocale: "en", athleteLocale: "ja"})
	byKey := unitsByKey(units)
	if got := byKey["menu.title"].source; got != "Week 1" {
		t.Fatalf("menu title source %q", got)
	}
	dayKey := arrayKeys("menu.day", []string{"Mon"})[0]
	if byKey[dayKey].source != "Mon" || itemSourceHash(byKey[dayKey].source) != itemSourceHash("Mon") {
		t.Fatalf("menu day unit %+v", byKey[dayKey])
	}
}
