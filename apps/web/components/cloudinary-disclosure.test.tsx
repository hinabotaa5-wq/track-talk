import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, expect, it } from "vitest";
import UsTermsPage from "@/app/legal/us-terms/page";
import UsPrivacyPage from "@/app/legal/us-privacy/page";
import ChdppPage from "@/app/legal/consumer-health-data-privacy/page";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";
import { OverseasConsentNotice } from "./overseas-consent-notice";
import { PrivacyPolicy } from "./privacy-policy";

afterEach(() => setActiveLocale("ja"));

it("renders the updated transfer disclosure in Japanese and English", () => {
  const japanese = renderToStaticMarkup(<PrivacyPolicy />);
  expect(japanese).toContain("データ処理契約（DPA）を結んでいません");
  expect(japanese).toContain("署名付きリンクに有効期限はありません");
  expect(japanese).toContain("最大で60日程度");
  expect(japanese).toContain("動画を送信していません");

  installEnglish(en);
  setActiveLocale("en");
  for (const html of [renderToStaticMarkup(<PrivacyPolicy />), renderToStaticMarkup(<OverseasConsentNotice />)]) {
    expect(html).toContain("no data processing agreement (DPA)");
    expect(html).toContain("require notice of a data breach");
    expect(html).toContain("subcontractors (subprocessors)");
    expect(html).toContain("Signed playback links for private videos do not expire");
    expect(html).toContain("up to about 60 days");
    expect(html).toContain("does not send it videos");
    expect(html).toContain("before sending any videos");
  }
});

it.each([UsTermsPage, UsPrivacyPage, ChdppPage])("describes the current US video provider in %s", (Page) => {
  const html = renderToStaticMarkup(<Page />);
  expect(html).toContain("United States");
  expect(html).toContain("Cloudinary");
  expect(html).toContain("Free plan");
  expect(html).toContain("no data processing agreement");
  expect(html).toContain("Perception Point");
  expect(html).toContain("before sending");
});
