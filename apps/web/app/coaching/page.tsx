import type { Metadata } from "next";
import { CoachingGate } from "@/components/coaching-gate";
import { coachingEnabled } from "@/lib/features";
import dynamic from "next/dynamic";

// 特集コーチの解決は featured-body.tsx が実行時に行う（本体 #1193）。
const CoachingBody = dynamic(() => import("./featured-body"));

export const metadata: Metadata = {
  title: "コーチング",
  description: "トラックトーク（TrackTalk）のオンラインコーチング。走りの動画を1本送ると、コーチが良い点・直す点・おすすめのドリル・コーチなら明日から何をするかを24時間以内に返します。", // i18n-data
};

// 文言は表示言語に合わせて画面側で描く（本体 #530）。
// 下部ナビの「コーチ」と /coaches のリダイレクトはこの特集ページを開く。
// 特集ページの公開にはコーチング全体のフラグを使う（本体 #1262）。
export default function Page() {
  return (
    <CoachingGate announceVideoReviewStart open={coachingEnabled}>
      <CoachingBody />
    </CoachingGate>
  );
}
