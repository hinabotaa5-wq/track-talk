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

it("未申告・取得前・日本/米国以外の申告は英語表示でも日本のみと読める文面を出さない（レーンF）", () => {
  installEnglish(en);
  setActiveLocale("en");
  for (const country of ["", "GB"]) {
    const html = renderToStaticMarkup(<EligibilityCardNotice country={country} cashPayment />);
    expect(html).toContain("Applications are open to residents of Japan, or of the United States (45 states and Washington, DC, excluding WA, CT, NV, AK and CO).");
    expect(html).toContain("Japan residents must pay with a Japan-issued credit card.");
    expect(html).toContain("US residents can pay by credit card regardless of its country of issue.");
    expect(html).not.toContain("Applications are open to residents of Japan.");
    const noCash = renderToStaticMarkup(<EligibilityCardNotice country={country} cashPayment={false} />);
    expect(noCash).not.toContain("Japan-issued credit card");
  }
  // 日本語表示では未申告でも出さない（現行の扱いを変えない）。
  setActiveLocale("ja");
  expect(renderToStaticMarkup(<EligibilityCardNotice country="" cashPayment />)).toBe("");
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
