"use client";

// 英語表示では辞書の読み込み状態によらず英語で出す（本体 #1834）。日本語表示は従来どおり。
import Link from "next/link";
import { useLocale } from "@/components/locale-provider";

export default function NotFound() {
  const locale = useLocale();
  const en = locale === "en";
  return (
    <div className="space-y-3">
      <h1 className="text-2xl font-bold">{en ? "Page not found" : "ページが見つかりません"}</h1>
      <Link href="/coaching" className="inline-block text-blue-400 transition active:scale-[0.98]">{en ? "Back to top" : "トップへ戻る"}</Link>
    </div>
  );
}
