"use client";
import { L } from "@/lib/i18n";

// キーボード操作でヘッダーの繰り返しを飛ばして本文へ移るためのリンク（WCAG 2.2 AA 2.4.1）。
// 普段は隠し、フォーカスを受けたときだけ画面左上に出す。行き先は layout の main#main-content。
export function SkipLink() {
  return (
    <a
      href="#main-content"
      className="sr-only focus:not-sr-only focus:absolute focus:left-4 focus:top-4 focus:z-[120] focus:rounded-full focus:bg-blue-500 focus:px-4 focus:py-2 focus:text-sm focus:font-semibold focus:text-pure-white"
    >
      {L("本文へ移動")}
    </a>
  );
}
