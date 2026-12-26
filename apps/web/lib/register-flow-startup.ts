// layout(サーバー)と lib/csp.ts から読むので、React のフックを使う
// components/register-flow.tsx とは分ける（#2559: CSP の hash 許可に入れるため）。
// 登録時の同意文書と、そこから辿れる法定表示・コーチ向け規約に限定する。
export const registerFlowLegalPaths = new Set([
  "/terms", "/guidelines", "/privacy",
  "/legal/us-terms", "/legal/us-privacy", "/legal/consumer-health-data-privacy",
  "/legal/commerce", "/legal/coach-terms", "/legal/coach-addendum", "/legal/coach-privacy",
]);

// 最初の描画前に html へ印を付ける起動スクリプト（layout の head で実行）。
// 静的 HTML では下部メニューが入っているため、登録フローでは CSS で最初から
// 隠し、JS 実行後に消える一瞬の表示をなくす（#2557）。対象パスは
// registerFlowLegalPaths から生成し、二重管理しない。印の付け外しは
// BottomNav が遷移のたびに同期する。
export const registerFlowStartupScript =
  `(function(){try{var p=${JSON.stringify([...registerFlowLegalPaths, "/login"])};` +
  `if(p.indexOf(location.pathname)>=0&&new URLSearchParams(location.search).get("from")==="register")` +
  `{document.documentElement.dataset.registerFlow="1"}}catch(e){}})();`;
