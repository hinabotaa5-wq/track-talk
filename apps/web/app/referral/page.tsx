import type { Metadata } from "next";
import { ReferralGuideView } from "./page-view";

export const metadata: Metadata = {
  title: "友達もあなたも20%OFF",
  description: "購入すると、紹介コードが発行されます。友達が初回購入でそのコードを使うと友達は20%OFF、あなたには友達1人ごとに20%OFFクーポン1枚がプレゼントされます。クーポンに最低利用額・割引上限はありません。有効期限は、有効化されてから6か月です。",
};

// 文言は表示言語に合わせて画面側で描く（本体 #530）。
export default function Page() {
  return <ReferralGuideView />;
}
