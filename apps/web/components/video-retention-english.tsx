"use client";

import { useLocale } from "@/components/locale-provider";
import { retentionDisclosure } from "@/lib/video-retention-disclosure";

export function VideoRetentionEnglish({ document, section }: { document: keyof typeof retentionDisclosure; section?: number }) {
  const locale = useLocale();
  if (locale !== "en") return null;
  const paragraphs = retentionDisclosure[document].en;
  return <div lang="en" className="space-y-2 text-slate-300">
    {(section === undefined ? paragraphs : [paragraphs[section]]).map((paragraph) => <p key={paragraph}>{paragraph}</p>)}
  </div>;
}
