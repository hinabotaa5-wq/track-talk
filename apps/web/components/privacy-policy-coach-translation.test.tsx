import { renderToStaticMarkup } from "react-dom/server";
import { expect, it } from "vitest";
import { PrivacyPolicy } from "./privacy-policy";

// 項目15: コーチプロフィール翻訳の委託先を固定文面で追加し、最終更新日を実装日にする。
it("コーチプロフィールの翻訳の委託先と最終更新日", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  expect(html).toContain("Anthropic（Claude API。米国。米国）: コーチのプロフィールの英語表示のための翻訳。コーチが承認されたときと、承認後にプロフィールを変更したときに、名前・ひとこと・成績や指導経験・記録を送ります。送った内容は、AI の学習には使われません");
  // 表示日は版 privacy-2026-12-08 に合わせる（本体 #1489、M-027）。
  expect(html).toContain("最終更新日: 2026年12月17日");
  // 既存の Anthropic 2件は不変。
  expect(html).toContain("感覚メモのふりかえりの作成");
  expect(html).toContain("言語の異なるコーチとのやりとりの翻訳（第3条）");
});

it("adds video translation as its own processor list item", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  expect(html).toContain("<li>Anthropic（Claude API。米国。米国）: 過去のフィードの動画投稿の英語表示のための翻訳。コミュニティ機能を提供していた期間に動画投稿が作成・編集されたときに、タイトルと本文を送りました。現在は新規の動画投稿を受け付けていません。送った内容は、AI の学習には使われません。Anthropic は、受け取った内容と生成した内容を30日以内に削除します。ただし、Anthropic の自動の安全判定で問題があると判定された内容は、最長で2年間、その判定の記録は最長で7年間、Anthropic に保持されることがあります</li>");
});
