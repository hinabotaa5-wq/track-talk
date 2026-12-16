"use client";

// 全体エラー画面は LocaleProvider の外で描かれるため、辞書（L）は未読込のことがある。
// not-found と同じく、ブラウザ言語の判定だけで英語／日本語を出し分ける（英語化残件）。
import { detectBrowserLocale } from "@/lib/i18n";

export default function GlobalError({ reset }: { error: Error & { digest?: string }; reset: () => void }) {
  const en = detectBrowserLocale() === "en";
  return (
    <html lang={en ? "en" : "ja"}>
      <body className="mx-auto min-h-screen max-w-5xl bg-surface px-4 py-6 text-slate-100">
        <h1 className="text-2xl font-bold">{en ? "Can't display the page" : "ページを表示できません"}</h1>
        <p className="mt-3 text-sm text-slate-200">{en ? "Please try again in a little while." : "しばらくしてからもう一度試してください。"}</p>
        <button type="button" onClick={reset} className="mt-3 text-blue-400 transition active:scale-[0.98]">{en ? "Reload" : "再読み込み"}</button>
        {/* アプリ全体の表示に失敗したときの画面なので、Link ではなく通常のリンクで読み込み直す（全体監査 #1418）。 */}
        <a href="/coaching" className="mt-3 block text-sm text-blue-400 underline transition active:scale-[0.98]">{en ? "Browse coaches" : "コーチ一覧へ"}</a>
      </body>
    </html>
  );
}
