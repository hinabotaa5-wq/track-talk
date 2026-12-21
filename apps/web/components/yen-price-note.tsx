"use client";

// 英語表示のときだけ、価格の通貨が居住国で決まることを明示する（本体 #1835）。日本語表示は従来どおり出さない。
// 特集ページは未ログインの英語表示でドル（API の米国見積もり・税別）を見せるようになったため、
// 円だけを前提にした「換算しない」という文面をやめ、円とドルの両方の条件を書く（[米国表示] 英語表示のドル表示）。
// クライアント側で独自のレート・丸めは作らない（ドルは API の米国見積もりそのもの）。
import { useLocale } from "@/components/locale-provider";

export function YenPriceNote() {
  const locale = useLocale();
  if (locale !== "en") return null;
  return (
    <div lang="en" className="rounded-lg border border-white/20 bg-white/5 p-2 text-xs leading-relaxed text-slate-200">
      Prices in U.S. dollars ($) are for customers residing in the U.S. and do not include sales tax; tax is shown at checkout. Prices in yen (¥) are for customers residing in Japan and include tax. The currency follows the country of residence on your account. Before you sign in, U.S. dollar prices are shown.
    </div>
  );
}
