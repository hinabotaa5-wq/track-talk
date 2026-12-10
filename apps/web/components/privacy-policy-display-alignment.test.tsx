import { renderToStaticMarkup } from "react-dom/server";
import { expect, it } from "vitest";
import { documentConsentVersions } from "@/lib/document-consent";
import CoachPrivacyPage from "@/app/legal/coach-privacy/page";
import { PrivacyPolicy } from "./privacy-policy";

// 本体 #1489：文書の表示を実態に合わせる。表示だけの是正で、版は上げず、再同意も発生させない（2026-12-10 運営者決定）。

it("T1・T5：プライバシーの表示日は版 privacy-2026-12-08 に合わせ、同意の版はどれも変えない", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  expect(html).toContain("最終更新日: 2026年12月8日");
  expect(documentConsentVersions).toEqual({ terms: "terms-2026-12-08b", guidelines: "guidelines-2026-12-05", privacy: "privacy-2026-12-08" });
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
  expect(documentConsentVersions).toEqual({ terms: "terms-2026-12-08b", guidelines: "guidelines-2026-12-05", privacy: "privacy-2026-12-08" });
});
