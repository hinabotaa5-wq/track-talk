"use client";

// 英語表示では辞書の読み込み状態によらず英語で出す（本体 #1834）。日本語表示は従来どおり。
// /en 配下の URL は英語の入口なので、ブラウザ言語が日本語でも英語の404を出す（本体 #2096）。
// /en 配下はブラウザ言語によらず英語で表示する（本体 #2421、LocaleProvider の isEnglishPath）。それ以外はブラウザ言語の自動判定で決まる。
import Link from "next/link";
import { usePathname } from "next/navigation";
import { useLocale } from "@/components/locale-provider";

export default function NotFound() {
  const locale = useLocale();
  const pathname = usePathname();
  const en = locale === "en" || pathname === "/en" || (pathname?.startsWith("/en/") ?? false);
  return (
    <div className="space-y-3">
      <h1 className="text-2xl font-bold">{en ? "Page not found" : "ページが見つかりません"}</h1>
      <Link href="/coaching" className="inline-block text-blue-400 transition active:scale-[0.98]">{en ? "Back to top" : "トップへ戻る"}</Link>
    </div>
  );
}
