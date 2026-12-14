import { ChevronDown } from "lucide-react";
import { CoachingFaqText } from "./coaching-faq-text";
import { YenPriceNote } from "@/components/yen-price-note";

// 表示と FAQPage の共通正本。JSON-LD には日本語をそのまま渡す。
export const coachingFaqItems = [
  {
    question: "TrackTalkはどんなサービスですか？",
    answer: "陸上競技のフォーム診断サービスです。走りの動画を送ると、コーチが動画添削でフォームの良い点・直す点・おすすめのドリルを返します。",
  },
  {
    question: "どうやって申し込みますか？",
    answer: "受付中のコーチを選び、動画と質問内容を送ってください。決済を確認した依頼がコーチの対応中一覧に表示されると、コーチが見て回答し、48時間以内に返却します。受付を停止しているコーチには申し込めません。",
  },
  {
    question: "料金はいくらですか？",
    answer: "料金はコーチごとに異なります。各コーチのページと申込み画面に税込価格を表示します。コーチが設定できる料金の下限は500円です。紹介特典のクーポン（1枚1,000円割引、友達2人の購入で2枚付与）は、申込金額が3,000円以上のときに、1回の申込みに1枚まで使えます。有効期限は付与から6か月です。現在、申込みは日本に居住する方を対象とし、お支払いは日本で発行されたクレジットカードのみです。米国向け申込みの受付開始後は、米国（WA・CT・NV・AK・COの5州を除く45州とワシントンDC）に居住する方も対象とします。この5州に居住する方の申込みは現在受け付けていません。米国に居住する方が使うカードの発行国に制限はありません。",
  },
  {
    question: "回答はいつ返ってきますか？",
    answer: "スタンダードは動画1本への回答で、良い点・直す点・おすすめのドリル・コーチなら明日から何をするかを48時間以内に返します。48時間の起算は、決済を確認した依頼がコーチの対応中一覧に表示された時刻からです。再提出した場合は、再提出から48時間後が新しい返却期限です。",
  },
  {
    question: "プレミアムとは何ですか？",
    answer: "プレミアム価格を設定しているコーチがいる場合に、そのコーチで利用できます。設定しているコーチがいない間は申し込めません。合計6本までの動画をテーマ別グループに分けて送り、グループごとの回答と全体のまとめが返ってきます。回答は、決済を確認した依頼がコーチの対応中一覧に表示された時刻から48時間以内に返却します。",
  },
  {
    question: "医療関係の診断はできますか？",
    answer: "いいえ。フォームと技術に関する診断であり、医療上の診断ではありません。ケガや痛み、病気に関する相談には対応していません。",
  },
] as const;

// 質問（タイトル）だけを出し、説明は折り畳む（運営者指示 2026-12-13）。
// details/summary なので初期 HTML に説明も残り、タップ・キーボードで開閉できる。
export function CoachingFaq() {
  return (
    // data-coaching-faq は、本体の読み込み中にこの節を隠すための印（globals.css）。
    <section aria-labelledby="coaching-faq" data-coaching-faq="" className="mx-auto max-w-md space-y-6 pb-32">
      <h2 id="coaching-faq" className="text-xl font-bold"><CoachingFaqText text="よくある質問" /></h2>
      <YenPriceNote />
      {coachingFaqItems.map(({ question, answer }) => (
        <details key={question} className="group border-b border-white/10 pb-4">
          <summary className="flex cursor-pointer list-none items-center justify-between gap-3 [&::-webkit-details-marker]:hidden">
            <h3 className="font-semibold"><CoachingFaqText text={question} /></h3>
            <ChevronDown className="size-5 shrink-0 text-slate-400 transition-transform group-open:rotate-180 motion-reduce:transition-none" aria-hidden />
          </summary>
          <p className="mt-2 text-sm leading-7 text-slate-300"><CoachingFaqText text={answer} /></p>
        </details>
      ))}
    </section>
  );
}
