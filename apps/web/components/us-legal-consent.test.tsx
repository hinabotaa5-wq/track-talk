/** @vitest-environment jsdom */
import { renderToStaticMarkup } from "react-dom/server";
import { expect, it, vi } from "vitest";
import type { ReactNode } from "react";
import { EligibilityCardNotice, UsLegalConsentCheckboxes, usConsentBody } from "./us-legal-consent";
import { usLegalVersions } from "@/lib/us-legal";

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

it("確認画面の対象・カード文言は居住国で出し分ける", () => {
  const jp = renderToStaticMarkup(<EligibilityCardNotice country="JP" cashPayment />);
  expect(jp).toContain("申込みは、日本に居住する方を対象とします。");
  expect(jp).toContain("お支払いは日本で発行されたクレジットカードのみです。");
  const us = renderToStaticMarkup(<EligibilityCardNotice country="US" cashPayment />);
  expect(us).toContain("申込みは、米国（WA・CT・NV・AK・COの5州を除く45州とワシントンDC）に居住する方を対象とします。");
  expect(us).toContain("米国に居住する方は、発行国を問わずクレジットカードをご利用いただけます。");
  const usNoCash = renderToStaticMarkup(<EligibilityCardNotice country="US" cashPayment={false} />);
  expect(usNoCash).not.toContain("米国に居住する方は、発行国を問わずクレジットカードをご利用いただけます。");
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
