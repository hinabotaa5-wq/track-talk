import type { Metadata } from "next";
import { ReferralGuideView } from "./page-view";

export const metadata: Metadata = {
  title: "2人に紹介すると25%OFFクーポン",
  description: "購入すると、紹介コードが発行されます。そのコードで友達2人が購入すると、紹介してくれた方に25%OFFクーポン1枚がプレゼントされます。クーポンに最低利用額・割引上限はありません。有効期限は、プレゼントされてから6か月です。",
};

// 文言は表示言語に合わせて画面側で描く（本体 #530）。
export default function Page() {
  return <ReferralGuideView />;
}
