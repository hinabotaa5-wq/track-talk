"use client";

// 規約類の本文は日本語のまま出す（運営者決定 2026-11-11、本体 #530）。英語表示のときだけ、日本語版が正であることを英語で添える。
import { useLocale } from "./locale-provider";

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
