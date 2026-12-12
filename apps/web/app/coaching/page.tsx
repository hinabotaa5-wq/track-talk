import type { Metadata } from "next";
import { CoachingGate } from "@/components/coaching-gate";
import { coachingEnabled } from "@/lib/features";
import dynamic from "next/dynamic";
import { JsonLd } from "@/components/json-ld";
import { PageLoading } from "@/components/page-loading";
import { siteUrl } from "@/lib/site";
import { CoachingFaq, coachingFaqItems } from "./coaching-faq";
import { CoachingFaqSwipe } from "./coaching-faq-swipe";

// 特集コーチの解決は featured-body.tsx が実行時に行う（本体 #1193）。
// 読み込み中もストップウォッチを出し、下の FAQ が画面の先頭に出ないようにする
// （FAQ は本体の外にあるため、本体が空の間は先頭に描かれてしまう。globals.css 参照）。
const CoachingBody = dynamic(() => import("./featured-body"), {
  loading: () => <PageLoading screen />,
});

const coachingDescription = "トラックトーク（TrackTalk）の陸上フォーム診断。走りの動画を1本送ると、コーチが動画添削で良い点・直す点・おすすめのドリル・コーチなら明日から何をするかを48時間以内に返します。"; // i18n-data

export const metadata: Metadata = {
  title: "動画で陸上フォーム診断", // i18n-data
  description: coachingDescription,
  alternates: { canonical: "/coaching" },
  openGraph: {
    title: "動画で陸上フォーム診断｜TrackTalk", // i18n-data
    description: coachingDescription,
  },
};

// 文言は表示言語に合わせて画面側で描く（本体 #530）。
// 下部ナビの「コーチ」と /coaches のリダイレクトはこの特集ページを開く。
// 特集ページの公開にはコーチング全体のフラグを使う（本体 #1262）。
export default function Page() {
  return (
    <>
      <CoachingGate announceVideoReviewStart open={coachingEnabled}>
        <CoachingBody />
      </CoachingGate>
      {coachingEnabled ? (
        <>
          <CoachingFaqSwipe>
            <CoachingFaq />
          </CoachingFaqSwipe>
          <JsonLd data={{
            "@context": "https://schema.org",
            "@graph": [
              {
                "@type": "Service",
                name: "陸上フォーム診断（動画添削）", // i18n-data
                serviceType: "陸上競技のフォーム診断", // i18n-data
                provider: { "@type": "Organization", name: "TrackTalk", url: siteUrl },
                areaServed: "JP",
                url: `${siteUrl}/coaching`,
                description: coachingDescription,
                inLanguage: "ja",
              },
              {
                "@type": "FAQPage",
                mainEntity: coachingFaqItems.map(({ question, answer }) => ({
                  "@type": "Question",
                  name: question,
                  acceptedAnswer: { "@type": "Answer", text: answer },
                })),
              },
            ],
          }} />
        </>
      ) : null}
    </>
  );
}
