package commerce

import (
	"strings"
	"testing"
)

// 文単位withholding（#1955）: 検知文は翻訳器入力に含まれない。
func TestSplitWithheldSentences(t *testing.T) {
	src := "スタートの姿勢を見てください。膝が痛いです。加速区間もお願いします。"
	segments := SplitWithheldSentences(src)
	if len(segments) != 3 {
		t.Fatalf("segments = %d (%+v)", len(segments), segments)
	}
	if segments[0].Withheld || !segments[1].Withheld || segments[2].Withheld {
		t.Fatalf("withheld flags = %+v", segments)
	}
	send := TranslatableText(segments)
	if strings.Contains(send, "膝") || strings.Contains(send, "痛い") {
		t.Fatalf("detected sentence leaked into translator input: %q", send)
	}
	out := SpliceWithheld(TranslationRuns(segments), []string{"Please check my start.", "Acceleration too."})
	if out != "Please check my start.\n膝が痛いです。\nAcceleration too." {
		t.Fatalf("withheld sentence not kept in original: %q", out)
	}
}

func TestSplitWithheldEnglishAndNewlines(t *testing.T) {
	src := "Please check my form.\nMy knee hurts a lot.\nTime was 11.20 seconds."
	segments := SplitWithheldSentences(src)
	send := TranslatableText(segments)
	if strings.Contains(send, "knee") || strings.Contains(send, "hurts") {
		t.Fatalf("detected sentence leaked: %q", send)
	}
	if !strings.Contains(send, "11.20") {
		t.Fatalf("decimal sentence should be translatable: %q", send)
	}
}

func TestAllWithheld(t *testing.T) {
	if !AllWithheld(SplitWithheldSentences("膝が痛いです。")) {
		t.Fatal("single detected sentence must be all-withheld")
	}
	if AllWithheld(SplitWithheldSentences("膝が痛いです。姿勢を見てください。")) {
		t.Fatal("mixed text must not be all-withheld")
	}
	if AllWithheld(SplitWithheldSentences("姿勢を見てください")) {
		t.Fatal("no-period clean text must not be all-withheld")
	}
}

func TestTranslationRunBoundaries(t *testing.T) {
	const hidden = "膝が痛いです。"
	const safe = "姿勢を見てください。"
	for _, tc := range []struct {
		src, want string
		outputs   []string
	}{
		{hidden, hidden, nil},
		{safe, "A", []string{"A"}},
		{hidden + safe, hidden + "\nA", []string{"A"}},
		{safe + hidden, "A\n" + hidden, []string{"A"}},
		{safe + safe + hidden + safe, "AB\n" + hidden + "\nC", []string{"AB", "C"}},
	} {
		runs := TranslationRuns(SplitWithheldSentences(tc.src))
		if got := SpliceWithheld(runs, tc.outputs); got != tc.want {
			t.Errorf("source %q: got %q, want %q", tc.src, got, tc.want)
		}
	}
}

func TestSplitWithheldAmbiguousPain(t *testing.T) {
	s := SplitWithheldSentences("もっと速く走っていたいです。膝がいたいです。")
	if len(s) != 2 || s[0].Withheld || !s[1].Withheld || TranslatableText(s) != "もっと速く走っていたいです。" {
		t.Fatal(s)
	}
}
