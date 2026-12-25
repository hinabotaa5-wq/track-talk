import { Suspense } from "react";
import { PurchaseSourceEntry } from "./purchase-source-entry";
import { CoachingGate } from "@/components/coaching-gate";
import { coachingEnabled } from "@/lib/features";
import { publicPreview } from "./public-preview";
import CoachingBody from "./featured-body";
import { JsonLd } from "@/components/json-ld";
import type { Locale } from "@/lib/i18n";
import { coachingDescription, siteUrl } from "@/lib/site";
import { CoachingFaq, coachingFaqItems, coachingFaqItemsEn } from "./coaching-faq";
import { metadataDescriptionEn } from "@/lib/metadata-en";

// 文言は表示言語に合わせて画面側で描く（本体 #530）。
// 下部ナビの「コーチ」と /coaches のリダイレクトはこの特集ページを開く。
// 特集ページの公開にはコーチング全体のフラグを使う（本体 #1262）。
export async function coachingScreen(locale: Locale) {
  const preview = coachingEnabled ? await publicPreview(locale) : null;
  return (
    <>
      {coachingEnabled && <Suspense fallback={null}><PurchaseSourceEntry /></Suspense>}
      <CoachingGate announceVideoReviewStart open={coachingEnabled}>
        <CoachingBody initialCoaches={preview?.coaches} preview={preview ? <>{preview.preview}<CoachingFaq english={locale === "en"} /></> : null}>
          {coachingEnabled ? <CoachingFaq /> : null}
        </CoachingBody>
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
