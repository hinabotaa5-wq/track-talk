package httpx

import "github.com/hinata/track-talk/apps/api/internal/commerce"

// withheldField は、項目単位の翻訳（コーチプロフィール・投稿）で
// 健康検知文を外部翻訳へ送らないための分割結果（#1955）。
type withheldField struct {
	segments []commerce.WithheldSegment
	// send は翻訳器へ渡してよい部分だけ（識別子マスキング済み）。
	send string
}

func splitWithheldField(src string) withheldField {
	segments := commerce.SplitWithheldSentences(src)
	return withheldField{segments: segments, send: commerce.TranslatableText(segments)}
}

// splice は訳文に検知文（原文）を戻す。全て検知された項目は原文のまま。
func (f withheldField) splice(translated string) string {
	if !commerce.HasWithheld(f.segments) {
		return translated
	}
	return commerce.SpliceWithheld(f.segments, translated)
}
