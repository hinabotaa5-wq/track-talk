package httpx

import (
	"github.com/hinata/track-talk/apps/api/internal/commerce"
	"strings"
)

type withheldField struct {
	runs            []commerce.WithheldSegment
	inputs, outputs []string
}

// maxTranslationRuns は、1項目を訳すときに翻訳器へ送るかたまりの上限（監査 T-1）。
// 健康の文と普通の文が交互に並ぶと、公開してよいかたまりごとに1回ずつ呼ぶため、
// 呼び出し回数が増えて全体の制限時間（投稿・コーチ紹介とも30秒）を超え、訳が保存されなくなる。
// 上限を超えた分は最後のかたまりにまとめて1回で送る（まとめた分の中の健康の文は、
// まとめた訳のあとに原文のまま並ぶ。健康の文を翻訳器へ送らないことは変わらない）。
const maxTranslationRuns = 4

func splitWithheldField(src string) withheldField {
	runs := commerce.TranslationRuns(commerce.SplitWithheldSentences(src))
	f := withheldField{runs: make([]commerce.WithheldSegment, 0, len(runs))}
	var tail []commerce.WithheldSegment
	tailRun := -1
	for _, run := range runs {
		if run.Withheld || strings.TrimSpace(run.Text) == "" {
			f.runs = append(f.runs, run)
			continue
		}
		if len(f.inputs) < maxTranslationRuns-1 {
			f.runs = append(f.runs, run)
			f.inputs = append(f.inputs, commerce.TranslatableText([]commerce.WithheldSegment{run}))
			continue
		}
		// 上限に達したら、以降の公開かたまりは最初の1つの位置にまとめる。
		tail = append(tail, run)
		if tailRun < 0 {
			tailRun = len(f.runs)
			f.runs = append(f.runs, run)
		}
	}
	if tailRun >= 0 {
		var merged strings.Builder
		for _, run := range tail {
			merged.WriteString(run.Text)
		}
		f.runs[tailRun].Text = merged.String()
		f.inputs = append(f.inputs, commerce.TranslatableText(tail))
	}
	return f
}
func (f withheldField) input(i int) string {
	if i >= len(f.inputs) {
		return ""
	}
	return f.inputs[i]
}
func (f withheldField) result() string { return commerce.SpliceWithheld(f.runs, f.outputs) }

// Only invalidate cached fields affected by sentence withholding.
func withholdingVersion(fields ...string) string {
	for _, field := range fields {
		if commerce.HasWithheld(commerce.SplitWithheldSentences(field)) {
			return "ordered-v2\x00"
		}
	}
	return ""
}
