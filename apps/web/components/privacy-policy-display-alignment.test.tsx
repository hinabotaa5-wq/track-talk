import { renderToStaticMarkup } from "react-dom/server";
import { expect, it } from "vitest";
import { documentConsentVersions } from "@/lib/document-consent";
import CoachPrivacyPage from "@/app/legal/coach-privacy/page";
import { PrivacyPolicy } from "./privacy-policy";

// 本体 #1489：文書の表示を実態に合わせる。表示だけの是正で、版は上げず、再同意も発生させない（2026-12-10 運営者決定）。
// #1515：継続プランの感覚メモ共有文2か所の削除も同旨（行われていない取り扱いの記述の是正）で、版上げ・再同意なし。

it("T1・T5：プライバシーの表示日は版 privacy-2026-12-08 に合わせ、同意の版はどれも変えない", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  expect(html).toContain("最終更新日: 2026年12月10日");
  expect(documentConsentVersions).toEqual({ terms: "terms-2026-12-10b", guidelines: "guidelines-2026-12-05", privacy: "privacy-2026-12-10" });
});

it("T4（M-095）：プライバシー第3条は、海外コーチとのやりとりの開始の記述を残し、受付停止がありうる旨の注記を続ける（コーチ名は出さない）", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  expect(html).toContain("海外コーチとのやりとり（翻訳と委託費の送金）は、始めています。なお、コーチによっては、受付を停止している場合があります。");
  expect(html).not.toContain("Glenn");
  expect(html).not.toContain("Cravon");
});

it("T3（M-074）：コーチ向けプライバシー第6条は、翻訳（Anthropic、第5条と同じ呼び方）と Wise 送金を使っている実態に合わせる", () => {
  const html = renderToStaticMarkup(<CoachPrivacyPage />);
  expect(html).not.toContain("not used until the overseas coach program starts");
  expect(html).toContain("The overseas coach program has started. We use Anthropic for translation as described in section 5, and we send your fees by Wise transfer.");
  // 第5条の記述（Anthropic による翻訳）はそのまま。
  expect(html).toContain("We use Anthropic (Claude API, United States) for translation");
});

it("#1489 の追随：コーチ向けプライバシーの最終更新日は、本文を変えた 2026-12-10 に合わせる（英語ページの表記のまま。同意の版は変えない）", () => {
  const html = renderToStaticMarkup(<CoachPrivacyPage />);
  expect(html).toContain("Last updated: December 10, 2026");
  expect(html).not.toContain("December 6, 2026");
  expect(documentConsentVersions).toEqual({ terms: "terms-2026-12-10b", guidelines: "guidelines-2026-12-05", privacy: "privacy-2026-12-10" });
});

it("#1515：継続プランの感覚メモ共有文2か所は置かず、前後の文・表示日・同意版は変えない", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  // 第6条の句は無く、前後の文は残る。
  expect(html).not.toContain("ただし、継続プランの契約期間中は、選手が共有をやめていない感覚メモを担当コーチが見ることができます。");
  expect(html).toContain("感覚メモと競技会の記録は本人だけが見られます。");
  expect(html).toContain("種目ごとの自己ベストを更新した人数は、ログインした利用者に表示し、5人に満たない種目は表示しません。");
  // 第8条の末文は無く、直前の文で段落が終わる。
  expect(html).not.toContain("継続プランの契約期間中は、選手が共有している感覚メモ（契約開始の1ヶ月前から契約終了までのもので、選手がチェックを外したものを除きます）を担当コーチに提供します。");
  expect(html).toContain("その6個のメモを第7条の委託先の Anthropic へ送って作ります。");
  // 表示日と同意版は変えない（版上げ・再同意なし）。
  expect(html).toContain("最終更新日: 2026年12月10日");
  expect(documentConsentVersions).toEqual({ terms: "terms-2026-12-10b", guidelines: "guidelines-2026-12-05", privacy: "privacy-2026-12-10" });
});
