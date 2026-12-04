import type { Metadata } from "next";
import { CoachingGate } from "@/components/coaching-gate";
import { coachingCoachListEnabled, coachingEnabled } from "@/lib/features";
import dynamic from "next/dynamic";

// 本体は常に特集の解決コンポーネント（featured-body.tsx）にする。特集ページとコーチ一覧のどちらを
// 出すかは、API の DB の特集指定を実行時に読んで決める（本体 #1193。以前はビルド時の環境変数で
// 切り替えていた）。出す側だけを読み込むコード分割（本体 #1165）は featured-body.tsx の側で保つ。
const CoachingBody = dynamic(() => import("./featured-body"));

// 特集モード（本体 #985）では、一覧ではなく特集コーチの紹介と依頼の入口の説明にする。
// 説明文は特集モード側の文言に統一する（本体 #1193）。一覧モードに戻っても文言は変わらない。
export const metadata: Metadata = {
  title: "コーチング",
  description: "トラックトーク（TrackTalk）のオンラインコーチング。走りの動画を1本送ると、コーチが良い点・直す点・おすすめのドリル・コーチなら明日から何をするかを24時間以内に返します。", // i18n-data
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
