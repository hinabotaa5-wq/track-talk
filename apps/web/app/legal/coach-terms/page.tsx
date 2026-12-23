import type { Metadata } from "next";
import Link from "next/link";
import { Rule } from "@/components/legal-prose";
import { operatorName, operatorNameEn, supportEmail } from "@/lib/operator";
import { coachTermsVersion } from "@/lib/coach-terms";

// 海外コーチとの業務委託の条件（英語、#531 項目1）。フリーランス法3条の明示に対応する文書1（2026-11-11 運営者決定を反映した草案）を、
// 業務委託事業者の氏名は特商法表記と同じ operatorName をページ内に直接書く。コーチごと・依頼ごとの事項（コーチ名・委託日・期間・報酬額・支払期日）は個別の work order に回す形で、常設のページにしたもの。
// 条件を変えるときは運営者の承認を経ること。版（version）を変えたら work order が参照する版も合わせる。
export const metadata: Metadata = {
  title: "Terms of Engagement for Overseas Coaches",
  description: "The terms on which coaches who live outside Japan provide coaching services through TrackTalk.",
  robots: { index: false },
};

export { coachTermsVersion };

export default function CoachTermsPage() {
  return (
    <div lang="en" className="mx-auto max-w-2xl space-y-6 [overflow-wrap:anywhere]">
      <div className="space-y-2">
        <h1 className="text-2xl font-bold">Terms of Engagement — TrackTalk Coaching Services (Contractor)</h1>
        <p className="text-sm leading-7 text-slate-300">
          These Terms are issued by {operatorNameEn} (<span lang="ja">{operatorName}</span>), the operator of TrackTalk, an individual business in Japan (&quot;TrackTalk&quot;), to coaches who live outside Japan and provide services as independent contractors (&quot;Coach&quot;). The Coach&apos;s name, the date each order is agreed, and the details of each engagement are stated in the individual work order (clause 10).
        </p>
        <p className="text-xs text-slate-300">The additions to clause 10 on paper copies, enquiries and reports take effect 14 days after they are posted on this page.</p>
        <p className="text-xs text-slate-300">Version: {coachTermsVersion}</p>
      </div>

      <Rule title="1. Services">
        <p>
          The Coach provides, through the TrackTalk app, online via information and communications technology: (a) premium packages — the athlete submits up to five training and race videos in total, with a note on what they want the Coach to look at for each video; the Coach writes a separate response for each video; and (b) single video reviews in TrackTalk&apos;s fixed format. For both (a) and (b), the Coach must return the response (for a premium package, the response for each video) within 48 hours from the time the paid request is shown in the Coach&apos;s in-progress list, counting nights and weekends; if the Coach sends the request back once with a question because the consultation text is unclear, the 48-hour period runs from the athlete&apos;s resubmission. All communication is asynchronous and in-app. Athletes never contact the Coach directly. The specific services, service period, and deadlines for each engagement are confirmed in an individual work order issued under these Terms (see clause 10). The Coach provides only the services confirmed in an individual work order. Paragraphs (a) and (b) describe the services available under these Terms; neither paragraph obliges the Coach to provide, or TrackTalk to order, the other type of service, and a service type not stated in a work order is not part of that engagement.
        </p>
      </Rule>

      <Rule title="1A. Coach video retention">
        <p>TrackTalk keeps the Coach’s demonstration and response videos for 30 days after the exchange ends and then deletes them. Retention cannot be extended. For orders where extended retention was already selected, and legacy orders with an existing selection deadline, coach material is kept until that existing deadline expires. Deletion may be paused while a report or dispute is handled or evidence must be preserved. The Coach may request deletion of the Coach’s own uploaded videos through the contact page.</p>
      </Rule>

      <Rule title="1B. No medical advice">
        <p>The Coach&apos;s responses are coaching advice on technique and training based on the athlete&apos;s videos and consultation text. The Coach does not give medical diagnosis, treatment, or rehabilitation instructions in any response or message. If a request asks for a medical judgment, or the athlete&apos;s injury or pain needs one, the Coach either sends the request back with that reason within the deadline or advises the athlete in the response to consult a medical professional.</p>
      </Rule>

      <Rule title="2. Fees">
        <p>
          The price for each review or premium package is set by the Coach through a price application in the currency the Coach applied in (the applied currency), approved by TrackTalk, and confirmed in the individual work order before the Coach starts work. The Coach&apos;s fee is determined from that price (before any coupon or referral discount) in the applied currency: for a single review, the fee is 70% of the price; for a premium package, the fee is the rate stated in the individual work order for that package, applied to the price. TrackTalk confirms the premium rate with the Coach and records it before the Coach accepts premium packages; the single-review rate of 70% is not applied to premium packages automatically. These rules apply in the same way to orders from customers residing in Japan and to orders from customers residing in the United States. There is no standard price, and the Coach may propose a different price for future work orders. Fees may be revised only by mutual agreement, and any revision applies only to services ordered after the revision is agreed (for a premium package, to packages ordered after the revision is agreed).
        </p>
      </Rule>

      <Rule title="2A. Place of performance and receipt">
        <p>
          The Coach is a resident of the country stated in the individual work order and is legally able to receive coaching fees in that country, and performs all services online from that country. TrackTalk receives the services and deliverables in the designated workspace for each assignment within the TrackTalk app. Any in-person services in Japan require prior written agreement, as they may change the tax treatment of the related fees.
        </p>
      </Rule>

      <Rule title="3. Payment">
        <p>
          TrackTalk pays the fee for each engagement via <strong>Wise</strong> to the Coach&apos;s own Wise account (identified by the email address or Wisetag the Coach provides for payment), no later than the earlier of (a) the <strong>15th day of the month following the month in which the Coach completed the engagement</strong> (Japan Standard Time) and (b) the <strong>30th day after the date of completion</strong>. Completion means the date the Coach submits the response in the TrackTalk app (for a premium package, the date the response for each video is submitted). If that deadline falls on a Saturday, Sunday, or a public holiday in Japan, TrackTalk will initiate the transfer no later than the preceding business day. The deadline is met when TrackTalk initiates the Wise transfer. Fees are paid in USD, or in GBP if the Coach is resident in the United Kingdom. TrackTalk does not collect or store the Coach&apos;s bank account details; if a Coach cannot hold a Wise account, TrackTalk may instead send the payment via Wise to that Coach&apos;s local bank account. There is no minimum payout and no carry-over: every completed engagement is paid by its deadline regardless of the amount. TrackTalk bears the Wise transfer fees and any intermediary charges; if such a charge reduces the credited amount below the agreed fee, TrackTalk will promptly pay the shortfall. The payment deadline for each engagement, determined as above, is confirmed in its work order.
        </p>
      </Rule>

      <Rule title="4. Currency">
        <p>
          Prices are set, approved, and charged in the currency the Coach applied in, and fees are determined in that currency; they are not set or charged in yen as a matter of course, and no fixed conversion rate determines the price or the fee. Any amount shown in another currency for entry or display purposes is a converted display only and does not change the price or fee in the applied currency. Exchange-rate movements do not by themselves change any price or fee, and no agreed revision applies retroactively or to a service already ordered.
        </p>
      </Rule>

      <Rule title="5. Refunds and offsets">
        <p>
          If a refund to an athlete results from the Coach&apos;s material failure to perform an express work-order obligation, TrackTalk will give the Coach a written explanation and a calculation of the amount attributable to the undelivered services, with prior notice before any offset. A response-time target alone does not establish a failure. The amount so determined — capped at the Coach&apos;s fee attributable to the undelivered services — may be offset against fees later payable to the Coach (including fees for later single reviews); any excess carries forward as a negative balance on the same basis. Amounts the Coach disputes are excluded from offset until the dispute is resolved. A balance remaining when the Coach&apos;s engagement ends is absorbed by TrackTalk. An offset under this clause does not delay payment of any undisputed amount beyond the deadline in clause 3. TrackTalk (the operator) bears any card-network dispute (chargeback) fees; such fees are not deducted from the Coach&apos;s fees and are not charged to the athlete.
        </p>
      </Rule>

      <Rule title="6. Tax documentation">
        <p>
          Each party is responsible for its own tax obligations. TrackTalk will request tax documentation through a secure channel only where needed to meet applicable reporting or withholding obligations; any Form W-9 request is limited to a Coach who is eligible to provide it, and no payment is conditional on a form the Coach cannot truthfully complete. TrackTalk issues an annual earnings summary each January (a payment summary, separate from any statutory tax form).
        </p>
      </Rule>

      <Rule title="7. Eligibility declaration">
        <p>The Coach must be at least 18 years old (or the age of majority in the Coach&apos;s place of residence, if higher). TrackTalk confirms this when issuing the invitation code for coach registration. The Coach declares that they are not a current student athlete and that the Coach is a resident of the country stated in the individual work order and is legally able to receive coaching fees in that country.</p>
      </Rule>

      <Rule title="8. No exclusivity">
        <p>The Coach may continue all of their own coaching and other work without restriction. The Coach may decline any individual request, and declining a request does not affect the Coach&apos;s standing or future requests. Declining requests, pausing availability, or the content of a fee proposal does not affect the Coach&apos;s featured listing, listing order, or continuation of the engagement. Nothing in these Terms restricts the Coach from coaching athletes or clients outside TrackTalk.</p>
      </Rule>

      <Rule title="9. Term and ending">
        <p>The Coach may end this engagement at any time, with effect for future work orders. TrackTalk may suspend the Coach&apos;s activity or end this engagement only on one of the following grounds: falsifying career history, records, or qualifications; using another person&apos;s photo or account without permission; using athlete videos or personal data outside the permitted purpose, storing them outside the app, or disclosing them to a third party; soliciting direct transactions, without a time limit, with people met through TrackTalk or exchanging private contact details; insults, discrimination, threats, or harassment; breaching these Terms in a way that concerns the safety of minors; unauthorised access or interference with the system; or any other material breach of these Terms or violation of law. Declining individual requests, pausing availability, or the content of a fee proposal is not a ground for suspension or ending.</p>
        <p>Where it is urgently necessary to protect athletes or minors, prevent a leak of personal data, or stop continuing misuse, TrackTalk may suspend the Coach&apos;s activity without prior notice. Even then, TrackTalk will promptly notify the Coach of the reason after the suspension, and the Coach may object within 14 days of that notice. TrackTalk will review the matter again and notify the Coach of the outcome; if TrackTalk finds there was no ground for the suspension, it will lift the suspension. In non-urgent cases, TrackTalk will notify the Coach of the reason in advance and allow a 7-day period for the Coach to respond before deciding on suspension or ending, and will not suspend or end during that period.</p>
        <p>A coach is shown publicly, including on the featured page, only when the coach&apos;s profile (name, events, records, achievements and coaching experience, photo, and SNS or similar links) is complete and the coach&apos;s price has been approved. Registration of a payout account is not a condition of being shown publicly. The featured listing order is the order designated by TrackTalk. The number of declined requests, acceptance rate, and response rate are not used to decide listing or listing order. TrackTalk will in principle notify the Coach of the reason in advance before removing the Coach from the featured page; where removal follows an incomplete profile, a suspension, or the end of registration, notice afterwards is sufficient.</p>
        <p>TrackTalk will decide whether to confirm or decline a fee proposed by the Coach within 7 days of receiving the proposal, and will notify the Coach of the reason if it declines. TrackTalk will decline only where, for example, the fee is below the minimum, is inconsistent with what is displayed, or raises an issue under applicable law or a payment provider&apos;s review. A declined proposal does not disadvantage the Coach, and the Coach may propose a fee again.</p>
        <p>An engagement already confirmed in a work order — for a premium package, a package already ordered; for a single review, a review already ordered — is completed and paid as above, unless the work order states otherwise.</p>
      </Rule>

      <Rule title="10. Work orders and written delivery">
        <p>
          Each engagement is confirmed in an individual work order (by email or addressed in-app message) stating: the names of both parties (TrackTalk&apos;s operator and the Coach); the date the order was agreed; an itemization of the services; the service period or delivery deadline; the fee and the currency and method of payment (clause 3); and the payment deadline or the mechanism by which it is determined (clause 3), under the version of these Terms identified in the order. Submitting the response in the TrackTalk app is the Coach&apos;s submission of the completed services; no separate invoice or list of services is required for payment to be made by the deadline. The Coach may request a paper copy of these Terms and of any work order through the{" "}
          <Link href="/contact" className="text-blue-300 underline">contact page</Link>, including after account closure, and TrackTalk will provide it without delay where required by applicable law. TrackTalk keeps a copy of these Terms (each version) and of each work order for at least six years.
        </p>
        <p>
          For paper copies, questions or concerns about an engagement, the Coach may use the <Link href="/contact#coach" className="text-blue-300 underline">contact page</Link> or email <a href={`mailto:${supportEmail}`} className="text-blue-300 underline">{supportEmail}</a>. The Coach may report a violation directly to the authorities without contacting TrackTalk first.
        </p>
        <p>
          Under Article 6(3) of Japan’s Act on Ensuring Proper Transactions Involving Specified Entrusted Business Operators, TrackTalk will not retaliate against the Coach for reporting a violation of the Act to the Japan Fair Trade Commission or the Commissioner of the Small and Medium Enterprise Agency. In particular, TrackTalk will not reduce the volume of work, stop doing business with the Coach or otherwise treat the Coach unfavourably because of the report.
        </p>
      </Rule>

      <Rule title="11. Athlete data.">
        <p>
          TrackTalk is the seller of the coaching services to athletes. For each engagement, TrackTalk engages the Coach as its contractor to prepare the response, and athlete data is made available to the Coach only as part of that engagement. This applies even where the athlete nominates the Coach and where the fee was proposed by the Coach; neither changes the position that the Coach handles athlete data solely on TrackTalk&apos;s behalf and under TrackTalk&apos;s instructions in these Terms.
        </p>
        <p>
          (a) TrackTalk provides the Coach with access to athlete data (submitted videos, messages, and profile information) <strong>solely to perform the Services</strong> under these Terms and the applicable work order. TrackTalk does not ask athletes for health information and asks them not to include it, but an athlete may still write health-related information in a message or show it in a video. Any such information is athlete data under this clause and is handled in the same way.
        </p>
        <p>
          (b) The Coach must not use athlete data for any other purpose (including the Coach&apos;s own promotion, social-media posts, or use in any other service), and must not disclose, sell, or otherwise provide it to any third party. The Coach must not delegate or sub-contract any handling of athlete data to another person without TrackTalk&apos;s prior written consent.
        </p>
        <p>
          (c) The Coach must access athlete data only through the Coach&apos;s own TrackTalk account and only within the TrackTalk app. The Coach must not download, copy, or store athlete data outside the app, except for temporary copies that are technically unavoidable while performing the Services; any such copy must be deleted promptly once it is no longer needed, and in any event within seven days after the relevant engagement ends.
        </p>
        <p>
          (d) The Coach must take reasonable security measures for the devices and account the Coach uses (including keeping login credentials confidential and not sharing the account with any other person).
        </p>
        <p>
          (e) If the Coach becomes aware of any loss, leakage, unauthorised access, or other incident involving athlete data, the Coach must notify TrackTalk <strong>without undue delay</strong> after becoming aware of it, and must cooperate with TrackTalk&apos;s response.
        </p>
        <p>
          (f) When the Coach&apos;s engagement ends (or earlier, when TrackTalk so requests), the Coach must promptly stop all access to athlete data, delete any athlete data in the Coach&apos;s possession or control, and confirm the deletion to TrackTalk on request.
        </p>
        <p>
          (g) The Coach must cooperate with TrackTalk&apos;s periodic checks on how athlete data is handled, and must provide the information TrackTalk reasonably requests to confirm the measures in this clause and to respond to athlete requests for explanation.
        </p>
        <p>
          (h) This clause survives the end of the engagement.
        </p>
      </Rule>

      <Rule title="12. Responsibility and liability between the parties.">
        <p>
          (a) TrackTalk is the contracting party vis-à-vis athletes and will respond to athletes&apos; claims in the first instance. Nothing in these Terms limits any liability that TrackTalk or the Coach owes to an athlete, and no term of the athlete-facing terms will state that TrackTalk bears no responsibility whatsoever for the Services.
        </p>
        <p>
          (b) As between TrackTalk and the Coach, the Coach is not liable to TrackTalk for damages arising from an athlete&apos;s injury or other harm in connection with practising in accordance with the Coach&apos;s feedback, <strong>except</strong> to the extent the harm was caused by the Coach&apos;s wilful misconduct or gross negligence.
        </p>
        <p>
          (c) Clause 12(b) does not affect clause 5 (refunds and offsets), which concerns fee adjustments for services not performed, not damages for injury or other harm.
        </p>
      </Rule>

      <Rule title="13. Governing law and jurisdiction.">
        <p>
          These Terms, and each work order issued under them, are governed by the laws of Japan. The Tokyo District Court shall have exclusive jurisdiction as the court of first instance over any dispute arising out of or in connection with these Terms or any work order.
        </p>
      </Rule>

      <Rule title="14. Child safety">
        <p>
          (a) Requests to overseas coaches are accepted only from athletes confirmed to be at least 18 years old, but a minor may still appear in a video (for example, a teammate). If, through a video, a written question, or any message on TrackTalk, the Coach learns of — or has reasonable cause to suspect — abuse, neglect, abandonment, or sexual abuse of a minor, the Coach must not investigate, must not contact the parent or anyone who may be involved, and must not promise the athlete secrecy.
        </p>
        <p>
          (b) The Coach must report directly to the competent authorities and notify TrackTalk in parallel, without waiting for TrackTalk&apos;s reply. The notification to TrackTalk must give the request ID (not the athlete&apos;s name), the date and time, and what the Coach saw or read, in the athlete&apos;s own words where possible. The Coach must not attach files. A report by TrackTalk does not discharge any legal duty the Coach personally has, and the Coach&apos;s report does not replace TrackTalk&apos;s notification to the Japanese authorities. Reporting to the authorities and notifying TrackTalk under this clause is not a breach of clause 11.
        </p>
        <p>
          (c) Sexual content involving a minor: the Coach must stop viewing immediately and must not download, screenshot, save, or forward the material. The Coach must report directly to local law enforcement and to the NCMEC CyberTipline (report.cybertip.org); a Coach in the United Kingdom must report to the police and the Internet Watch Foundation. The Coach must then notify TrackTalk with only the request ID and the time, with no files and no description beyond what is needed to identify the request.
        </p>
        <p>
          (d) TrackTalk will not penalise the Coach for a good-faith report, for pausing a review for this reason, or for declining to continue a review that raises a child-safety concern. This is TrackTalk&apos;s own commitment; it is not a guarantee about how any authority will treat a report. Whether the Coach may report anonymously, or must give their name, depends on the law where the Coach lives and on the Coach&apos;s occupation.
        </p>
        <p>
          (e) Fees follow clauses 3, 5, 8, and 9: a fee is earned on completion as defined in clause 3, declining a request does not affect the Coach&apos;s standing under clause 8, and pausing or declining for a child-safety reason under this clause is not a material failure to perform under clause 5.
        </p>
      </Rule>

      <Rule title="United States orders">
        <p>
          For orders from customers residing in the United States, the{" "}
          <Link href="/legal/coach-addendum" className="text-blue-300 underline">Coach Contract Addendum (United States orders)</Link>{" "}
          supplements these Terms. The version of the addendum that applies to each engagement is stated in its work order.
        </p>
      </Rule>

      <Rule title="Privacy">
        <p>
          How TrackTalk handles the Coach&apos;s personal data is explained in the{" "}
          <Link href="/legal/coach-privacy" className="text-blue-300 underline">Privacy Notice for Overseas Coaches</Link>.
        </p>
      </Rule>
    </div>
  );
}
