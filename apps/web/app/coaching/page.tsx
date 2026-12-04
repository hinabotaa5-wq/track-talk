import type { Metadata } from "next";
import { CoachingGate } from "@/components/coaching-gate";
import { coachingCoachListEnabled, coachingEnabled, featuredCoachIDs } from "@/lib/features";
import dynamic from "next/dynamic";

// 特集ページとコーチ一覧は、ビルド時の環境変数でどちらか一方だけを出す。出さない側の部品（一覧のタブの
// アニメーション用ライブラリなど）を起動時の JS に含めないよう、条件をビルド時に決まる環境変数そのものにして
// 使う側だけを読み込む（本体 #1165）。サーバー側で描くので、初期 HTML の中身と表示は従来と同じ。
// 特集コーチの並び（カンマ区切りの解釈）は featured-body.tsx が lib/features.ts の featuredCoachIDs で決める。
const CoachingBody = process.env.NEXT_PUBLIC_COACHING_FEATURED_COACH_ID
  ? dynamic(() => import("./featured-body"))
  : dynamic(() => import("../coaches/page-view").then((m) => m.CoachesView));

// 開始の告知・特集コーチ・公開フラグはどれもビルド時の NEXT_PUBLIC_ 環境変数で決まり、サーバー側で利用者や
// クエリ（?tab= など）によって変わる部分はない。コーチ情報・価格は画面側が開いたあとに API から読む。
// そのため毎回描かずに静的にし、端（Netlify）でキャッシュする（本体 #1165。next.config.ts の headers も参照）。

// 特集モード（本体 #985）では、一覧ではなく特集コーチの紹介と依頼の入口の説明にする。
export const metadata: Metadata = {
  title: "コーチング",
  description: featuredCoachIDs.length
    ? "トラックトーク（TrackTalk）のオンラインコーチング。走りの動画を1本送ると、コーチが良い点・直す点・おすすめのドリル・コーチなら明日から何をするかを24時間以内に返します。" // i18n-data
    : "トラックトーク（TrackTalk）のオンラインコーチングで見てくれるコーチの一覧です。記録・成績や指導経験を、依頼する前に確かめられます。", // i18n-data
};

// 文言は表示言語に合わせて画面側で描く（本体 #530）。
// 下部ナビの「コーチ」はこの一覧を開く。/coaches と同じ一覧画面を共有する（/coaches は next.config で /coaching へ転送）。
// 特集モードの間は一覧の代わりに特集ページを出す（本体 #985）。特集コーチが複数ならプロフィールを横スライドで切り替える（本体 #1063）。
// 一覧フラグのゲートはこのルートだけに掛け、配下（/coaching/new など）の現行ゲートは変えない。
export default function Page() {
  return (
    <CoachingGate announceVideoReviewStart open={coachingEnabled && coachingCoachListEnabled}>
      <CoachingBody />
    </CoachingGate>
  );
}
