import Link from "next/link";

// 英語表示で日本語文書ページに来た人への案内（サーバー描画でも使うため
// フックなし）。米国居住者は英語文書（正式版）へ、日本居住者は明示リンク
// （?document=ja）で同意対象の日本語文書を読める形にする。
export function JapaneseLegalGuidance({ japaneseHref }: { japaneseHref?: string }) {
  return (
    <div lang="en" className="mx-auto max-w-2xl space-y-4">
      <h1 className="text-2xl font-bold">Terms and Privacy (United States)</h1>
      <p className="text-sm leading-7 text-slate-300">
        If you reside in the United States, the English documents below are the official
        terms that apply to you. If any Japanese version differs, the English version prevails.
      </p>
      <ul className="space-y-2 text-sm">
        <li><Link href="/legal/us-terms" className="text-blue-300 underline">Terms of Service (United States)</Link></li>
        <li><Link href="/legal/us-privacy" className="text-blue-300 underline">Privacy Policy (United States)</Link></li>
        <li><Link href="/legal/consumer-health-data-privacy" className="text-blue-300 underline">Consumer Health Data Privacy Policy</Link></li>
        <li><Link href="/legal/coach-addendum" className="text-blue-300 underline">Coach Contract Addendum (United States orders)</Link></li>
      </ul>
      {japaneseHref ? (
        <p className="text-sm leading-7 text-slate-300">
          The Japanese documents apply to residents of Japan.{" "}
          <Link href={japaneseHref} className="text-blue-300 underline">
            Read the Japanese document (for residents of Japan)
          </Link>
        </p>
      ) : null}
    </div>
  );
}
