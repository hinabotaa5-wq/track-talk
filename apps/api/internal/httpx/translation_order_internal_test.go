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
