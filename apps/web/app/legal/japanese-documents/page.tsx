import type { Metadata } from "next";
import { JapaneseLegalGuidance } from "@/components/japanese-legal-guidance";
import { isJapaneseLegalPath } from "@/lib/server-legal-locale";
import { platformMeasuresEnabled } from "@/lib/features";

// 英語の希望言語で日本語文書ページに来た人への案内（proxy が rewrite する）。
// 米国居住者は英語文書（正式版）へ、日本居住者は明示リンクで日本語文書へ。
export const metadata: Metadata = {
  title: "Terms and Privacy (United States)",
  description: "TrackTalk terms and privacy documents for residents of the United States.",
  robots: { index: false },
};

export default async function JapaneseDocumentsPage({
  searchParams,
}: {
  searchParams: Promise<{ from?: string }>;
}) {
  const { from } = await searchParams;
  const japaneseHref =
    from && isJapaneseLegalPath(from) && (from !== "/legal/platform" || platformMeasuresEnabled)
      ? `${from}?document=ja`
      : undefined;
  return <JapaneseLegalGuidance japaneseHref={japaneseHref} />;
}
