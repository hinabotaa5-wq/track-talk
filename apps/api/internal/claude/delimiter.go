package claude

import "strings"

// プロンプトでは、利用者の本文を "<<<" と ">>>" の行で囲んで渡す。
// 本文に同じ並びがあると区切りを閉じたり開き直したりできてしまうので、
// 埋め込む前に EscapeDelimiters を通す。

// EscapeDelimiters は、本文中で '<' または '>' が3つ以上続く箇所を、その文字ごと全角の '＜'・'＞' に置き換える。
// 2つまでの並び（"<3"、"->>" など）や、区切りを含まない本文はそのまま返す。
// 置き換え後の文字列には、半角の "<<<" と ">>>" が残らない。
func EscapeDelimiters(s string) string {
	if !strings.Contains(s, "<<<") && !strings.Contains(s, ">>>") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 8)
	for i := 0; i < len(s); {
		c := s[i]
		if c != '<' && c != '>' {
			b.WriteByte(c)
			i++
			continue
		}
		j := i
		for j < len(s) && s[j] == c {
			j++
		}
		if j-i < 3 {
			b.WriteString(s[i:j])
		} else {
			wide := "＜"
			if c == '>' {
				wide = "＞"
			}
			b.WriteString(strings.Repeat(wide, j-i))
		}
		i = j
	}
	return b.String()
}
