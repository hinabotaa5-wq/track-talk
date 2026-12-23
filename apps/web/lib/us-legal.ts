import { retentionDisclosure } from "./video-retention-disclosure";
// US-05 (#1699): English legal documents for the United States launch.
// The US purchase switch stays OFF until US-11; these texts are the final
// wording prepared ahead of activation. Versions are recorded in the
// consent log (CM-04) together with the display language.

// 2026-12-16 英語化残件修正: 4文書すべてに「英語版が正式・日本語版と異なる
// 場合は英語版が優先」の条項を追加し版を上げた。CHDPP の同意の形は、文書の
// 「別チェック・1年有効」を実装（単一チェック）に合わせた（WA/NV は販売停止中。
// 再開前に別チェック化を再判定すること）。追加条項の支払期限に「完了30日目との
// 早い方」を追加した。
// us-privacy-2026-12-17: /coaching のUTM記録例外（本体 #1927・PR #1929）を
// §4に反映（PostHogはコーチング画面対象外のまま）。
// 本体 #1954（2026-12-17）: 健康情報・翻訳の開示を実態に合わせて書き直し、
// 4文書とも版を上げた（同日版が公開済みのため枝番）。マスキング前提の主張を
// 削除し、健康情報が含まれることがあること、最小化は完全ではないことを明記。
// us-terms-2026-12-20: 本体 #2103（責任限定条項 §12・分離可能性 §14・
// §2 の助言実施の自己責任・経過措置 §15）。効力発生日は 2027-01-18（日本時間）
// で、周知開始（掲載とベル通知の遅い方）は 2027-01-04 までに行うことが条件。
// 間に合わない場合はデプロイ・通知の前に効力発生日を後ろへ移すこと。
// プライバシー・CHDPP・追加条項は本文を変えていないため版を上げない。
// us-terms-2026-12-20b: 本体 #2088（紹介した方も紹介された方も20%OFF）。同日版 us-terms-2026-12-20（#2103）と区別するため枝番にする。
// us-terms-2026-12-21: 本体 #2122（§3に日本国外に住むコーチは18歳以上のみを追記し、実装と規約を一致させる）。
// 効力発生日は 2027-01-18（日本時間）で、周知開始（掲載とベル通知の遅い方）は
// 2027-01-04 までに行うことが条件。間に合わない場合はデプロイ・通知の前に
// 効力発生日を後ろへ移すこと。
// us-terms-2026-12-21b: 本体 #2142（§4 紹介クーポンはコーチの回答返却時点で
// 有効化し、48時間期限の経過待ちを廃止）。効力はデプロイ時から、ベル送信なし。
// us-terms-2026-12-23: 本体 #2285（プレミアムを動画単位に変更。§2の説明を
// 動画ごとの回答に合わせる。変更前の依頼は購入時の形のまま）。
// us-terms-2026-12-23b／us-privacy-2026-12-23／chdpp-2026-12-23: 本体 #2316（2026-12-23 法務点検の確定範囲）。
// 規約は最終更新日を版に合わせ、附則の日付の矛盾を直し、プレミアム動画単位化の経過措置を加え、
// 継続プランの提供終了の注記を足した。プライバシーは取得項目（生まれた年・感覚メモ・競技会の記録・通知・
// お問い合わせ）を実態に合わせ、最終更新日を表示する。CHDPP は WA・NV 販売再開時に収集と共有の同意を
// 別々に取る形へ書き換えた（同意を分ける実装は再開前の別作業）。周知はお知らせ＋継続利用、再同意ゲートなし。
export const usLegalVersions = {
  terms: "us-terms-2026-12-23b",
  privacy: "us-privacy-2026-12-24",
  consumerHealthData: "chdpp-2026-12-23",
  coachAddendum: "coach-addendum-2026-12-23",
} as const;

// 英語版が正式であることの条項（4文書共通の趣旨。対象者だけ文書ごとに変える）。
export function englishPrevailsClause(audience: string): string {
  return `This English version is the official version ${audience}. If any Japanese version or other translation of this document differs from this English version, this English version prevails.`;
}

export type UsLegalDocument = keyof typeof usLegalVersions;

// Physical postal address shown in promotional email (CAN-SPAM). This is the
// operator's business address in Japan; no US P.O. Box is used.
export const promotionalPostalAddress =
  "TrackTalk, 1-4-15 Hosoda, Katsushika-ku, Tokyo, Japan";

export const supportEmailAddress = "tracktalk.office@gmail.com";

export const healthDeterrenceNoticeEn =
  "Please do not include medical information such as injuries or medical history. Please keep your consultation focused on your running form.";

// Consent-log record for a US legal document (CM-04 generic consent log:
// kind, version and language are always recorded together).
const usConsentLogKinds: Record<UsLegalDocument, string> = {
  terms: "us_terms",
  privacy: "us_privacy",
  consumerHealthData: "us_consumer_health_data",
  coachAddendum: "us_coach_addendum",
};

export function usConsentLogRecord(document: UsLegalDocument, language: "ja" | "en") {
  return {
    kind: usConsentLogKinds[document],
    version: usLegalVersions[document],
    language,
    judgmentResult: "consented",
  } as const;
}

// Footer for promotional email: sender identification, the physical postal
// address in Japan, and the opt-out instruction.
export function promotionalEmailFooter(unsubscribeUrl: string): string {
  return [
    "TrackTalk",
    promotionalPostalAddress,
    `Questions: ${supportEmailAddress}`,
    `Unsubscribe: ${unsubscribeUrl}`,
  ].join("\n");
}

export interface LegalSection {
  title: string;
  body: string[];
}

export const usTermsSections: LegalSection[] = [
  {
    title: "1. Who you contract with",
    body: [
      "TrackTalk is operated by Hinata Nakakubo, a sole proprietor in Japan (the \"Operator\"). When you buy a coaching review, your contract is with the Operator, who is the seller and supplier. Coaches provide services to the Operator as independent contractors; a coach is not a party to your contract, does not contract with you on the Operator's behalf, and must not accept payment from you directly or make a separate agreement with you for the same coaching.",
      "Refunds, tax collection, receipts, and responsibility to you as the customer rest with the Operator.",
    ],
  },
  {
    title: "2. The service",
    body: [
      "TrackTalk offers one-time video form reviews: a single review, and a premium review covering a total of up to five videos, answered separately for each video. There is no subscription, no automatic renewal, no live or in-person coaching, no paid follow-up question product, and no free clarification question for new questions. If a clarification question was already sent before this change, the coach replies once within seven days of that question; if no reply arrives within that period, the exchange ends.",
      "A form review (\"form diagnosis\") comments on running form and technique only. It is not a medical diagnosis, treatment, or rehabilitation instruction, and no result, record improvement, or medical effect is guaranteed.",
      "Whether to put any advice in an answer into practice is for you to decide based on your own physical condition and judgment. If you have pain or anything feels abnormal, do not keep training by following the advice; stop training and consult a medical professional. Where a guardian is the contracting party for a minor's use, the guardian must decide whether the advice is put into practice and supervise the training.",
    ],
  },
  {
    title: "3. Eligibility and age",
    body: [
      "Purchases are currently not accepted from residents of Washington, Connecticut, Nevada, Alaska and Colorado. Orders are open only to residents of the other 45 states and Washington, DC. If we discover that an order was placed from one of these five states, we will stop the order and refund the payment.",
      "You may buy only if you meet the age threshold for your state of residence: 18 years old generally, 19 in Alabama and Nebraska, and 21 in Mississippi. We ask for your state of residence and date of birth to check this; we do not retain your date of birth itself, only the declared state, the threshold result, the time, the terms version, and the confirmation method. Separately, every user is asked for a year of birth in the profile, and we keep that year (see section 2 of the Privacy Policy (United States)).",
      "In addition, requests to a coach residing outside Japan are available only to buyers who are confirmed to be at least 18 years old, and the state age threshold above still applies. A minor may not place such an order even with a guardian's permission.",
      "The athlete in the video must be you. Do not submit videos of another person, a minor, or a third party. If we discover that a buyer did not meet the age threshold, we will stop the order, refund the payment, and delete the submitted data.",
    ],
  },
  {
    title: "4. Prices, coupons, and sales tax",
    body: [
      "Prices are set by each coach through a price application approved by the Operator; the minimum price is $5 for both a single review and a premium review. A price change applies only to new orders after approval and never changes an order already placed. The price shown when you order is the price for that order.",
      "Entering another person's referral code on your first purchase gives you 20% OFF. For each friend who makes a qualifying purchase, the referrer receives one 20% OFF coupon with no minimum purchase or discount cap; it becomes usable as soon as the coach's review is returned. The discount is calculated on the price at the time of purchase and rounded down to the nearest cent. One discount may be used per order — the referral-code discount and coupons cannot be combined. A coupon is valid within six calendar months after activation and only by the person it was issued to. Orders using coupons do not count toward referral rewards. Previously issued 25% OFF and fixed-value coupons remain valid under their original conditions until they expire. Coupons have no cash value and are not refunded in cash. If a referred purchase is refunded or charged back, the coupon may be canceled or offset against a later coupon. If an order using a coupon ends for a reason in section 6, the coupon is restored as described there.",
      "Sales tax, where it applies to your state, is calculated and shown separately before you confirm: the amount charged equals the price, minus any coupon discount, plus the tax on the discounted price. The total shown on the confirmation screen is the total charged; it is not increased afterwards.",
    ],
  },
  {
    title: "5. Delivery, video storage, and the 48-hour period",
    body: [
      "How your videos are stored and delivered: videos are stored with Cloudinary in the United States on its Free plan and delivered through a content delivery network. We have no data processing agreement with Cloudinary. See sections 4 and 7 of the Privacy Policy (United States) for Cloudinary’s use of data, access, and deletion. We do not send videos to Perception Point. If we begin using it, we will update our disclosures and obtain consent before sending videos.",
      "Your application text goes through a health-information check. If wording that may contain health information is detected, the application is not accepted and the field and detected wording are shown; please revise that part and apply again. This check is not complete: application, answer and message text, and videos, may still contain health information, and we do not guarantee that health information is fully blocked.",
      "Once your paid request appears in the coach's queue, the coach returns the answer within 48 hours from that moment, counting nights and weekends. If your consultation text is unclear, the coach may send it back once with a question; please resubmit within 24 hours, and the 48-hour period then runs from resubmission. If you do not resubmit in time, the order ends and section 6 applies.",
    ],
  },
  {
    title: "6. Cancellation and refunds",
    body: [
      "You may cancel from the request screen before the coach starts work, for a full refund. After work has started, you cannot cancel for your own convenience.",
      "If the answer is not returned within the 48-hour period, if the coach returns the request because the video cannot be viewed, the event does not match, or medical judgment is being requested, or if a resubmission is not made in time, the order ends: the payment authorization is released or the payment is refunded in full, and any coupon used is restored (a new coupon is issued instead if the order ended for reasons on the Operator's or coach's side and the coupon has expired). The request is not reassigned to another coach; you may place a new order.",
      "If what you received is not as described, contact us through the refund desk at " +
        supportEmailAddress +
        ". Nothing in these terms limits any refund, cancellation, or other right that the law of your state gives you and that cannot be waived.",
    ],
  },
  {
    title: "7. Coaches: independence and fair treatment",
    body: [
      "Coaches are independent and non-exclusive: a coach may coach elsewhere, may decline any individual request freely and without penalty, and may switch acceptance on or off at any time. Requests are by your nomination of a coach; there is no automatic assignment, and declining a request, or the rate or reason for declining, does not affect a coach's listing, order, or pay. Coaches are not asked to give a reason for declining.",
      "A coach is shown publicly, including in featured placement, only when the coach's price has been approved (with the coach's profile complete). Registration of a payout account is not a condition of public listing. The featured listing order is the order designated by the Operator. Before a suspension or removal takes effect, the Operator gives the coach notice of the reason and an opportunity to respond, except where urgent action is needed for safety or legal compliance, in which case notice and an opportunity to respond follow promptly.",
    ],
  },
  {
    title: "8. Health information",
    body: [
      healthDeterrenceNoticeEn,
      "We do not ask for health declarations. Even so, consultation, answer and message text, and videos, may contain health information if you or the coach include it. We ask you not to include it, and we use a health-information check and other minimization measures, but those measures are not complete and may miss health information; we do not guarantee that health information is fully blocked. When you and the coach use different languages, the text may be sent to Anthropic (Claude API, United States) for translation, including any health information it contains. Anthropic does not use the content we send to train its AI models and deletes the content it receives and generates within 30 days, subject to the exception retention described in the Privacy Policy (United States). See the Consumer Health Data Privacy Policy, linked separately from the Privacy Policy, for Washington and Nevada residents. Sales to residents of these states are currently suspended; that policy is kept available for disclosure under applicable law.",
    ],
  },
  {
    title: "9. Prohibited conduct and direct dealing",
    body: [
      "Do not submit another person's video, impersonate anyone, or use the service unlawfully. You and a coach you met through TrackTalk must not, without a time limit, arrange the same coaching outside TrackTalk, and must not exchange private contact details (such as messaging IDs, email addresses, or phone numbers) in coaching messages.",
    ],
  },
  {
    title: "10. Video retention",
    body: [
      retentionDisclosure.terms.en[0],
      retentionDisclosure.privacy.en[2],
      "We keep review questions, answers and, for clarification questions already sent before the change, the clarification exchange so you can revisit and compare them until you close your account. If the coach closes their account, eligible text stays in your review history and the coach’s name is hidden. Closing your account means the answers will no longer be available. Existing text subject to earlier terms follows the original retention schedule.",
    ],
  },
  {
    title: "11. Copyright notices",
    body: [
      "If you believe content on TrackTalk infringes your copyright, send a notice identifying the work and the material to " +
        supportEmailAddress +
        ". We respond to valid notices, accept counter-notices, and terminate repeat infringers in appropriate circumstances.",
    ],
  },
  {
    title: "12. Liability limits, excluded damages, and service availability",
    body: [
      "To the fullest extent permitted by law, the Operator's total liability for damages arising from an order is capped at the list price of that order. \"List price\" means the order price shown on the confirmation screen before any coupon, referral, or other discount is applied, excluding sales tax (sales tax is collected for the state and is not consideration paid to the Operator). Even if a discount means you paid less than the list price, or paid nothing under a free or fully discounted order, the cap remains the pre-discount list price; it is not reduced to the amount you paid and does not become zero. The cap is denominated in the currency of that order's list price, without currency conversion. The cap does not apply to a claim that does not arise from an order or a billing period.",
      "All claims arising from the same order are aggregated and subject to that order's single cap. Claims arising from different orders are subject to the cap for each order separately and are not aggregated across orders. For a continuing plan (TrackTalk does not currently offer continuing plans; this applies only to a plan formed before they ended), one billing period is one unit, and the cap for claims arising from events in that period is the list price for that period (the price for that period before any discount, excluding sales tax).",
      "To the fullest extent permitted by law, the Operator is not liable for indirect or consequential damages, or for lost profits.",
      "Neither the cap nor the exclusion of indirect or consequential damages or lost profits applies to: (a) death or personal injury; (b) damages caused by the Operator's willful misconduct or gross negligence; (c) statutory damages claims, including statutory damages under privacy laws such as the CCPA; or (d) liability that cannot be limited by law, including claims under state consumer protection law. Nothing in this section limits any right that the law gives you and that cannot be waived.",
      "Statutory damages, including statutory damages under privacy laws, are outside the cap. Attorneys' fees are within the cap in principle, except that attorneys' fees accompanying a claim for death or personal injury or a statutory claim, and attorneys' fees that cannot be limited by law, are outside the cap. Ordinary-negligence damages arising from a data breach that are not a statutory claim are within the cap. The cap and the exclusion do not limit the Operator's duties under law to give notice of a breach, report to authorities, or respond to access or deletion requests.",
      "The cap is a cap on damages. It does not reduce any refund obligation under the refund terms in section 6, and you may not recover both a refund and damages for the same loss.",
      "Subject to the exceptions above and to rights that cannot be waived by law, the service is provided \"as is\" and \"as available\". The Operator does not guarantee that the service will always be available without interruption.",
    ],
  },
  {
    title: "13. Disputes: no arbitration",
    body: [
      "These terms contain no arbitration clause and no class-action waiver. Please first contact the refund and support desk at " +
        supportEmailAddress +
        ". If a dispute is not resolved, either side may bring it before a court of competent jurisdiction, including small-claims court where available. Mandatory consumer-protection law of your state of residence is not waived or limited by these terms.",
    ],
  },
  {
    title: "14. Severability",
    body: [
      "If any provision of these terms is held invalid or unenforceable, the remaining provisions remain in full effect. Some states do not allow the exclusion or limitation of certain damages or liability; if the law of your state does not allow a limitation or exclusion in section 12, that limitation or exclusion does not apply to you to the extent it is not allowed.",
    ],
  },
  {
    title: "15. Changes, transitional provision, and contact",
    body: [
      "When these terms change, we notify you of the changes and the date they take effect through an announcement in the service, and the version changes. If you continue using the service after that notice, you are deemed to have agreed to the revised terms. If you do not agree, stop using the service and close your account. The version and language of the terms you first consented to are recorded in our consent log.",
      "Transitional provision for the December 20, 2026 revision (liability limits): the advice provision added to section 2, section 12, and section 14 take effect at 12:00 a.m. Japan time on January 18, 2027. That effective date is different from the date of that revision (December 20, 2026). Orders purchased before the effective date, and requests already in progress, are governed by the version in effect at the time of purchase (us-terms-2026-12-17b), and the new cap and exclusion do not apply retroactively. Under that prior version there was no monetary cap, no exclusion of indirect or consequential damages or lost profits, no \"as is\" clause, and no severability clause in these terms, and section 2 stated that a form review is not a medical diagnosis, treatment, or rehabilitation instruction and that no result, record improvement, or medical effect is guaranteed, without the advice provision added by this revision. The new provisions apply to new orders purchased on or after the effective date and, for a continuing plan, to billing periods that begin on or after the effective date. Even if the consent log records this version, an order purchased before the effective date is governed by the prior liability provisions under this transitional provision.",
      "Transitional provision for the December 21, 2026 revision (age condition for coaches residing outside Japan): the provision added to section 3 takes effect at 12:00 a.m. Japan time on January 18, 2027. Orders purchased before the effective date, and requests already in progress, are governed by the version in effect at the time of purchase. The application screen already accepted requests to coaches residing outside Japan only from buyers confirmed to be at least 18 years old before the effective date, and no purchase by a minor from such a coach has been established, so this revision does not affect existing orders or requests in progress.",
      "Transitional provision for the December 23, 2026 revision (premium reviews answered per video): the per-video form of the premium review described in section 2 applies to premium reviews newly ordered after that revision was posted. A premium review purchased before the change, and a request already in progress, keep the form at the time of purchase (an answer for each theme group and an overall summary).",
      `Operator: Hinata Nakakubo (sole proprietor, Japan). Postal address: ${promotionalPostalAddress}. Contact: ${supportEmailAddress}.`,
    ],
  },
  {
    title: "16. Language",
    body: [englishPrevailsClause("for customers who reside in the United States")],
  },
];

export const usPrivacySections: LegalSection[] = [
  {
    title: "1. Who is responsible",
    body: [
      `TrackTalk is operated by Hinata Nakakubo, a sole proprietor in Japan. Contact: ${supportEmailAddress}. Postal address: ${promotionalPostalAddress}.`,
      "For Washington and Nevada residents, the Consumer Health Data Privacy Policy is provided as a separate document, linked separately from this policy. Sales to residents of these states are currently suspended; the policy is kept available for disclosure under applicable law.",
    ],
  },
  {
    title: "2. What we collect and why",
    body: [
      "To count purchases and amounts by source, we keep the first valid link category (ad, direct message, or shared link) in the browser tab for up to 24 hours when you open the coaching page. We associate the category with the order when you apply and retain it for reporting after account deletion. This reporting excludes health information, consultation text, and videos. We do not send the category or purchase information to external advertising or analytics services.",
      "Account data (email address), your year of birth (every user is asked for it in the profile, and we keep the year), your declared country and state of residence and the result of the age-threshold check (we use your date of birth only for that check and do not retain the date itself), the sense memos and competition records you save, your notification settings and, if you turn notifications on, the push-delivery address for your browser, inquiries you send to us, order and payment records, the videos and consultation text you submit, coach answers, consent records (document, version, language, time), and technical logs needed for security and operation. We use these to provide the reviews you buy and the other features you use (memos, records, notifications, and inquiries), let you revisit and compare your training, process payment and refunds, meet tax and accounting duties, prevent fraud, and answer your inquiries.",
      healthDeterrenceNoticeEn +
        " Even so, consultation, answer and message text, and videos, may contain health information if you or the coach include it. Our health-information check and other minimization measures are not complete and may miss health information; we do not guarantee that health information is fully blocked. When you and the coach use different languages, the text may be sent to Anthropic (Claude API, United States) for translation, including any health information it contains. Anthropic does not use the content we send to train its AI models and deletes the content it receives and generates within 30 days, except that content flagged by Anthropic's automated safety review may be retained for up to two years, and records of that review for up to seven years. See the Consumer Health Data Privacy Policy.",
    ],
  },
  {
    title: "3. What the coach sees",
    body: [
      "The coach you nominate sees only your video, which athlete in the video is you, the consultation text, the theme, your personal best (PB), your goal time, the wind speed, what you are focusing on, your country of residence, your language, the answer deadline, and the product type. Your email address, postal address, payment information, and date of birth are not shared with the coach. Coaches are contractually barred from using what they receive for any other purpose, keeping it, passing it on, or contacting you directly, and must delete their copies within seven days after the order ends.",
    ],
  },
  {
    title: "4. Service providers",
    body: [
      "We use service providers only as needed to run TrackTalk: Stripe (payments), Supabase (authentication and database), Cloudinary (video and image storage and delivery), PostHog (product analytics, not on coaching screens), Umami (page and feature-use counts; on the /coaching page itself, only the utm_source, utm_medium, and utm_campaign advertising parameters in the page address, when present), Google (Gmail) (email delivery), Netlify and Google Cloud (hosting), Anthropic (translation of coaching text; the text may contain health information, as described in section 2; and, only when you press the button to summarize six sense memos, those six memos to create the summary), Cloudflare Turnstile (bot checks at sign-up, sign-in, and password reset or change), Have I Been Pwned (checking the first five characters of a password hash against leaked passwords), Wise (paying overseas coaches), and Google, Mozilla, Apple, and Microsoft (push-notification delivery to devices that have notifications on, depending on the browser). We do not sell personal information and do not share it for cross-context behavioral advertising. Third-party analytics and trackers are not placed on coaching screens, except that Umami records only those three UTM parameters from the /coaching page address itself — no form content, no other query parameters or fragments, and nothing from coaching sub-pages or other coaching screens. We do not infer health information, and we do not extract biometric templates from videos.",
      "We store videos with Cloudinary in the United States on its Free plan. TrackTalk has no data processing agreement (DPA) with Cloudinary for its handling of personal information. There are no contractual commitments or procedures to prevent use for other purposes, require notice of a data breach, or let us object to changes to Cloudinary's subcontractors (subprocessors). Cloudinary's terms allow it to use data to provide, develop, and support its services.",
      "TrackTalk has not connected Cloudinary's malware-scanning add-on, Perception Point (United States), and does not send it videos. If we use it in the future, we will update our disclosures about the recipient and its handling of videos and obtain consent to the updated disclosures before sending any videos.",
    ],
  },
  {
    title: "5. Retention and deletion",
    body: [
      retentionDisclosure.privacy.en[0],
      retentionDisclosure.privacy.en[2],
      retentionDisclosure.privacy.en[3],
      retentionDisclosure.privacy.en[4],
      retentionDisclosure.privacy.en[5],
      "We keep the review question, answer and, for clarification questions already sent before the change, the clarification exchange so you can revisit and compare them until you close your account. If your coach closes their account, eligible text stays available and their name is hidden. If you close your account, the answers will no longer be available. You can contact support to request access to or deletion of coaching text. Feedback you newly send is delivered to the coach without delay in a form that identifies the request; feedback submitted under the earlier anonymous, delayed terms remains anonymous.",
      "We keep order, payment, tax, consent, and necessary report records for the applicable retention periods.",
    ],
  },
  {
    title: "6. Your rights",
    body: [
      `Depending on your state, you may request access to, correction of, or deletion of your personal information, and may appeal a refusal. Send requests to ${supportEmailAddress}. We do not discriminate against you for exercising these rights. If we send promotional email, it is optional, is never a condition of purchase, and every promotional message carries our postal address and an unsubscribe link that takes effect immediately.`,
    ],
  },
  {
    title: "7. International transfer and security",
    body: [
      "The Operator is in Japan, so your information is processed in Japan and by the providers above in their locations. If we suspect a breach affecting you, we will assess stopping new sales and notify as the applicable law requires.",
      "Videos are stored in the United States and delivered to other countries through a content delivery network (CDN). Cloudinary sets the retention periods for access logs and similar records. After deletion is initiated, it may take up to about 60 days for Cloudinary's disaster-recovery copies and TrackTalk's backups to be removed.",
      "TrackTalk manages access to videos by limiting who can see them in the app and by carrying out deletions. Signed playback links for private videos do not expire. Someone who obtains a link may be able to play the video, so TrackTalk limits who can see private videos and their links in the app.",
    ],
  },
  {
    title: "8. Changes to this policy",
    body: [
      "When this policy changes, we notify you of the changes and the date they take effect through an announcement in the service, and the version changes. If you continue using the service after that notice, you are deemed to have agreed to the revised policy. If you do not agree, stop using the service and close your account.",
    ],
  },
  {
    title: "9. Language",
    body: [englishPrevailsClause("for customers who reside in the United States")],
  },
];

export const consumerHealthDataSections: LegalSection[] = [
  {
    title: "1. Scope",
    body: [
      "This Consumer Health Data Privacy Policy applies to Washington and Nevada residents and is provided as a separate document from the Privacy Policy. Sales to residents of Washington and Nevada are currently suspended; this policy is kept available for disclosure under applicable law. TrackTalk is a running-form coaching service; it is not a health service and does not ask for health declarations.",
      healthDeterrenceNoticeEn,
    ],
  },
  {
    title: "2. Categories and sources",
    body: [
      "The only consumer health data that can reach us is health information a user includes, despite the notice above, in consultation text, athlete information, a clarification reply to a question already sent before the change, or a video. We do not collect it from any other source, do not buy it, and do not infer it. We do not extract biometric templates and do not use geofencing around health-care facilities.",
    ],
  },
  {
    title: "3. Purposes and sharing",
    body: [
      "If such information is included, we use minimization measures such as a health-information check at application, but those measures are not complete and may miss health information; we do not guarantee that health information is fully blocked. Consultation, answer and message text, and videos, may therefore contain consumer health data, and the assigned coach may receive text that contains it. When the athlete and the coach use different languages, the text may be sent to Anthropic (Claude API, United States) for translation, including any consumer health data it contains. Anthropic does not use the content we send to train its AI models and deletes the content it receives and generates within 30 days, except that content flagged by Anthropic's automated safety review may be retained for up to two years, and records of that review for up to seven years. We do not use consumer health data for any secondary purpose, do not analyze it, and do not sell it. See the Privacy Policy (United States) for our service providers. Consent to this policy is currently recorded through its own checkbox, together with the version of this policy and the language in which it was given. Because sales to residents of Washington and Nevada are suspended, consumer health data of those residents is not collected through orders. Before sales to residents of these states resume, we will ask for consent to the collection of consumer health data and, separately, for consent to its sharing as described in this policy; each consent will be recorded together with the version of this policy and the language in which it was given. You may withdraw consent at any time; withdrawal does not affect processing already done.",
      "A video can contain consumer health data if you include it. We store videos in the United States with Cloudinary on its Free plan and deliver them through a content delivery network. We have no data processing agreement with Cloudinary. Cloudinary can use data to provide, develop, and support its services under its terms. See the Privacy Policy (United States) for provider terms, signed links, and backup deletion. We do not send videos to Perception Point. If we begin using it, we will update our disclosures and obtain consent before sending videos.",
    ],
  },
  {
    title: "4. Your rights",
    body: [
      `You may confirm whether we hold consumer health data about you, access it, withdraw consent, and request deletion, including deletion by the coach and providers who received it. If we refuse a request, you may appeal. Send requests and appeals to ${supportEmailAddress}; postal address: ${promotionalPostalAddress}.`,
    ],
  },
  {
    title: "5. Language",
    body: [englishPrevailsClause("for residents of Washington and Nevada")],
  },
];

export const coachAddendumSections: LegalSection[] = [
  {
    title: "1. Status and independence",
    body: [
      "This addendum supplements the Terms of Engagement for Overseas Coaches for orders from customers in the United States. You are an independent contractor of the Operator, not an employee and not a party to the customer's contract. You are non-exclusive and may coach elsewhere (except arranging the same coaching directly, without a time limit, with a customer you met through TrackTalk). You may decline any request freely and without penalty, switch acceptance on or off at any time, and are not asked for a reason for declining. There is no automatic assignment and no fixed working hours; how you coach is your professional judgment.",
    ],
  },
  {
    title: "2. Fair treatment",
    body: [
      "You are shown publicly, including in featured placement, only when your price has been approved (with your profile complete), and the featured listing order is the order designated by the Operator. Registration of a payout account is not a condition of being shown publicly. Declining requests does not affect your listing or its order. Before a suspension or removal takes effect, the Operator gives you notice of the reason and an opportunity to respond, except where urgent action is needed for safety or legal compliance, in which case notice and an opportunity to respond follow promptly.",
    ],
  },
  {
    title: "3. Prices and rewards",
    body: [
      "You set your base price in your agreed currency through a price application (minimum $5, or the equivalent floor in your currency); changes apply only to new orders after approval. Your reward for a single review is 70% of the base amount. Your reward for a premium review is the rate stated in the individual work order for that order, applied to the base amount, as set out in clause 2 of the Terms of Engagement; the 70% single-review rate is not applied to premium reviews automatically. Coupon discounts, exchange-rate risk and rounding differences, Stripe currency-conversion fees, and Wise transfer fees are borne by the Operator and are not deducted from your reward. Rewards for overseas coaches are paid in full by the earlier of the 15th of the month following completion and the 30th day after completion, with no carry-over for small amounts.",
    ],
  },
  {
    title: "4. Customer data and health information",
    body: [
      "Use the customer's video and text only to provide the review. Do not keep, copy, publish, pass on, or use them for any other purpose, and do not contact the customer directly or exchange private contact details. Delete your copies within seven days after the order ends and confirm deletion when asked. " +
        healthDeterrenceNoticeEn +
        " Consultation, answer and message text, and videos, may contain health information despite the notice above and our minimization measures, which are not complete. If you notice health information in what you receive, tell the Operator, and do not use it for any purpose other than providing the review. When you and the athlete use different languages, the text may be sent to Anthropic (Claude API, United States) for translation, including any health information it contains.",
    ],
  },
  {
    title: "5. Work location and tax declarations",
    body: [
      "Tell the Operator your country, state, and city of residence and where you actually perform the work, and notify changes before accepting further orders. Do not perform TrackTalk coaching while residing or working in California without the Operator's prior written approval. Provide the tax-status declarations the Operator requests before payment, and update them when they change. Where a written agreement is legally required for your engagements, the Operator will put one in place with you before the threshold is reached.",
    ],
  },
  {
    title: "6. Language",
    body: [englishPrevailsClause("for orders from customers residing in the United States")],
  },
];
