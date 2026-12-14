"use client";

// 英語表示のときだけ、円表示が日本居住者向けであることを明示する（本体 #1835）。
// 換算表示はしない（レート・丸めを発明しない運営者決定）。日本語表示は従来どおり。
import { useLocale } from "@/components/locale-provider";

export function YenPriceNote() {
  const locale = useLocale();
  if (locale !== "en") return null;
  return (
    <div lang="en" className="rounded-lg border border-white/20 bg-white/5 p-2 text-xs leading-relaxed text-slate-200">
      Prices shown in yen (¥) are for customers residing in Japan and include tax. They are not converted into other currencies.
    </div>
  );
}
