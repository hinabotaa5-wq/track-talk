import type { Metadata } from "next";
import Link from "next/link";
import { Rule } from "@/components/legal-prose";

// 海外コーチ向けのプライバシー通知（英語、#531）。日本語のプライバシーポリシーのうち、コーチ自身の情報に関わる部分の抜粋。
// 内容を変えるときは、日本語のプライバシーポリシー（components/privacy-policy.tsx）と食い違わないようにし、運営者の承認を経ること。
export const metadata: Metadata = {
  title: "Privacy Notice for Overseas Coaches",
  description: "How TrackTalk handles the personal data of coaches who live outside Japan.",
  robots: { index: false },
};

const updated = "December 23, 2026";

export default function CoachPrivacyPage() {
  return (
    <div lang="en" className="mx-auto max-w-2xl space-y-6 [overflow-wrap:anywhere]">
      <div className="space-y-2">
        <h1 className="text-2xl font-bold">Privacy Notice for Overseas Coaches</h1>
        <p className="text-sm leading-7 text-slate-300">
          This notice explains how TrackTalk handles the personal data of coaches who live outside Japan (&quot;overseas coaches&quot;). This English notice is the official version for overseas coaches; if the Japanese Privacy Policy differs, this English notice prevails for an overseas coach&apos;s own personal data. For athletes who reside in the United States, our{" "}
          <Link href="/legal/us-privacy" className="text-blue-300 underline">Privacy Policy (United States)</Link> applies.
        </p>
        <p className="text-sm leading-7 text-slate-300">
          The terms of your engagement as a coach are set out in the{" "}
          <Link href="/legal/coach-terms" className="text-blue-300 underline">Terms of Engagement for Overseas Coaches</Link>, supplemented for orders from customers in the United States by the{" "}
          <Link href="/legal/coach-addendum" className="text-blue-300 underline">Coach Contract Addendum (United States orders)</Link>.
        </p>
        <p className="text-xs text-slate-300">Last updated: {updated}</p>
      </div>

      <Rule title="1. Who we are">
        <p>
          TrackTalk is run by an individual operator in Japan (&quot;TrackTalk&quot;, &quot;we&quot;). We handle personal data under the Act on the Protection of Personal Information of Japan. You can contact us through the{" "}
          <Link href="/contact" className="text-blue-300 underline">contact page</Link>.
        </p>
      </Rule>

      <Rule title="2. Data we collect about you">
        <ul className="list-disc space-y-2 pl-5">
          <li>Account: your email address. If you sign in with Google, the identifier and email address needed to sign you in.</li>
          <li>Application: the name you coach under, your events, records, achievements and coaching experience, 1 to 3 entries for your social media account names or the URLs of your social media or team website (up to 300 characters each), your profile photo, and the status of your application.</li>
          <li>Coaching: the answers you write to Standard and Premium requests (for a premium review, the answer for each video), the annotated images and videos you attach to your answers, the messages you exchange with athletes, and their translations. Continuing plans and their training menus are no longer offered; data from plans formed before they ended is kept as described in section 7.</li>
          <li>Payment: the recipient details that Wise needs to send your fees, and the records of your fees, any offsets and the amounts sent.</li>
          <li>Identity information: your legal name and address, which we collect from approved coaches and store encrypted. Your phone number is required only if you publish a notice under Japan&apos;s Specified Commercial Transactions Act; registering your identity information alone does not require it.</li>
          <li>Technical data: the cookie that keeps you signed in, and the notification address of a device where you turned on notifications.</li>
        </ul>
      </Rule>

      <Rule title="3. Why we use it">
        <ul className="list-disc space-y-2 pl-5">
          <li>To review your application and contact you about it.</li>
          <li>To show your coach profile to athletes and let them request your coaching.</li>
          <li>To deliver coaching between you and athletes, including translating messages between Japanese and English.</li>
          <li>To pay your fees by Wise transfer and keep the records we need for payments, refunds and disputes.</li>
          <li>To identify you as the recipient in the records of provision of athletes&apos; data to overseas coaches that we keep under Article 29 of Japan&apos;s Act on the Protection of Personal Information, and to respond to disclosure requests and disputes. A phone number you register is also used only for serious emergencies, never for routine contact.</li>
          <li>To prevent misuse of the service, handle reports, and respond to your requests.</li>
          <li>To improve translation quality, as explained in section 5.</li>
        </ul>
      </Rule>

      <Rule title="4. What athletes see">
        <p>
          Athletes can see the name you coach under, your events, records, achievements and coaching experience, your profile photo, what you entered for social media or website, and your profile comment (the short message to athletes). Your email address and payment details are not shown to athletes. Your legal name, address and phone number are not made public, except that they are shown as the statutory notice on a plan whose publication you have confirmed. They may be disclosed where a disclosure request or other legal obligation requires it. The address may be a business address of a place of business that actually functions; a post office box alone is not accepted.
        </p>
      </Rule>

      <Rule title="5. AI translation">
        <p>
          Messages between you and athletes are translated by AI, and the original text is shown next to the translation. We use Anthropic (Claude API, United States) for translation and send the text of the messages to it for that purpose.
        </p>
        <p>Anthropic does not use the text we send to train its AI models. Anthropic deletes the content it receives and generates within 30 days, except that content flagged by Anthropic&apos;s automated safety review may be retained for up to two years, and records of that review for up to seven years.</p>
        <p>
          Consultation, answer and message text, and videos, may contain health information if an athlete or a coach includes it, despite our request not to include it and our health-information check and other minimization measures, which are not complete and may miss health information. We do not guarantee that health information is fully blocked. When you and an athlete use different languages, the text may be sent to Anthropic for translation, including any health information it contains.
        </p>
        <p>
          Separately, TrackTalk uses source texts, translations, our corrected translations and candidate terms to improve our translation glossary and instructions. Before doing so, we remove names and other information that could identify a person, and we never use information about injuries or physical condition. We select and record these texts by hand and do not collect conversations automatically.
        </p>
      </Rule>

      <Rule title="6. Service providers">
        <p>We entrust the handling of personal data to the following providers, only as far as needed for the purposes above. The country of each company and the countries where data is stored or processed are shown in brackets.</p>
        <ul className="list-disc space-y-2 pl-5">
          <li>Supabase (United States; stored in Japan): sign-in and database.</li>
          <li>Cloudinary (United States; stored in the United States, delivered through a CDN): photos and videos.</li>
          <li>Netlify (United States; CDN): hosting of the web app.</li>
          <li>Google (United States; API processed in Japan): API hosting on Google Cloud and Google sign-in.</li>
          <li>Anthropic (United States): translation of messages between you and athletes, and translation of coach profiles for display in English. For the profile translation, when a coach is approved and when a coach changes their profile after approval, we send the coach&apos;s name, profile comment, achievements and coaching experience, and records. Anthropic does not use the content we send to train its AI models.</li>
          <li>Wise Payments Japan (Japan): sending your fees.</li>
          <li>Google, Mozilla, Apple and Microsoft (United States): delivering notifications to devices where you turned them on.</li>
          <li>Google (Gmail; United States): sending emails such as sign-up confirmation, password reset, and notifications.</li>
          <li>Umami (United States; stored in the United States): counting page views and feature use. Coaching screens are not measured, except that on the /coaching page only the three advertising parameters utm_source, utm_medium and utm_campaign in the page address are recorded.</li>
          <li>PostHog (United States): measuring feature use, page moves and return visits with an anonymous identifier stored in your browser. It is not linked to your account and is not used on coaching screens.</li>
          <li>Cloudflare (Turnstile; United States; CDN): checking for automated access at sign-up, sign-in, and password reset or change. Your IP address and device and browser information are sent to Cloudflare, which also uses them to improve its bot detection under its own privacy policy.</li>
          <li>Have I Been Pwned (Pwned Passwords): checking whether a password appears in known leaks. Only the first five characters of the password&apos;s SHA-1 hash are sent; your password itself is never sent.</li>
        </ul>
        <p>The full list of our service providers, including those used only for athletes, is in article 7 of our{" "}<Link href="/privacy?document=ja" className="text-blue-300 underline">Japanese Privacy Policy</Link>.</p>
        <p>The overseas coach program has started. We use Anthropic for translation as described in section 5, and we send your fees by Wise transfer.</p>
      </Rule>

      <Rule title="7. How long we keep it">
        <p>
          Standard and Premium review videos are kept for 30 days after the exchange ends so athletes can revisit and compare their training, and are then deleted. Retention cannot be extended. For orders where extended retention was already selected, and legacy orders with an existing selection deadline, coach-uploaded videos are kept until that existing deadline expires. The coach may request deletion of their videos through the contact page. Deletion may be paused while a report or dispute is handled or evidence must be preserved. Complete erasure can take up to about 60 days. Records needed for payments, refunds and disputes are kept until those purposes are fulfilled. Items under an open report or dispute are kept until we finish handling it.
        </p>
        <p>
          Your legal name, address and any phone number you registered are kept for five years after the later of your last transaction and the time you stop coaching or delete your account, and may be kept until the retention period for the records of provision of athletes&apos; data has ended. They are then deleted. A record of an athlete&apos;s consent where no provision took place is deleted three years after that consent.
        </p>
      </Rule>

      <Rule title="8. Your rights">
        <p>
          You may ask us to disclose, correct, stop using or delete your personal data, or to disclose the records of its provision to third parties. Send your request through the{" "}
          <Link href="/contact" className="text-blue-300 underline">contact page</Link>. We will confirm your identity and respond as required by Japanese law.
        </p>
      </Rule>
    </div>
  );
}
