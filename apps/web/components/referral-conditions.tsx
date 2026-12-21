"use client";

import { L } from "@/lib/i18n";

// 紹介特典の条件（#2142）。1個ずつ箇条書きで表示する。
const items = [
  "友達の初回購入は20%OFF",
  "あなたには友達1人ごとに20%OFFクーポン1枚",
  "有効化から6か月有効",
  "本人だけ使える",
  "1回の申込みに1枚まで",
  "紹介コードとの併用はできない",
];

export function ReferralConditions({ className = "text-sm leading-relaxed" }: { className?: string }) {
  return (
    <ul className={`list-disc space-y-0.5 pl-5 ${className}`}>
      {items.map((item) => (
        <li key={item}>{L(item)}</li>
      ))}
    </ul>
  );
}
