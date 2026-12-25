package commerce

import "strings"

// Sentence-level withholding (#1955): a sentence in which ScanHealthText
// detects a health term is not sent to the external translator at all.
// Word-level masking left the surrounding context readable (G7-07), so the
// whole sentence stays in the original language and only the remaining
// sentences are translated, then spliced back in original order.
// This is minimization, not a guarantee: undetected paraphrases can still
// be sent, which the privacy disclosure states.

// WithheldSegment is one sentence-sized piece of the source text.
type WithheldSegment struct {
	Text     string
	Withheld bool // detected health sentence: never sent to the translator
}

// SplitWithheldSentences splits text into sentence segments (keeping the
// delimiters) and marks the segments that contain a detected health term.
func SplitWithheldSentences(text string) []WithheldSegment {
	var segments []WithheldSegment
	start := 0
	runes := []rune(text)
	flush := func(end int) {
		if end <= start {
			return
		}
		seg := string(runes[start:end])
		scan := ScanHealthText(seg)
		segments = append(segments, WithheldSegment{
			Text:     seg,
			Withheld: scan.RedCount+scan.YellowHits > 0,
		})
		start = end
	}
	for i, r := range runes {
		switch r {
		case '。', '！', '？', '!', '?', '\n':
			flush(i + 1)
		case '.':
			// Sentence-ending period only when followed by space/newline/end,
			// so decimals (11.20) and domains are not split.
			if i+1 >= len(runes) || runes[i+1] == ' ' || runes[i+1] == '\n' || runes[i+1] == '\t' {
				flush(i + 1)
			}
		}
	}
	flush(len(runes))
	return segments
}

// TranslatableText joins the segments that may be sent to the translator.
// Identifiers in those segments are still masked word-level as before.
func TranslatableText(segments []WithheldSegment) string {
	var b strings.Builder
	for _, seg := range segments {
		if seg.Withheld {
			continue
		}
		b.WriteString(ScanHealthText(seg.Text).MaskedText)
	}
	return b.String()
}

// HasWithheld reports whether any segment is withheld.
func HasWithheld(segments []WithheldSegment) bool {
	for _, seg := range segments {
		if seg.Withheld {
			return true
		}
	}
	return false
}

// AllWithheld reports whether no segment may be sent (translator must not
// be called at all; the original is displayed as-is).
func AllWithheld(segments []WithheldSegment) bool {
	for _, seg := range segments {
		if !seg.Withheld && strings.TrimSpace(seg.Text) != "" {
			return false
		}
	}
	return true
}

// TranslationRuns groups adjacent sentences with the same disclosure policy.
func TranslationRuns(segments []WithheldSegment) []WithheldSegment {
	var runs []WithheldSegment
	for _, seg := range segments {
		if len(runs) > 0 && runs[len(runs)-1].Withheld == seg.Withheld {
			runs[len(runs)-1].Text += seg.Text
		} else {
			runs = append(runs, seg)
		}
	}
	return runs
}

// SpliceWithheld consumes one result per nonempty public run, in order.
func SpliceWithheld(runs []WithheldSegment, translated []string) string {
	var out strings.Builder
	for _, run := range runs {
		text := run.Text
		if !run.Withheld && strings.TrimSpace(text) != "" {
			if len(translated) == 0 {
				return ""
			}
			text = translated[0]
			translated = translated[1:]
		}
		if out.Len() > 0 && !strings.HasSuffix(out.String(), "\n") && !strings.HasPrefix(text, "\n") {
			out.WriteByte('\n')
		}
		out.WriteString(text)
	}
	return out.String()
}
