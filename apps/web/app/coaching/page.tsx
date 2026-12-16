import type { Metadata } from "next";
import { CoachingGate } from "@/components/coaching-gate";
import { coachingEnabled } from "@/lib/features";
import dynamic from "next/dynamic";
import { JsonLd } from "@/components/json-ld";
import { PageLoading } from "@/components/page-loading";
import { siteUrl } from "@/lib/site";
import { CoachingFaq, coachingFaqItems, coachingFaqItemsEn } from "./coaching-faq";
import { metadataDescriptionEn } from "@/lib/metadata-en";

// 特集コーチの解決は featured-body.tsx が実行時に行う（本体 #1193）。
// よくある質問は children として本体へ渡し、特集スライドの各パネル（コーチ1人分）に
// 一体で入れる（#1825）。サーバー側で描くため初期 HTML に FAQ 文言が残る。
// 読み込み中はストップウォッチのみとし、FAQ は globals.css の規則で隠す。
const CoachingBody = dynamic(() => import("./featured-body"), {
  loading: () => <PageLoading screen />,
});

const coachingDescription = "トラックトーク（TrackTalk）の陸上フォーム診断。走りの動画を1本送ると、コーチが動画添削で良い点・直す点・おすすめのドリル・コーチなら明日から何をするかを48時間以内に返します。"; // i18n-data

export const metadata: Metadata = {
  title: "動画で陸上フォーム診断",
  description: coachingDescription,
  alternates: { canonical: "/coaching" },
  openGraph: {
    title: "動画で陸上フォーム診断｜TrackTalk",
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
        <CoachingBody>{coachingEnabled ? <CoachingFaq /> : null}</CoachingBody>
      </CoachingGate>
      {coachingEnabled ? (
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
              "@type": "Service",
              name: "Track and field form review (video review)",
              serviceType: "Track and field form review",
              provider: { "@type": "Organization", name: "TrackTalk", url: siteUrl },
              areaServed: "JP",
              url: `${siteUrl}/coaching`,
              description: metadataDescriptionEn[coachingDescription],
              inLanguage: "en",
            },
            {
              "@type": "FAQPage",
              inLanguage: "ja",
              mainEntity: coachingFaqItems.map(({ question, answer }) => ({
                "@type": "Question",
                name: question,
                acceptedAnswer: { "@type": "Answer", text: answer },
              })),
            },
            {
              "@type": "FAQPage",
              inLanguage: "en",
              mainEntity: coachingFaqItemsEn.map(({ question, answer }) => ({
                "@type": "Question",
                name: question,
                acceptedAnswer: { "@type": "Answer", text: answer },
              })),
            },
          ],
          }} />
      ) : null}
    </>
  );
}
