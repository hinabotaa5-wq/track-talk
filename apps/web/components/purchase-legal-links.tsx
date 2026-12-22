"use client";

import Link from "next/link";
import { createContext, useContext } from "react";
import { L } from "@/lib/i18n";
import { commerceHrefForResidence, privacyHrefForResidence, termsHrefForResidence } from "@/lib/legal-links";

// 申込みの前に読める位置へ、利用規約・プライバシーポリシー・特定商取引法に基づく表記を並べる（本番点検 12/22）。
// リンク先は申告居住国で決める（lib/legal-links）。居住国が分からない画面（未ログインの特集など）は表示言語で決める。
// 並べたリンクは指で押すので、1つずつ高さ 24px 以上（min-h-6）にする（12/22 iPhone 幅点検。文中のリンクは対象外）。
const legalLinkClass = "inline-flex min-h-6 items-center underline";

export function PurchaseLegalLinks({ residenceCountry, className = "" }: { residenceCountry: string; className?: string }) {
  const commerce = commerceHrefForResidence(residenceCountry);
  return (
    <nav aria-label={L("規約と表記")} data-testid="purchase-legal-links" className={`flex flex-wrap gap-x-4 text-xs text-slate-300 ${className}`}>
      <Link href={termsHrefForResidence(residenceCountry)} className={legalLinkClass}>{L("利用規約")}</Link>
      <Link href={privacyHrefForResidence(residenceCountry)} className={legalLinkClass}>{L("プライバシーポリシー")}</Link>
      {commerce ? <Link href={commerce} className={legalLinkClass}>{L("特定商取引法に基づく表記")}</Link> : null}
    </nav>
  );
}

// 特集ページの「よくある質問」はサーバー側で描くので、居住国は特集の本体から context で受け取る。
export const LegalResidenceContext = createContext("");

export function ContextPurchaseLegalLinks({ className }: { className?: string }) {
  return <PurchaseLegalLinks residenceCountry={useContext(LegalResidenceContext)} className={className} />;
}
