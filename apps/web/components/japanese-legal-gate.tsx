"use client";

import Link from "next/link";
import type { ReactNode } from "react";
import { useLocale } from "@/components/locale-provider";

// 日本語文書（利用規約・プライバシーポリシー・特商法表記・プラットフォーム措置）の
// 英語表示時の出し方（英語化 R-01/R-02 最小形）。英語表示では日本語本文を出さず、
// 米国向け英語文書（正式版）へ誘導する。日本居住者向けの日本語版は日本語表示で読める。
export function JapaneseLegalGate({ children }: { children: ReactNode }) {
  const locale = useLocale();
  if (locale !== "en") return <>{children}</>;
  return (
    <div lang="en" className="mx-auto max-w-2xl space-y-4">
      <h1 className="text-2xl font-bold">Terms and Privacy (United States)</h1>
      <p className="text-sm leading-7 text-slate-300">
        If you reside in the United States, the English documents below are the official
        terms that apply to you.
      </p>
      <ul className="space-y-2 text-sm">
        <li><Link href="/legal/us-terms" className="text-blue-300 underline">Terms of Service (United States)</Link></li>
        <li><Link href="/legal/us-privacy" className="text-blue-300 underline">Privacy Policy (United States)</Link></li>
        <li><Link href="/legal/consumer-health-data-privacy" className="text-blue-300 underline">Consumer Health Data Privacy Policy</Link></li>
      </ul>
      <p className="text-sm leading-7 text-slate-300">
        The Japanese documents apply to residents of Japan. To read them, set your
        browser language to Japanese.
      </p>
    </div>
  );
}
