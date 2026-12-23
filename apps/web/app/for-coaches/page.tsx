import type { Metadata } from "next";
import Link from "next/link";
import { Rule } from "@/components/legal-prose";
import { supportEmail } from "@/lib/operator";

// 海外コーチ向けの英語の紹介ページ（本体 #538）。募集 DM B の冒頭に URL を入れる受け皿。ログインなしで読める。
// 本文は運営者確定の最終原稿そのまま。金額・条件は DM 最終版と /legal/coach-terms に揃えてあるので、
// 変えるときは運営者の承認を経て、Coach Terms と食い違わないようにすること。
// 英語固定の静的ページ（表示言語設定の対象にしない）。招待制の募集なので検索結果には出さない。
const title = "Coach Japanese sprinters online — video reviews and premium assessments";
const description =
  "TrackTalk is a Japanese service for adult sprinters and serious amateurs who want a coach's eye on their sprinting.";

export const metadata: Metadata = {
  title: { absolute: `${title} | TrackTalk` },
  description,
  robots: { index: false },
  openGraph: { title, description, locale: "en_US" },
};

const link = "text-blue-300 underline";

export default function ForCoachesPage() {
  return (
    <div lang="en" className="mx-auto max-w-2xl space-y-6 [overflow-wrap:anywhere]">
      <div className="space-y-3">
        <h1 className="text-2xl font-bold">{title}</h1>
        <p className="text-sm leading-7 text-slate-300">
          TrackTalk is a Japanese service for adult sprinters and serious amateurs who want a coach&apos;s eye on their sprinting. Most of our athletes already train with a club or personal coach; what they get from you is an expert second opinion from outside their usual environment, in two formats — a single video review, or a premium assessment covering five videos in total.
        </p>
        <p className="text-sm leading-7 text-slate-300">We&apos;re inviting a small number of sprint coaches from overseas to join us.</p>
      </div>

      <Rule title="Two ways athletes work with you">
        <p>
          <strong>1. Single video review (the entry point)</strong>
          <br />
          One video, one complete written review in a fixed format: what you see phase by phase, the top fixes in priority order, and drills to work on. A single review has no paid follow-up add-on; an athlete who wants a deeper look across several videos books the premium package.
        </p>
        <p>
          <strong>2. Premium package (the deeper option)</strong>
          <br />
          The athlete sends up to five videos in total at once, with a note on what they want you to look at for each video (practice videos alone are fine). You watch all of them and write a separate response for each video.
        </p>
        <p>TrackTalk sells and supports both offers. Your part is the coaching itself. Athletes never contact you outside TrackTalk: if you need to ask a question about a request, it goes through TrackTalk&apos;s request flow, and we handle sales, payments, and support.</p>
      </Rule>

      <Rule title="No Japanese needed">
        <p>You write in English. Translation is handled by AI on our side, in both directions, and the original text is always shown alongside the translation — for you and for the athlete.</p>
      </Rule>

      <Rule title="Pay">
        <ul className="list-disc space-y-2 pl-5">
          <li>
            You set your own price for each review — there is no standard price. Your fee for a single review is 70% of that price. We confirm your price with you before you start.
          </li>
          <li>
            For premium packages too, you set your own price. Your fee for a premium package is the rate stated in the work order for that package, which we confirm with you before you start taking premium packages.
          </li>
          <li>
            Paid via <strong>Wise</strong>, in USD (in GBP if you are resident in the United Kingdom), no later than the earlier of the 15th of the month following completion and 30 days after you submit your response. There is no minimum payout and no carry-over — everything you earn is paid by its deadline, and we cover the Wise transfer fees. The exact deadline for each request is confirmed in its work order, as set out in the Terms of Engagement.
          </li>
        </ul>
      </Rule>

      <Rule title="Where things stand">
        <ul className="list-disc space-y-2 pl-5">
          <li>TrackTalk is live and taking paid requests. We are growing gradually, so some coaches may not be taking requests at a given time.</li>
          <li>You can decline any request.</li>
          <li>You choose when you are available to take requests.</li>
        </ul>
      </Rule>

      <Rule title="What we handle">
        <ul className="list-disc space-y-2 pl-5">
          <li>Translation in both directions (Japanese ⇄ English)</li>
          <li>Sales, payments, and all administration</li>
          <li>All athlete communication and support</li>
        </ul>
      </Rule>

      <Rule title="What we never do">
        <ul className="list-disc space-y-2 pl-5">
          <li>Ask for exclusivity — you keep all your own coaching work</li>
          <li>Share your contact details with athletes</li>
        </ul>
      </Rule>

      <Rule title="The terms">
        <p>
          The full terms for overseas coaches are here:{" "}
          <Link href="/legal/coach-terms" className={link}>Terms of Engagement</Link>, supplemented for orders from customers in the United States by the{" "}
          <Link href="/legal/coach-addendum" className={link}>Coach Contract Addendum (United States orders)</Link> — and how we handle your personal data is here:{" "}
          <Link href="/legal/coach-privacy" className={link}>Privacy Notice for Overseas Coaches</Link>.
        </p>
      </Rule>

      <Rule title="Interested?">
        <p>
          Reply to the message that brought you here, or write to us at{" "}
          <a href={`mailto:${supportEmail}`} className={link}>
            <strong>{supportEmail}</strong>
          </a>
          . Happy to answer questions first — no commitment needed to start the conversation.
        </p>
        <p>— TrackTalk (operated by Hinata, Japan)</p>
      </Rule>
    </div>
  );
}
