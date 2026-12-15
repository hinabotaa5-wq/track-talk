"use client";

// 規約類の本文は日本語のまま出す（運営者決定 2026-11-11、本体 #530）。英語表示のときだけ、日本語版が正であることを英語で添える。
import Link from "next/link";
import { useLocale } from "@/components/locale-provider";

export function JapaneseOfficialNote({ subject = "page", withEnglishNotes = false }: { subject?: "page" | "section" | "privacy"; withEnglishNotes?: boolean }) {
  const locale = useLocale();
  if (locale !== "en") return null;
  return (
    <p lang="en" className="rounded-lg border border-white/20 bg-white/5 p-2 text-xs leading-relaxed text-slate-200">
      {withEnglishNotes ? "The Japanese text is the official version. English translations of the video retention changes appear below." : subject === "page"
        ? "This page is provided in Japanese only. The Japanese text is the official version."
        : subject === "privacy"
          ? "The Japanese text is the official version. The video storage and overseas transfer disclosures are also available in English."
          : "The following terms are provided in Japanese only. The Japanese text is the official version."}
    </p>
  );
}

// 英語表示のときだけ出す英語要約（本体 #1834）。全文英訳はせず、日本語本文が正本であることを明示し、
// 米国居住者向けの英語文書へ誘導する。要約は日本語本文の実質条件を変えない範囲の言い換えにとどめる。
const englishSummaries = {
  terms: {
    title: "English summary (the Japanese text below is authoritative)",
    lines: [
      "TrackTalk is a track and field video-review service operated by an individual in Japan. Standard covers one video, with feedback returned within 48 hours. Premium, where a coach has set a Premium price, covers a total of up to five videos grouped by theme, with feedback for each group plus an overall summary, also within 48 hours.",
      "Prices are set by each coach. Requests are currently open to residents of Japan, paying by a credit card issued in Japan. Requests from residents of the United States are not yet open; when they open, residents of Washington, Connecticut, Nevada, Alaska and Colorado will not be accepted.",
      "Cancellation, refunds, prohibited conduct, account suspension and other conditions are as stated in the Japanese text below, which is the authoritative version. This summary does not replace it.",
    ],
  },
  privacy: {
    title: "English summary (the Japanese text below is authoritative)",
    lines: [
      "We handle account information (such as your email address), your profile, and the videos and other content you submit in order to provide the service, respond to inquiries, and prevent misuse.",
      "Some information is processed by service providers, including providers outside Japan; the video storage and overseas transfer disclosures in this policy are also available in English below.",
      "How information is collected, used, shared, retained and deleted, and how to make requests about your information, are as stated in the Japanese text below, which is the authoritative version. This summary does not replace it.",
    ],
  },
  commerce: {
    title: "English summary (the Japanese text below is authoritative)",
    lines: [
      "This page is the disclosure required under Japan's Act on Specified Commercial Transactions for Standard and Premium reviews sold by the TrackTalk operator (an individual).",
      "Prices are set by each coach and shown, tax included, on the coach page and the request screen. The seller's address and phone number are disclosed without delay on request, as stated in the Japanese text below.",
      "Payment timing, cancellation and refunds are as stated in the Japanese text below, which is the authoritative version. This summary does not replace it.",
    ],
  },
} as const;

export function EnglishLegalSummary({ document }: { document: keyof typeof englishSummaries }) {
  const locale = useLocale();
  if (locale !== "en") return null;
  const summary = englishSummaries[document];
  return (
    <section lang="en" aria-label={summary.title} className="space-y-2 rounded-lg border border-white/20 bg-white/5 p-3 text-sm leading-relaxed text-slate-200">
      <h2 className="font-semibold">{summary.title}</h2>
      {summary.lines.map((line) => (
        <p key={line}>{line}</p>
      ))}
      <p>
        If you reside in the United States, please also read the{" "}
        <Link href="/legal/us-terms" className="text-blue-300 underline">Terms of Service (United States)</Link>
        {" "}and the{" "}
        <Link href="/legal/us-privacy" className="text-blue-300 underline">Privacy Policy (United States)</Link>.
      </p>
    </section>
  );
}
