/** @vitest-environment jsdom */
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, expect, it, vi } from "vitest";
import type { ReactNode } from "react";
import { EligibilityCardNotice, UsLegalConsentCheckboxes, usConsentBody } from "./us-legal-consent";
import { usLegalVersions } from "@/lib/us-legal";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";

afterEach(() => setActiveLocale("ja"));

vi.mock("next/link", () => ({
  default: ({ href, children, className }: { href: string; children: ReactNode; className?: string }) => (
    <a href={href} className={className}>{children}</a>
  ),
}));

it("US同意は規約・プライバシーとCHDPPの別々のチェックで、各文書へリンクする", () => {
  const html = renderToStaticMarkup(
    <UsLegalConsentCheckboxes
      termsPrivacyChecked={false}
      healthChecked={false}
      onTermsPrivacyChange={() => {}}
      onHealthChange={() => {}}
    />,
  );
  expect(html.match(/type="checkbox"/g)).toHaveLength(2);
  expect(html).toContain('href="/legal/us-terms"');
  expect(html).toContain('href="/legal/us-privacy"');
  expect(html).toContain('href="/legal/consumer-health-data-privacy"');
});

it("申込リクエストのUS同意欄は米国居住のときだけ版と言語を載せる", () => {
  expect(usConsentBody("JP", true, true, "ja")).toEqual({});
  expect(usConsentBody("US", true, false, "en")).toEqual({
    us_consent: true,
    us_health_consent: false,
    us_consent_versions: {
      terms: usLegalVersions.terms,
      privacy: usLegalVersions.privacy,
      consumerHealthData: usLegalVersions.consumerHealthData,
    },
    us_consent_language: "en",
  });
});

it("確認画面の対象・カード文言は居住国と表示言語で出し分ける", () => {
  // 日本語表示では日本向け文言を出さない（運営者決定 2026-12-15）。
  expect(renderToStaticMarkup(<EligibilityCardNotice country="JP" cashPayment />)).toBe("");
  installEnglish(en);
  setActiveLocale("en");
  const jpEn = renderToStaticMarkup(<EligibilityCardNotice country="JP" cashPayment />);
  expect(jpEn).toContain("Applications are open to residents of Japan.");
  expect(jpEn).toContain("Payment is by credit card issued in Japan only.");
  setActiveLocale("ja");
  const us = renderToStaticMarkup(<EligibilityCardNotice country="US" cashPayment />);
  expect(us).toContain("申込みは、米国（WA・CT・NV・AK・COの5州を除く45州とワシントンDC）に居住する方を対象とします。");
  expect(us).toContain("米国に居住する方は、発行国を問わずクレジットカードをご利用いただけます。");
  const usNoCash = renderToStaticMarkup(<EligibilityCardNotice country="US" cashPayment={false} />);
  expect(usNoCash).not.toContain("米国に居住する方は、発行国を問わずクレジットカードをご利用いただけます。");
});

it("居住国が分からないときは、英語表示で日米両方の対象・カード文言を出す（動画分析 2026-12-22 レーンF）", () => {
  // 日本語表示では今どおり出さない。
  expect(renderToStaticMarkup(<EligibilityCardNotice country="" cashPayment />)).toBe("");
  installEnglish(en);
  setActiveLocale("en");
  const unknown = renderToStaticMarkup(<EligibilityCardNotice country="" cashPayment />);
  expect(unknown).toContain("Applications are open to residents of Japan or the United States (the 45 states other than Washington, Connecticut, Nevada, Alaska and Colorado, and Washington, DC).");
  expect(unknown).toContain("Japan residents must pay with a credit card issued in Japan. US residents can pay by credit card regardless of its country of issue.");
  // 「日本居住者のみ」「日本発行カードのみ」とだけ読める文面は出さない。
  expect(unknown).not.toContain("Applications are open to residents of Japan.");
  expect(unknown).not.toContain("Payment is by credit card issued in Japan only.");
  const unknownNoCash = renderToStaticMarkup(<EligibilityCardNotice country="" cashPayment={false} />);
  expect(unknownNoCash).toContain("Applications are open to residents of Japan or the United States");
  expect(unknownNoCash).not.toContain("Japan residents must pay");
  // US 居住は英語表示でも米国向けのまま。
  const usEn = renderToStaticMarkup(<EligibilityCardNotice country="US" cashPayment />);
  expect(usEn).toContain("Applications are open to residents of the United States");
  expect(usEn).not.toContain("residents of Japan");
  setActiveLocale("ja");
});

it("健康データ同意は showHealthConsent=false で出さない（#1837）", () => {
  const html = renderToStaticMarkup(
    <UsLegalConsentCheckboxes
      termsPrivacyChecked={false}
      healthChecked={false}
      onTermsPrivacyChange={() => {}}
      onHealthChange={() => {}}
      showHealthConsent={false}
    />,
  );
  expect(html.match(/type="checkbox"/g)).toHaveLength(1);
  expect(html).toContain('href="/legal/us-terms"');
  expect(html).not.toContain('href="/legal/consumer-health-data-privacy"');
});
