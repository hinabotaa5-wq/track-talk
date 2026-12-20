"use client";

import { L } from "@/lib/i18n";

// 紹介特典の条件（本体 #2139）。紹介カードと紹介ページで同じ6項目を箇条書きで出す。
const referralConditionItems = [
  "友達の初回購入で友達も20%OFF",
  "あなたにも友達1人ごとに20%OFFクーポン1枚",
  "有効化から6か月",
  "本人のみ",
  "1回の申込に1枚まで",
  "クーポンとの併用不可",
];

export function ReferralConditionsList({ className }: { className?: string }) {
  return (
    <ul className={`list-disc space-y-0.5 pl-5 ${className ?? ""}`}>
      {referralConditionItems.map((item) => (
        <li key={item}>{L(item)}</li>
      ))}
    </ul>
  );
}
