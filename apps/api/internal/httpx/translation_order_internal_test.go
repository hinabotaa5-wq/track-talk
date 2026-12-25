package httpx

import (
	"strings"
	"testing"
)

func TestOrderedTranslationPrivacy(t *testing.T) {
	for _, src := range []string{"フォームを見てください。膝が痛いです。スタートもお願いします。", "Check my form. My knee hurts a lot. Check the start."} {
		f := splitWithheldField(src)
		if len(f.inputs) != 2 || strings.Contains(strings.Join(f.inputs, ""), "膝") || strings.Contains(strings.Join(f.inputs, ""), "knee") {
			t.Fatalf("unexpected translation inputs %q", f.inputs)
		}
		f.outputs = []string{"A", "C"}
		if got := f.result(); !strings.HasPrefix(got, "A\n") || !strings.HasSuffix(got, "\nC") || !strings.Contains(got, f.runs[1].Text) {
			t.Fatalf("wrong order %q", got)
		}
		if withholdingVersion(src) == "" {
			t.Fatal("old cache accepted")
		}
	}
}

// 監査 T-1: 健康の文と普通の文が交互に並んでも、翻訳器を呼ぶ回数は maxTranslationRuns までに収まり、
// 健康の文は送らず、訳の中に原文のまま残る。
func TestTranslationRunsCapped(t *testing.T) {
	var src strings.Builder
	for i := 0; i < 10; i++ {
		src.WriteString("フォームを見てください。膝が痛いです。")
	}
	f := splitWithheldField(src.String())
	if len(f.inputs) != maxTranslationRuns {
		t.Fatalf("inputs = %d, want %d", len(f.inputs), maxTranslationRuns)
	}
	if strings.Contains(strings.Join(f.inputs, ""), "膝") {
		t.Fatalf("withheld text sent: %q", f.inputs)
	}
	if got := strings.Count(f.inputs[maxTranslationRuns-1], "フォームを見てください。"); got != 10-(maxTranslationRuns-1) {
		t.Fatalf("merged tail has %d sentences", got)
	}
	for range f.inputs {
		f.outputs = append(f.outputs, "T")
	}
	got := f.result()
	if strings.Count(got, "T") != maxTranslationRuns || strings.Count(got, "膝が痛いです。") != 10 {
		t.Fatalf("unexpected result %q", got)
	}
	if strings.Contains(got, "フォーム") {
		t.Fatalf("public text left untranslated %q", got)
	}
}

// 上限以内なら、従来どおりかたまりごとに訳して順番を保つ。
func TestTranslationRunsUnderCap(t *testing.T) {
	f := splitWithheldField("フォームを見てください。膝が痛いです。スタートもお願いします。")
	if len(f.inputs) != 2 {
		t.Fatalf("inputs = %d", len(f.inputs))
	}
}
