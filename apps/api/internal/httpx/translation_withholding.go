package httpx

import (
	"github.com/hinata/track-talk/apps/api/internal/commerce"
	"strings"
)

type withheldField struct {
	runs            []commerce.WithheldSegment
	inputs, outputs []string
}

func splitWithheldField(src string) withheldField {
	f := withheldField{runs: commerce.TranslationRuns(commerce.SplitWithheldSentences(src))}
	for _, run := range f.runs {
		if !run.Withheld && strings.TrimSpace(run.Text) != "" {
			f.inputs = append(f.inputs, commerce.TranslatableText([]commerce.WithheldSegment{run}))
		}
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
