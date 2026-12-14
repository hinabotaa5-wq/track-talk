/** @vitest-environment jsdom */
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, expect, it, vi } from "vitest";
import type { ReactNode } from "react";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";
import { GuideView } from "./page-view";
vi.mock("next/link", () => ({ default: ({ href, children, className }: { href: string; children: ReactNode; className?: string }) => <a href={href} className={className}>{children}</a> }));
vi.mock("next/navigation", () => ({ useRouter: () => ({ push: vi.fn(), replace: vi.fn() }), usePathname: () => "/", useSearchParams: () => new URLSearchParams() }));

// 本体 #1499：継続プランは提供終了（契約0件）で前提が消えたため、利用ガイド「メモ」の段落から継続プラン共有の例外文（#879 で追加）を取り除く。
afterEach(() => setActiveLocale("ja"));

const JA_HEAD = "練習で感じたことは「感覚」に、競技会の結果は「記録」に残します。メモや記録の内容は本人だけが見られます。";
const JA_EXCEPTION = "ただし、継続プランの契約期間中は、選手が共有をやめていない感覚メモを担当コーチが見ることができます。";
const JA_REST = "自己ベストを更新した人数は、個人がわからない形で集計し、5人以上の種目だけログインした利用者に表示します。感覚メモを書くとビンに玉がたまり、練習の積み重ねを振り返れます。感覚と記録の両タブで同じカレンダーを使い、感覚メモは青、記録は黄色の印で表示します。日付を押すと、その日の感覚と記録をまとめて確認できます。記録は同じ日・種目でも1本ずつ残せます。ラウンドは任意の自由記入で、記録会などは空欄のまま保存できます。グラフは種目ごとに切り替えられ、「全種目」では各種目のグラフを小さく並べて表示します。グラフの点を押すと、その記録の日付が出ます。";
const EN_EXCEPTION = "However, during an Ongoing Plan contract, the coach in charge can see the sense notes you have not stopped sharing.";

function memoParagraph(html: string): string {
  const doc = new DOMParser().parseFromString(html, "text/html");
  const p = [...doc.querySelectorAll("p")].find((el) => (el.textContent ?? "").includes("Only you can see your notes and records.") || (el.textContent ?? "").includes("メモや記録の内容は本人だけが見られます。"));
  expect(p).toBeDefined();
  return p?.textContent ?? "";
}

it("日本語：例外文を取り除き、段落は従来文と残りの文だけになる", () => {
  setActiveLocale("ja");
  const para = memoParagraph(renderToStaticMarkup(<GuideView />));
  expect(para).toBe(JA_HEAD + JA_REST);
  expect(para).not.toContain(JA_EXCEPTION);
  expect(para).not.toContain("継続プラン");
});

it("英語：従来文は残り、例外文は含まれず、日本語は混ざらない", () => {
  installEnglish(en);
  setActiveLocale("en");
  const para = memoParagraph(renderToStaticMarkup(<GuideView />));
  expect(para).toContain("Only you can see your notes and records.");
  expect(para).not.toContain(EN_EXCEPTION);
  expect(para).not.toContain("Ongoing Plan");
  expect(para).not.toMatch(/[぀-ヿ一-鿿]/);
});

it("辞書：新しい段落キーが1件だけあり、旧い段落キーは無い", () => {
  const keys = Object.keys(en).filter((k) => k.includes("メモや記録の内容は本人だけが見られます。"));
  expect(keys).toEqual([JA_HEAD + JA_REST]);
  expect(en[keys[0]]).not.toContain(EN_EXCEPTION);
  expect(en[keys[0]]).toContain("Only you can see your notes and records. The number of people who set personal bests");
  expect(Object.keys(en)).not.toContain(JA_HEAD + JA_EXCEPTION + JA_REST);
});

// 本体 #1803：下部タブ数・フィードバックのボタン名を実画面に合わせる。
it("日本語：タブ数を固定せず、ボタン名「ご意見」を案内する", () => {
  setActiveLocale("ja");
  const text = renderToStaticMarkup(<GuideView />);
  expect(text).not.toContain("下の4つのタブ");
  expect(text).toContain("「ご意見」ボタンから開く「なんでも書いてね」");
});

it("英語：タブ数を固定せず、Feedback ボタンを案内し日本語は混ざらない", () => {
  installEnglish(en);
  setActiveLocale("en");
  const text = renderToStaticMarkup(<GuideView />);
  expect(text).not.toContain("four tabs");
  expect(text).toContain("&quot;Feedback&quot; button");
  expect(text).not.toMatch(/[぀-ヿ一-鿿]/);
});
