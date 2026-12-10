import type { Metadata } from "next";
import { injuryEnabled } from "@/lib/features";
import { GuideView } from "./page-view";

export const metadata: Metadata = {
  title: "利用ガイド",
  description: injuryEnabled
    ? "TrackTalkの投稿・大会・メモ・ケガの使い方とコーチ登録の案内。"
    : "TrackTalkの投稿・大会・メモの使い方とコーチ登録の案内。",
};

// 文言は表示言語に合わせて画面側で描く（本体 #530）。
export default function Page() {
  return <GuideView />;
}
