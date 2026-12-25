// 表示時だけ装飾記号を除く。React の文字列として描画し、リンクや HTML は解釈しない。
export function reviewPlainText(text = "") {
  return text.replace(/^[ \t]*#{1,6}[ \t]+/gm, "")
    .replace(/^[ \t]*\*[ \t]+/gm, "")
    .replace(/\*\*([^*\n]+)\*\*/g, "$1")
    .replace(/\*([^*\n]+)\*/g, "$1");
}
