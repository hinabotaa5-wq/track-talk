/** @vitest-environment jsdom */
import { renderToStaticMarkup } from "react-dom/server";
import { expect, it, vi } from "vitest";
import type { ReactNode } from "react";
import {
  coachAddendumSections,
  consumerHealthDataSections,
  promotionalEmailFooter,
  promotionalPostalAddress,
  usConsentLogRecord,
  usLegalVersions,
  usPrivacySections,
  usTermsSections,
} from "./us-legal";
import UsTermsPage from "@/app/legal/us-terms/page";
import UsPrivacyPage from "@/app/legal/us-privacy/page";

vi.mock("next/link", () => ({
  default: ({
    href,
    children,
    className,
  }: {
    href: string;
    children: ReactNode;
    className?: string;
  }) => (
    <a href={href} className={className}>
      {children}
    </a>
  ),
}));

const termsText = usTermsSections
  .map((s) => `${s.title}\n${s.body.join("\n")}`)
  .join("\n");
const allText = [
  ...usTermsSections,
  ...usPrivacySections,
  ...consumerHealthDataSections,
  ...coachAddendumSections,
]
  .map((s) => `${s.title}\n${s.body.join("\n")}`)
  .join("\n");

it("規約に非専属・辞退自由・客観基準と通知弁明・返金条件・48時間起算・医療免責・年齢要件が入る", () => {
  expect(termsText).toContain("non-exclusive");
  expect(termsText).toContain("decline any individual request freely and without penalty");
  expect(termsText).toContain("switch acceptance on or off at any time");
  expect(termsText).toContain("only when the coach's price has been approved (with the coach's profile complete)");
  expect(termsText).toContain("Registration of a payout account is not a condition of public listing");
  expect(allText).toContain("Registration of a payout account is not a condition of being shown publicly");
  expect(allText).not.toContain("payout account has been registered");
  expect(termsText).toContain("featured listing order is the order designated by the Operator");
  expect(termsText).toContain("coach replies once within seven days of that question");
  expect(termsText).toContain("must not, without a time limit, arrange the same coaching outside TrackTalk");
  expect(termsText).toContain("notice of the reason and an opportunity to respond");
  expect(termsText).toContain("cancel from the request screen before the coach starts work, for a full refund");
  expect(termsText).toContain("refunded in full");
  // #1891: health-information check rejects the application for rewrite,
  // showing the field and detected wording.
  expect(termsText).toContain("health-information check");
  expect(termsText).toContain("the application is not accepted");
  expect(termsText).toContain("please revise that part and apply again");
  expect(termsText).not.toContain("automatically refunded");
  expect(termsText).toContain("within 48 hours from that moment");
  expect(termsText).toContain("not a medical diagnosis");
  expect(termsText).toContain("19 in Alabama and Nebraska");
  expect(termsText).toContain("21 in Mississippi");
  expect(termsText).toContain("we do not retain your date of birth itself");
  // 確定決定: coach-set pricing, $5 floor, premium five videos, coupon, tax.
  expect(termsText).toContain("minimum price is $5");
  expect(termsText).toContain("total of up to five videos");
  expect(termsText).toContain("one 20% OFF coupon with no minimum purchase or discount cap");
  expect(termsText).toContain("including the $20 minimum");
  expect(termsText).toContain("six calendar months");
});

it("仲裁条項・クラスアクション放棄が入っていない", () => {
  expect(termsText).toContain("no arbitration clause and no class-action waiver");
  expect(allText.toLowerCase()).not.toContain("binding arbitration");
  expect(allText.toLowerCase()).not.toContain("waive your right to a jury");
  expect(allText.toLowerCase()).not.toContain("waive any right to participate in a class");
});

it("CHDPPが別リンクで表示される", () => {
  const privacyHtml = renderToStaticMarkup(<UsPrivacyPage />);
  expect(privacyHtml).toContain('href="/legal/consumer-health-data-privacy"');
  expect(privacyHtml).toContain("Consumer Health Data Privacy Policy");
  const termsHtml = renderToStaticMarkup(<UsTermsPage />);
  expect(termsHtml).toContain('href="/legal/consumer-health-data-privacy"');
  expect(termsHtml).toContain('href="/legal/us-privacy"');
  expect(termsHtml).toContain(usLegalVersions.terms);
});

it("販促メールの物理的郵便住所が日本の事業住所で表示される", () => {
  expect(promotionalPostalAddress).toContain("Tokyo, Japan");
  const footer = promotionalEmailFooter("https://example.com/unsubscribe");
  expect(footer).toContain(promotionalPostalAddress);
  expect(footer).toContain("Unsubscribe: https://example.com/unsubscribe");
  expect(footer.toLowerCase()).not.toContain("p.o. box");
});

it("同意ログに規約版・言語が記録される", () => {
  expect(usConsentLogRecord("terms", "en")).toEqual({
    kind: "us_terms",
    version: usLegalVersions.terms,
    language: "en",
    judgmentResult: "consented",
  });
  expect(usConsentLogRecord("consumerHealthData", "ja").version).toBe(
    usLegalVersions.consumerHealthData,
  );
  expect(usConsentLogRecord("privacy", "en").language).toBe("en");
});

it("米国プライバシーに display name・継続プラン規定がなく委託先が実態と合う", () => {
  expect(allText).not.toContain("display name");
  expect(allText).not.toContain("existing ongoing");
  for (const name of ["OpenAI", "Umami", "Cloudflare Turnstile", "Have I Been Pwned", "Wise", "Gmail"]) {
    expect(allText).toContain(name);
  }
  expect(allText).toContain("If we send promotional email");
  expect(allText).toContain("PostHog (product analytics, not on coaching screens)");
  expect(allText).toContain("only the utm_source, utm_medium, and utm_campaign advertising parameters in the page address, when present");
  expect(allText).toContain("except that Umami records only those three UTM parameters from the /coaching page address itself");
  expect(allText).toContain("nothing from coaching sub-pages or other coaching screens");
})

it("米国向け文面は販売停止5州（WA・CT・NV・AK・CO）を明記し、PA・WV を停止州として書かない", () => {
  const terms = JSON.stringify(usTermsSections);
  const privacy = JSON.stringify(usPrivacySections);
  for (const name of ["Washington", "Connecticut", "Nevada", "Alaska", "Colorado"]) {
    expect(terms).toContain(name);
  }
  expect(terms).toContain("other 45 states and Washington, DC");
  expect(privacy).toContain("currently suspended");
  for (const text of [terms, privacy, JSON.stringify(consumerHealthDataSections)]) {
    expect(text).not.toMatch(/Pennsylvania|West Virginia/);
  }
});

it("条番号に9Aがなく、文章保持の段落は保持の条（第10条）にあり、販売停止州への案内に保持理由が付く（#1841）", () => {
  expect(termsText).not.toContain("9A.");
  expect(termsText).toContain("10. Video retention");
  expect(termsText).toContain("15. Changes, transitional provision, and contact");
  const eligibility = usTermsSections.find((sec) => sec.title.startsWith("3."))!;
  expect(eligibility.body.join("\n")).not.toContain("We keep review questions");
  const retentionSec = usTermsSections.find((sec) => sec.title.startsWith("10."))!;
  expect(retentionSec.body.join("\n")).toContain("We keep review questions");
  expect(termsText).toContain("5. Delivery, video storage, and the 48-hour period");
  expect(termsText).toContain("How your videos are stored and delivered:");
  expect(termsText).toContain("kept available for disclosure under applicable law");
});

it("変更時の同意は通知＋継続利用方式で、再同意を求める文面が残っていない（#1864）", () => {
  const terms = JSON.stringify(usTermsSections);
  const privacy = JSON.stringify(usPrivacySections);
  expect(terms).toContain("through an announcement in the service");
  expect(terms).toContain("deemed to have agreed to the revised terms");
  expect(privacy).toContain("8. Changes to this policy");
  expect(privacy).toContain("deemed to have agreed to the revised policy");
  for (const text of [terms, privacy]) {
    expect(text).not.toContain("ask for your consent again");
    expect(text).not.toContain("consent screen will be shown");
  }
});

it("US文書4点すべてに英語版が正式・優先する条項があり版が上がっている", () => {
  for (const sections of [usTermsSections, usPrivacySections, consumerHealthDataSections, coachAddendumSections]) {
    const text = sections.map((s) => `${s.title}\n${s.body.join("\n")}`).join("\n");
    expect(text).toContain("This English version is the official version");
    expect(text).toContain("this English version prevails");
  }
  expect(usLegalVersions).toEqual({
    terms: "us-terms-2026-12-23",
    privacy: "us-privacy-2026-12-23",
    consumerHealthData: "chdpp-2026-12-23",
    coachAddendum: "coach-addendum-2026-12-17",
  });
});

it("CHDPPの同意の形は実装（単一チェック）に合い、追加条項の支払期限は完了30日目との早い方", () => {
  const chdpp = JSON.stringify(consumerHealthDataSections);
  expect(chdpp).toContain("single checkbox");
  expect(chdpp).not.toContain("separate checkboxes");
  expect(chdpp).not.toContain("valid for one year");
  const addendum = JSON.stringify(coachAddendumSections);
  expect(addendum).toContain("earlier of the 15th of the month following completion and the 30th day after completion");
});

it("#2103: 米国版に責任上限・間接損害除外・例外・現状有姿・分離可能性と州法留保がある", () => {
  const liability = usTermsSections.find((sec) => sec.title.startsWith("12."))!;
  const text = liability.body.join("\n");
  expect(liability.title).toContain("Liability limits");
  expect(text).toContain("capped at the list price of that order");
  expect(text).toContain("before any coupon, referral, or other discount is applied, excluding sales tax");
  expect(text).toContain("paid nothing under a free or fully discounted order, the cap remains the pre-discount list price");
  expect(text).toContain("does not become zero");
  expect(text).toContain("denominated in the currency of that order's list price, without currency conversion");
  expect(text).toContain("All claims arising from the same order are aggregated");
  expect(text).toContain("not aggregated across orders");
  expect(text).toContain("one billing period is one unit");
  expect(text).toContain("not liable for indirect or consequential damages, or for lost profits");
  expect(text).toContain("Neither the cap nor the exclusion");
  expect(text).toContain("(a) death or personal injury");
  expect(text).toContain("(b) damages caused by the Operator's willful misconduct or gross negligence");
  expect(text).toContain("statutory damages under privacy laws such as the CCPA");
  expect(text).toContain("liability that cannot be limited by law, including claims under state consumer protection law");
  expect(text).toContain("Attorneys' fees are within the cap in principle");
  expect(text).toContain("Ordinary-negligence damages arising from a data breach that are not a statutory claim are within the cap");
  expect(text).toContain("do not limit the Operator's duties under law to give notice of a breach, report to authorities, or respond to access or deletion requests");
  expect(text).toContain("does not reduce any refund obligation");
  expect(text).toContain("may not recover both a refund and damages for the same loss");
  expect(text).toContain('"as is" and "as available"');
  expect(text).toContain("does not guarantee that the service will always be available without interruption");
  const severability = usTermsSections.find((sec) => sec.title.startsWith("14."))!;
  expect(severability.body.join("\n")).toContain("the remaining provisions remain in full effect");
  expect(severability.body.join("\n")).toContain("Some states do not allow the exclusion or limitation of certain damages or liability");
  // 全面免責にはしない。仲裁・集団訴訟放棄も追加しない（§13 の現行形を維持）。
  expect(termsText).not.toContain("bears no responsibility whatsoever");
  expect(termsText).not.toContain("not liable for any damages whatsoever");
  expect(termsText).toContain("13. Disputes: no arbitration");
  expect(termsText).toContain("no arbitration clause and no class-action waiver");
});

it("#2103: 米国版§2に助言実施の自己責任があり、§15に効力発生日と経過措置・旧版の内容がある", () => {
  const service = usTermsSections.find((sec) => sec.title.startsWith("2."))!;
  const s2 = service.body.join("\n");
  expect(s2).toContain("Whether to put any advice in an answer into practice is for you to decide based on your own physical condition and judgment.");
  expect(s2).toContain("stop training and consult a medical professional");
  expect(s2).toContain("the guardian must decide whether the advice is put into practice and supervise the training");
  const changes = usTermsSections.find((sec) => sec.title.startsWith("15."))!;
  const s15 = changes.body.join("\n");
  expect(s15).toContain("take effect at 12:00 a.m. Japan time on January 18, 2027");
  expect(s15).toContain("different from the last updated date (December 20, 2026)");
  expect(s15).toContain("governed by the version in effect at the time of purchase (us-terms-2026-12-17b)");
  expect(s15).toContain("do not apply retroactively");
  expect(s15).toContain("there was no monetary cap, no exclusion of indirect or consequential damages or lost profits");
  expect(s15).toContain("billing periods that begin on or after the effective date");
  expect(s15).toContain("Even if the consent log records this version");
  const eligibility = usTermsSections.find((sec) => sec.title.startsWith("3."))!;
  expect(eligibility.body.join("\n")).toContain("requests to a coach residing outside Japan are available only to buyers who are confirmed to be at least 18 years old");
  expect(eligibility.body.join("\n")).toContain("A minor may not place such an order even with a guardian's permission.");
  expect(s15).toContain("Transitional provision for the December 21, 2026 revision (age condition for coaches residing outside Japan)");
  expect(s15).toContain("no purchase by a minor from such a coach has been established");
  const html = renderToStaticMarkup(<UsTermsPage />);
  expect(html).toContain("Last updated: December 23, 2026");
  expect(html).toContain("take effect on January 18, 2027 (Japan time)");
  expect(usLegalVersions.terms).toBe("us-terms-2026-12-23");
  // 本文を変えていない文書の版は上げない。
  expect(usLegalVersions.privacy).toBe("us-privacy-2026-12-23");
  expect(usLegalVersions.consumerHealthData).toBe("chdpp-2026-12-23");
  expect(usLegalVersions.coachAddendum).toBe("coach-addendum-2026-12-17");
});

// 2026-12-23: 翻訳の委託先を OpenAI に変更。US 規約・プライバシー・CHDPP の翻訳の記述から Anthropic 固有の
// 例外保持（2年・7年）を外し、OpenAI の学習不使用・不正利用監視の最長30日保持を書く。ZDR とは書かない。
it("US 文書の翻訳の記述は OpenAI 前提で、Anthropic の2年・7年を残さない", () => {
  const docs = [usTermsSections, usPrivacySections, consumerHealthDataSections].map((d) => d.map((sec) => sec.body.join("\n")).join("\n"));
  for (const text of docs) {
    expect(text).not.toContain("up to two years");
    expect(text).not.toContain("up to seven years");
    expect(text).not.toContain("sent to Anthropic");
    expect(text).not.toContain("Zero Data Retention");
  }
  const [terms, privacy, chdpp] = docs;
  expect(terms).toContain("the text may be sent to OpenAI (OpenAI API, United States) for translation");
  expect(privacy).toContain("OpenAI (translation of coaching text;");
  expect(privacy).toContain("up to 30 days to monitor for abuse, and longer where required by law");
  expect(chdpp).toContain("OpenAI does not use content sent through its API to train its models unless we opt in");
});
