package httpx

import (
	"strings"
	"testing"
)

func TestCoachingTranslationPrompt(t *testing.T) {
	jaToEn := coachingTranslationPrompt(toEnglish, textTranslationFormat, "東京で走る", false)
	for _, want := range []string{
		coachingTranslationToEnglishIntro,
		"Preserve the meaning exactly.",
		"Pain and injury words:",
		"Glossary (Japanese -> English).",
		"スタート局面 -> start phase",
		"出だし [of a block start] -> first steps out of the blocks",
		coachingTranslationInjectionRule,
		textTranslationFormat,
	} {
		if !strings.Contains(jaToEn, want) {
			t.Fatalf("ja->en prompt missing %q:\n%s", want, jaToEn)
		}
	}
	if strings.Contains(jaToEn, "Heading glossary") {
		t.Fatalf("plain prompt has heading glossary:\n%s", jaToEn)
	}
	if order := []string{coachingTranslationToEnglishIntro, "Rules:", "Glossary (Japanese -> English).", textTranslationFormat, coachingTranslationInjectionRule, "<<<\n東京で走る\n>>>"}; !inOrder(jaToEn, order) {
		t.Fatalf("ja->en prompt order:\n%s", jaToEn)
	}

	enToJa := coachingTranslationPrompt(toJapanese, textTranslationFormat, "Run fast", true)
	for _, want := range []string{
		coachingTranslationToJapaneseIntro,
		"Translate \"@\" used for a pace or a percentage",
		"Glossary (English -> Japanese).",
		"maximum velocity phase / max velocity / max V / top speed -> 中間疾走局面",
		coachingHeadingGlossary,
	} {
		if !strings.Contains(enToJa, want) {
			t.Fatalf("en->ja prompt missing %q:\n%s", want, enToJa)
		}
	}
	if order := []string{coachingTranslationToJapaneseIntro, "Rules:", "Glossary (English -> Japanese).", "Heading glossary:", textTranslationFormat, coachingTranslationInjectionRule, "<<<\nRun fast\n>>>"}; !inOrder(enToJa, order) {
		t.Fatalf("en->ja prompt order:\n%s", enToJa)
	}
}

func inOrder(s string, parts []string) bool {
	offset := 0
	for _, part := range parts {
		i := strings.Index(s[offset:], part)
		if i < 0 {
			return false
		}
		offset += i + len(part)
	}
	return true
}

func TestValidateCoachingTranslation(t *testing.T) {
	tests := []struct {
		name, source, translation string
		dir                       translationDir
		wantErr                   bool
	}{
		{name: "exact source is allowed", source: "Run 5 reps", translation: "Run 5 reps", dir: toJapanese},
		{name: "signed wind mismatch", source: "風速+1.2、-0.3", translation: "wind +1.2、+0.3", dir: toEnglish, wantErr: true},
		{name: "signed wind match", source: "風速+1.2、-0.3", translation: "wind +1.2、-0.3", dir: toEnglish},
		{name: "decimal missing", source: "11秒20 12.5", translation: "11.20", dir: toEnglish, wantErr: true},
		{name: "time conversion", source: "11秒20 1分58秒3", translation: "11.20 1:58.3", dir: toEnglish},
		{name: "date and symbol", source: "1/12 3' 30\"", translation: "date 1/12, symbols 3' 30\"", dir: toEnglish},
		{name: "integer missing threshold", source: "1 2 3 4 5", translation: "1 2", dir: toEnglish, wantErr: true},
		{name: "integer missing below threshold", source: "1 2 3", translation: "1", dir: toEnglish},
		{name: "proper noun remains", source: "東京で走る", translation: "Run in 東京", dir: toEnglish},
		{name: "unexpected Japanese remains", source: "東京で走る", translation: "Run in 大阪", dir: toEnglish, wantErr: true},
		{name: "English residual", source: "Run fast tempo at 90 percent", translation: "これは run fast tempo at 90 percent", dir: toJapanese, wantErr: true},
		{name: "abbreviation and URL allowed", source: "RPE and https://example.com", translation: "RPEを確認してください。https://example.com", dir: toJapanese},
		{name: "contact added", source: "連絡してください", translation: "Please visit example.com", dir: toEnglish, wantErr: true},
		{name: "competition notation", source: "ペースは@24.5です", translation: "Pace is @24.5", dir: toEnglish},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateCoachingTranslation(tt.dir, tt.source, tt.translation)
			if (err != nil) != tt.wantErr {
				t.Fatalf("validate error=%v, wantErr=%v", err, tt.wantErr)
			}
		})
	}
}
