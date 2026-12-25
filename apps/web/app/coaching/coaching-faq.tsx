import { ChevronDown } from "lucide-react";
import { CoachingFaqText } from "./coaching-faq-text";
import { ContextPurchaseLegalLinks } from "@/components/purchase-legal-links";

// 表示と FAQPage の共通正本。JSON-LD には日本語をそのまま渡す。
export const coachingFaqItems = [
  {
    question: "TrackTalkはどんなサービスですか？",
    answer: "陸上競技のフォーム診断です。動画を送ると、コーチが良い点・直す点・おすすめのドリルを返します。",
  },
  {
    question: "どうやって申し込みますか？",
    answer: "受付中のコーチを選び、動画と質問を送るだけです。回答は48時間以内。受付停止中のコーチには申し込めません。",
  },
  {
    question: "料金はいくらですか？",
    answer: "料金はコーチごとに異なります。各コーチのページに表示された料金をご確認ください。",
  },
  {
    question: "クーポンは使えますか？",
    answer: "友達が初回購入で紹介コードを使うと友達は20%OFF、紹介した方には友達1人ごとに20%OFFクーポン1枚を付与します（最低利用額・割引上限なし、期限は有効化から6か月、1回の申込みに1枚、紹介コード割引とクーポンは併用不可）。発行済みの25%OFFクーポン・固定額クーポンは発行時の条件で使えます。",
  },
  {
    question: "どこから申し込めますか？",
    answer: "日本、または米国45州とワシントンDC（WA・CT・NV・AK・COを除く）に居住する方が申し込めます。日本に居住する方のお支払いは日本で発行されたクレジットカードのみです。米国に居住する方が使うカードの発行国に制限はありません。",
  },
  {
    question: "回答はいつ返ってきますか？",
    answer: "スタンダードは動画1本。良い点・直す点・ドリル・明日からやることを48時間以内に返します。起算は、決済を確認した依頼がコーチの対応中一覧に表示された時刻。再提出した場合は再提出から48時間です。",
  },
  {
    question: "プレミアムとは何ですか？",
    answer: "プレミアム価格を設定したコーチのみ利用できます。動画は合計5本まで送り、動画ごとに書いた内容への回答が48時間以内に返ります。設定コーチがいない間は申し込めません。",
  },
  {
    question: "未成年でも申し込めますか？",
    answer: "アカウント登録は、日本に住む方は13歳以上、米国に住む方は18歳以上（州により19歳・21歳）です。日本に住む未成年者は、日本国内に住むコーチには保護者の許可を得て申し込めます。日本国外に住むコーチへの申込みは、18歳以上であることが確認できる方のみで、保護者の許可があっても未成年者は申し込めません。13歳未満の方は登録・申込みできません。",
  },
  {
    question: "医療関係の診断はできますか？",
    answer: "いいえ。フォームと技術の診断で、医療上の診断ではありません。ケガ・痛み・病気の相談は受け付けていません。",
  },
] as const;

// JSON-LD の英語版 FAQ（英語化残件）。画面の英訳（i18n-en.ts の辞書）と
// 同じ文にそろえる（coaching-faq.test.tsx が辞書と照合する）。
export const coachingFaqItemsEn = [
  {
    question: "What is TrackTalk?",
    answer: "Track & field form review. Send a video and a coach replies with strengths, fixes, and recommended drills.",
  },
  {
    question: "How do I request a review?",
    answer: "Pick a coach who is accepting requests and send your video and questions. Replies come within 48 hours. Paused coaches cannot be booked.",
  },
  {
    question: "How much does it cost?",
    answer: "Prices vary by coach. Please check the price shown on each coach's page.",
  },
  {
    question: "Can I use a coupon?",
    answer: "When a friend uses your code on their first purchase, they get 20% OFF and you receive one 20% OFF coupon for each friend, valid for 6 months after activation with no minimum purchase or discount cap. One coupon per request; the referral-code discount and coupons cannot be combined. Previously issued 25% OFF and fixed-value coupons keep their original terms.",
  },
  {
    question: "Where can I request a review from?",
    answer: "Residents of Japan, or of 45 U.S. states and Washington, DC (excluding WA, CT, NV, AK and CO), can request a review. Japan residents must pay with a Japan-issued credit card. There is no restriction on the issuing country of cards used by U.S. residents.",
  },
  {
    question: "When will I get my review?",
    answer: "Standard covers one video: strengths, fixes, drills, and what to do next, within 48 hours from when your paid request appears in the coach's queue. Resubmitting resets the 48 hours.",
  },
  {
    question: "What is Premium?",
    answer: "Only with coaches who have set a Premium price. Send up to five videos and get feedback on each video within 48 hours. If no coach offers it, it cannot be booked.",
  },
  {
    question: "Can minors request a review?",
    answer: "Account registration is open to residents of Japan aged 13 or older, and residents of the United States aged 18 or older (19 or 21 in some states). Minors residing in Japan may request a coach residing in Japan with a guardian's permission. Requests to a coach residing outside Japan are available only to buyers who are confirmed to be at least 18 years old; a minor may not place such a request even with a guardian's permission. Children under 13 may not register or request a review.",
  },
  {
    question: "Can you diagnose medical conditions?",
    answer: "No. This covers form and technique, not medical diagnosis. Injury, pain, and illness consultations are not handled.",
  },
] as const;

// 質問（タイトル）だけを出し、説明は折り畳む（運営者指示 2026-12-13）。
// details/summary なので初期 HTML に説明も残り、タップ・キーボードで開閉できる。
export function CoachingFaq({ english = false }: { english?: boolean } = {}) {
  return (
    // data-coaching-faq は、本体の読み込み中にこの節を隠すための印（globals.css）。
    <section aria-labelledby="coaching-faq" data-coaching-faq="" className="mx-auto max-w-md space-y-6 pb-32">
      <h2 id="coaching-faq" className="scroll-mt-20 text-xl font-bold">{english ? "Frequently asked questions" : <CoachingFaqText text="よくある質問" />}</h2>
      {(english ? coachingFaqItemsEn : coachingFaqItems).map(({ question, answer }) => (
        <details key={question} className="group border-b border-white/10 pb-4">
          <summary className="flex cursor-pointer list-none items-center justify-between gap-3 [&::-webkit-details-marker]:hidden">
            <h3 className="font-semibold">{english ? question : <CoachingFaqText text={question} />}</h3>
            <ChevronDown className="size-5 shrink-0 text-slate-400 transition-transform group-open:rotate-180 motion-reduce:transition-none" aria-hidden />
          </summary>
          <p className="mt-2 text-sm leading-7 text-slate-300">{english ? answer : <CoachingFaqText text={answer} />}</p>
        </details>
      ))}
      {/* 未ログインでも読めるよう、申込みの前に規約類へのリンクを置く（本番点検 12/22）。 */}
      <ContextPurchaseLegalLinks className="justify-center" />
    </section>
  );
}
