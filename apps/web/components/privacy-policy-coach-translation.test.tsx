import { renderToStaticMarkup } from "react-dom/server";
import { expect, it } from "vitest";
import { PrivacyPolicy } from "./privacy-policy";

// 項目15: コーチプロフィール翻訳の委託先を固定文面で追加し、最終更新日を実装日にする。
it("コーチプロフィールの翻訳の委託先と最終更新日", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  expect(html).toContain("OpenAI（OpenAI API。米国。米国）: コーチのプロフィールの英語表示のための翻訳。コーチが承認されたときと、承認後にプロフィールを変更したときに、名前・ひとこと・成績や指導経験・記録を送ります。OpenAI は、API で送られた内容を、運営者が明示的に許可しない限り AI の学習に使いません。運営者は許可していません。応答を OpenAI に保存させない設定で送ります。OpenAI は、不正利用の監視のため、受け取った内容と生成した内容を最長30日間保持することがあり、法令等で必要な場合はそれより長く保持することがあります");
  // 表示日は版 privacy-2026-12-08 に合わせる（本体 #1489、M-027）。
  expect(html).toContain("最終更新日: 2026年12月23日");
  // 感覚メモのふりかえりは Anthropic のまま、やりとりの翻訳は OpenAI（2026-12-23）。
  expect(html).toContain("<li>Anthropic（Claude API。米国。米国）: 感覚メモのふりかえりの作成");
  expect(html).toContain("<li>OpenAI（OpenAI API。米国。米国）: 言語の異なるコーチとのやりとりの翻訳（第3条）");
});

it("adds video translation as its own processor list item", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  expect(html).toContain("<li>Anthropic（Claude API。米国。米国）: 過去のフィードの動画投稿の英語表示のための翻訳。コミュニティ機能を提供していた期間に動画投稿が作成・編集されたときに、タイトルと本文を送りました。現在は新規の動画投稿を受け付けていません。送った内容は、AI の学習には使われません。Anthropic での保持は、上の感覚メモのふりかえりの項目と同じ扱いです</li>");
});

// 2026-12-23: 翻訳の委託先を OpenAI に変更。翻訳の記述に Anthropic 固有の例外保持（2年・7年）を残さず、
// 感覚メモのふりかえり（Anthropic）の記述は残す。ZDR を得ているとは書かない。
it("翻訳の記述は OpenAI 前提で、Anthropic の2年・7年は感覚メモの項目にだけ残る", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  const items = [...html.matchAll(/<li>([^<]*)<\/li>/g)].map((m) => m[1]);
  const translation = items.filter((t) => t.includes("翻訳"));
  expect(translation.length).toBeGreaterThan(0);
  for (const t of translation) {
    expect(t).not.toContain("最長で2年間");
    expect(t).not.toContain("最長で7年間");
  }
  const sense = items.find((t) => t.startsWith("Anthropic（Claude API。米国。米国）: 感覚メモのふりかえりの作成"));
  expect(sense).toContain("最長で2年間");
  expect(html).toContain("翻訳は OpenAI（OpenAI API）に委託し、翻訳のために文章を送ります。");
  expect(html).toContain("健康情報が含まれる文章が翻訳のために OpenAI へ送られることがあります。");
  expect(html).not.toContain("Zero Data Retention");
  expect(html).not.toContain("翻訳は Anthropic（Claude API）に委託し、");
});
