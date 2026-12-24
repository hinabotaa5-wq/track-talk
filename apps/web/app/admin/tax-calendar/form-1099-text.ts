// Form 1099 の義務の表示（本体 #2423）。API の form_1099_basis は内部向けの英文（関数名を含む）なので画面には出さず、
// 運営者が読む日本語の説明を出す。義務の有無そのものは API の form_1099_required に従う。
export function form1099Text(required: boolean): string {
  return required
    ? "あり"
    : "なし（米国に法人・子会社・支店がなく、今の形態では米国での事業活動もないため。米国に法人・子会社・支店を作ったときや、米国で継続して事業を行うようになったときは見直します）";
}
