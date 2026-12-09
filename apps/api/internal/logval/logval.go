// Package logval は、ログに渡す値から改行（CR／LF）を取り除く（本体 #1490）。
//
// ログは構造化ログ（slog）で、記録する値は ID や内部の名前などで改行を含まない想定だが、
// 外部（リクエスト・Webhook など）から来た値をそのまま渡すと、CodeQL の go/log-injection が
// 「ログに偽の行を差し込める」と指摘する。ログに渡す文字列はここを通し、改行だけを取り除く。
// 改行以外（日本語・記号・空白）は変えない。
package logval

import "strings"

// String は s から CR と LF を取り除いた文字列を返す。
// CodeQL は strings.ReplaceAll で "\r"・"\n" を置き換えた結果をサニタイズ済みとみなすので、その形で書く。
func String(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r", ""), "\n", "")
}

// Strings は各要素に String をかけた新しいスライスを返す。nil は nil のまま返す（ログの形を変えない）。
func Strings(values []string) []string {
	if values == nil {
		return nil
	}
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = String(v)
	}
	return out
}
