/** @vitest-environment jsdom */
import { renderToStaticMarkup } from "react-dom/server";
import { expect, it, vi } from "vitest";
import type { ReactNode } from "react";
import { showsBackButton } from "@/components/bottom-nav";
import { operatorName, supportEmail } from "@/lib/operator";
import CoachTermsPage, { coachTermsVersion } from "./page";
vi.mock("next/link", () => ({ default: ({ href, children, className }: { href: string; children: ReactNode; className?: string }) => <a href={href} className={className}>{children}</a> }));

it("海外コーチの業務委託条件：決定済みの金額・支払・相殺・為替・期間を英語で示し、個別事項は work order に回す", () => {
  const html = renderToStaticMarkup(<CoachTermsPage />);
  expect(html).toContain('lang="en"');
  // 価格申請制（#1126 運営者決定 2026-12-01）：固定の標準額（$100／$50）と選手価格（¥20,000／¥10,000）は第2条に書かない。
  expect(html).not.toContain("$100 per package");
  expect(html).not.toContain("the tax-inclusive athlete price is ¥20,000");
  expect(html).not.toContain("$300 per athlete per month");
  expect(html).not.toContain("¥60,000");
  expect(html).not.toContain("cap of 20 videos");
  expect(html).not.toContain("$50 per completed review");
  expect(html).not.toContain("the tax-inclusive athlete price is ¥10,000");
  expect(html).not.toContain("$10 per completed review");
  expect(html).not.toContain("¥16,500 per athlete per month");
  expect(html).not.toContain("75% of the tax-inclusive athlete price of ¥22,000");
  expect(html).not.toContain("$12 per completed review");
  expect(html).toContain("(a) premium packages — the athlete submits up to five training and race videos in total, with a note on what they want the Coach to look at for each video; the Coach writes a separate response for each video");
  expect(html).toContain("within 48 hours from the time the paid request is shown in the Coach");
  expect(html).toContain("the 48-hour period runs from the athlete");
  expect(html).not.toContain("up to 6");
  expect(html).not.toContain("Prices are set and charged in yen");
  expect(html).not.toContain("up to 10");
  expect(html).not.toContain("36 hours");
  expect(html).not.toContain("no set cap");
  expect(html).not.toContain("up to about 28 videos");
  expect(html).toContain("15th day of the month following the month");
  expect(html).toContain("30th day after the date of completion");
  expect(html).toContain("no minimum payout and no carry-over");
  expect(html).toContain("TrackTalk bears the Wise transfer fees");
  expect(html).toContain("in the currency the Coach applied in");
  expect(html).not.toContain("¥158.5");
  expect(html).toContain("Amounts the Coach disputes are excluded from offset");
  expect(html).toContain("absorbed by TrackTalk");
  expect(html).toContain("no payment is conditional on a form the Coach cannot truthfully complete");
  expect(html).toContain("the date the order was agreed");
  expect(html).toContain("the payment deadline or the mechanism by which it is determined");
  expect(html).toContain(`These Terms are issued by Hinata Nakakubo (<span lang="ja">${operatorName}</span>), the operator of TrackTalk`);
  expect(html).toContain('href="/legal/coach-addendum"');
  expect(html).toContain('href="/legal/coach-privacy"');
  expect(html).toContain("11. Athlete data.");
  expect(html).toContain("solely to perform the Services");
  expect(html).toContain("TrackTalk is the seller of the coaching services to athletes");
  expect(html).toContain("solely on TrackTalk");
  expect(html).toContain("social-media posts");
  expect(html).toContain("without undue delay");
  expect(html).toContain("12. Responsibility and liability between the parties.");
  expect(html).toContain("Clause 12(b) does not affect clause 5");
  expect(html).toContain("13. Governing law and jurisdiction.");
  expect(html).toContain("Tokyo District Court shall have exclusive jurisdiction");
  expect(html.replace(/<[^>]*>/g, "").replace(operatorName, "")).not.toMatch(/\[|placeholder|TODO|[ぁ-んァ-ン一-龯]/);
  expect(showsBackButton("/legal/coach-terms")).toBe(true);
});

it("発注サービスだけに規約を適用し、料金はコーチの提案を work order で確定する（標準額なし）", () => {
  const container = document.createElement("div");
  container.innerHTML = renderToStaticMarkup(<CoachTermsPage />);
  const text = container.textContent ?? "";
  expect(text).toContain("The Coach provides only the services confirmed in an individual work order. Paragraphs (a) and (b) describe the services available under these Terms; neither paragraph obliges the Coach to provide, or TrackTalk to order, the other type of service, and a service type not stated in a work order is not part of that engagement.");
  // 報酬率（#2316 X-02、2026-12-23 運営者決定）：単発は割引前の価格の70%、プレミアムは work order の率。
  expect(text).toContain("The price for each review or premium package is set by the Coach through a price application in the currency the Coach applied in (the applied currency), approved by TrackTalk, and confirmed in the individual work order before the Coach starts work. The Coach's fee is determined from that price (before any coupon or referral discount) in the applied currency: for a single review, the fee is 70% of the price; for a premium package, the fee is the rate stated in the individual work order for that package, applied to the price. TrackTalk confirms the premium rate with the Coach and records it before the Coach accepts premium packages; the single-review rate of 70% is not applied to premium packages automatically. These rules apply in the same way to orders from customers residing in Japan and to orders from customers residing in the United States. There is no standard price, and the Coach may propose a different price for future work orders. Fees may be revised only by mutual agreement, and any revision applies only to services ordered after the revision is agreed (for a premium package, to packages ordered after the revision is agreed).");
  // 標準額を定める旧文は残さない（#1126 T2）。
  expect(text).not.toContain("standard fees");
  expect(text).not.toContain("instead of the standard fee");
  expect(text).not.toContain("The amounts in (a) and (b)");
  expect(text).not.toContain("may be revised only for future months by mutual agreement");
  expect(text).not.toContain("revised weekly");
  expect(text).not.toContain("(a) Premium package: $100 per package");
  expect(text).not.toContain("(b) Single review: $50 per completed review");
  expect(text).toContain("single video reviews in TrackTalk's fixed format.");
  expect(text).not.toContain("The fee is denominated in US dollars.");
});

it("実施国・居住国（米国に限定しない）、為替提案の効力、単発を含む終了と相殺先を確定文面で表示する", () => {
  const container = document.createElement("div");
  container.innerHTML = renderToStaticMarkup(<CoachTermsPage />);
  const text = container.textContent ?? "";
  // 居住地・受給資格は米国に限定しない（#1126 運営者決定 2026-12-01）。
  expect(text).toContain("The Coach is a resident of the country stated in the individual work order and is legally able to receive coaching fees in that country, and performs all services online from that country.");
  expect(text).toContain("The Coach declares that they are not a current student athlete and that the Coach is a resident of the country stated in the individual work order and is legally able to receive coaching fees in that country.");
  expect(text).not.toContain("from the state in the United States");
  expect(text).not.toContain("legally able to receive coaching fees in the United States");
  // 税務条項（W-9 の言及）は居住地の限定ではないので変えない。
  expect(text).toContain("any Form W-9 request is limited to a Coach who is eligible to provide it");
  expect(text).not.toContain("The Coach performs all services online from the United States.");
  expect(text).toContain("TrackTalk receives the services and deliverables in the designated workspace for each assignment within the TrackTalk app. Any in-person services in Japan require prior written agreement, as they may change the tax treatment of the related fees.");
  expect(text).toContain("Prices are set, approved, and charged in the currency the Coach applied in, and fees are determined in that currency; they are not set or charged in yen as a matter of course, and no fixed conversion rate determines the price or the fee.");
  expect(text).not.toContain("USD/JPY");
  expect(text).toContain("The Coach may end this engagement at any time, with effect for future work orders.");
  expect(text).toContain("An engagement already confirmed in a work order — for a premium package, a package already ordered; for a single review, a review already ordered — is completed and paid as above, unless the work order states otherwise.");
  expect(text).not.toContain("for future months; months already started");
  expect(text).not.toContain("a month already started");
  expect(text).toContain("The amount so determined — capped at the Coach's fee attributable to the undelivered services — may be offset against fees later payable to the Coach (including fees for later single reviews); any excess carries forward as a negative balance on the same basis.");
  expect(text).not.toContain("next month's fees");
});

it("export と表示の版を更新する", () => {
  expect(coachTermsVersion).toBe("2026-12-23c");
  const html = renderToStaticMarkup(<CoachTermsPage />);
  expect(html).toContain("Version: 2026-12-23");
  // #2137: コーチは18歳以上、招待コード発行時に確認する。
  expect(html).toContain("The Coach must be at least 18 years old (or the age of majority in the Coach&#x27;s place of residence, if higher). TrackTalk confirms this when issuing the invitation code for coach registration.");
});

it("clause 5: operator bears dispute fees (#1594)", () => {
  const html = renderToStaticMarkup(<CoachTermsPage />);
  expect(html).toContain("TrackTalk (the operator) bears any card-network dispute (chargeback) fees; such fees are not deducted from the Coach&#x27;s fees and are not charged to the athlete.");
});

// 本体 #1597 T2：child safety 条項。
it("#1597 T2: child safety 条項の趣旨が読み取れ、無条件の匿名可がない", () => {
  const html = renderToStaticMarkup(<CoachTermsPage />);
  for (const phrase of [
    "14. Child safety",
    "must not investigate, must not contact the parent or anyone who may be involved, and must not promise the athlete secrecy",
    "report directly to the competent authorities and notify TrackTalk in parallel, without waiting for TrackTalk",
    "give the request ID (not the athlete",
    "must not attach files",
    "does not discharge any legal duty the Coach personally has",
    "stop viewing immediately and must not download, screenshot, save, or forward",
    "NCMEC CyberTipline (report.cybertip.org)",
    "United Kingdom must report to the police and the Internet Watch Foundation",
    "only the request ID and the time",
    "will not penalise the Coach for a good-faith report",
    "This is TrackTalk",
    "not a guarantee about how any authority will treat a report",
    "depends on the law where the Coach lives and on the Coach",
    "is not a material failure to perform under clause 5",
  ]) expect(html).toContain(phrase);
  expect(html).not.toContain("You may report anonymously");
  expect(html).not.toContain("anonymous reporting is available");
});

// 本体 #1650 T4：停止・終了の事由と手続、特集基準、価格提案への回答期限。
it("#1650 T4: clause 8/9 に基準と通知・弁明手続が出る", () => {
  const html = renderToStaticMarkup(<CoachTermsPage />);
  for (const phrase of [
    "Declining requests, pausing availability, or the content of a fee proposal does not affect the Coach",
    "featured listing, listing order, or continuation of the engagement",
    "TrackTalk may suspend the Coach",
    "only on one of the following grounds",
    "falsifying career history, records, or qualifications",
    "soliciting direct transactions, without a time limit, with people met through TrackTalk or exchanging private contact details",
    "is not a ground for suspension or ending",
    "may suspend the Coach",
    "without prior notice",
    "may object within 14 days of that notice",
    "allow a 7-day period for the Coach to respond before deciding on suspension or ending",
    "A coach is shown publicly, including on the featured page, only when",
    "Registration of a payout account is not a condition of being shown publicly",
    "The featured listing order is the order designated by TrackTalk",
    "The number of declined requests, acceptance rate, and response rate are not used to decide listing or listing order",
    "will in principle notify the Coach of the reason in advance before removing the Coach from the featured page",
    "within 7 days of receiving the proposal, and will notify the Coach of the reason if it declines",
    "A declined proposal does not disadvantage the Coach, and the Coach may propose a fee again",
  ]) {
    expect(html).toContain(phrase);
  }
  expect(html).not.toContain("payout account has been registered");
});

it("coach does not give medical diagnosis, treatment or rehabilitation instructions (hole audit 11-4)", () => {
  const html = renderToStaticMarkup(<CoachTermsPage />);
  expect(html).toContain("1B. No medical advice");
  expect(html).toContain("does not give medical diagnosis, treatment, or rehabilitation instructions");
});

it("clause 10 retains paper delivery and explains how coaches can raise concerns without retaliation", () => {
  const html = renderToStaticMarkup(<CoachTermsPage />);
  const clause = html.slice(html.indexOf("10. Work orders and written delivery"), html.indexOf("11. Athlete data"));
  for (const text of [
    "paper copy of these Terms and of any work order", "including after account closure",
    "without delay where required by applicable law", "at least six years",
    'href="/contact#coach"', `href="mailto:${supportEmail}"`, "questions or concerns about an engagement",
    "will not retaliate", "Japan Fair Trade Commission", "Commissioner of the Small and Medium Enterprise Agency",
    "without contacting TrackTalk first",
  ]) expect(clause).toContain(text);
  expect(html).toContain("14 days after they are posted on this page");
  expect(html).toContain("(d) TrackTalk will not penalise the Coach for a good-faith report");
});
