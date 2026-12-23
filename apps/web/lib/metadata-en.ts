// 英語の共有プレビューには /en と /en/coaching を使う。
// 日本語 URL を英語ブラウザで開いた場合は LocaleProvider が metadata を差し替える。
export const siteTitleEn = "TrackTalk | Track & field form diagnosis service";
export const coachingTitleEn = "Track form review by video";
export const siteDescriptionEn =
  "TrackTalk is a track and field form-review service. Send a video of your running and a coach replies within 48 hours with what is working, what to fix, and recommended drills.";

export const metadataDescriptionEn: Record<string, string> = {
  "トラックトーク（TrackTalk）は、陸上競技のフォーム診断サービス。走りの動画を送ると、コーチが動画添削でフォームの良い点・直す点・おすすめのドリルを48時間以内に返します。": siteDescriptionEn,
  "トラックトーク（TrackTalk）の陸上フォーム診断。走りの動画を1本送ると、コーチが動画添削で良い点・直す点・おすすめのドリル・コーチなら明日から何をするかを48時間以内に返します。":
    "TrackTalk track and field form review. Send one video of your running and a coach replies within 48 hours with what is working, what to fix, recommended drills, and what to do starting tomorrow.",
  "陸上の経験を、次の一歩を支えるアドバイスに。TrackTalkのコーチの役割と、スタンダードの仕組みを紹介します。":
    "Turn your track and field experience into advice that supports an athlete's next step. About the coach role and how Standard reviews work on TrackTalk.",
  "コーチの受け取り口座（Stripe）の登録手順。事業形態・業種・ウェブサイト・商品の説明の入力例と、完了の確認方法を案内します。":
    "How coaches in Japan register a Stripe payout account, with examples for business type, industry, website and product description.",
  "これから開かれる世界陸上・オリンピックなどの国際大会の開催地と日程の一覧です。":
    "Upcoming hosts and dates for international championships such as the World Athletics Championships and the Olympic Games.",
  "インターハイ・インカレ・日本選手権・駅伝・マラソンなど、今シーズンの国内主要大会と国際大会の日程を月ごとにまとめています。":
    "Major US meets and international competitions, organized by month.",
  "TrackTalkの運営者と、ログインせずに利用できるお問い合わせ先。":
    "The TrackTalk operator and how to contact us without signing in.",
  "TrackTalkの投稿・大会・メモ・ケガの使い方とコーチ登録の案内。":
    "How to use TrackTalk posts, competitions, memos and injury tracking, and how to register as a coach.",
  "TrackTalkの投稿・大会・メモの使い方とコーチ登録の案内。":
    "How to use TrackTalk posts, competitions and memos, and how to register as a coach.",
  "TrackTalk のコミュニティガイドライン": "TrackTalk Community Guidelines",
  "TrackTalk が利用しているオープンソースソフトウェアと、それぞれのライセンスの一覧。":
    "A list of the open source software TrackTalk uses and the license of each.",
  "TrackTalk の運営者が販売するスタンダード・プレミアムについての特定商取引法に基づく表記。":
    "Disclosure under Japan's Act on Specified Commercial Transactions for Standard and Premium reviews sold by the TrackTalk operator.",
  "TrackTalk の継続プランについて、運営者が取引デジタルプラットフォーム消費者保護法第3条に基づいて講じている措置。":
    "Measures taken by the operator under Article 3 of Japan's Act on the Protection of Consumers Using Digital Platforms, for TrackTalk plans.",
  "これから開かれる陸上競技の練習相手の募集を、都道府県と種目で探せます。":
    "Find upcoming track and field training-partner listings by prefecture and event.",
  // /privacy は日本向け文書。米国向けは /legal/us-privacy（英語の説明文をそのまま持つ）で、
  // ここに "(United States)" と付けると日本向け文書を米国向けと誤表示する（英語化残件）。
  "TrackTalk のプライバシーポリシー": "TrackTalk Privacy Policy",
  "肉離れ・捻挫・シンスプリント・ジャンパー膝など、同じケガをした陸上選手が集まるグループ。復帰までの目安や、みんなが意識的にやったこと、次の人への一言を見られます。":
    "Groups for track athletes with the same injury, such as muscle strains, sprains, shin splints, and jumper's knee. See typical recovery times, what people focused on, and notes for the next person.",
  "ケガをしたときの状況と、復帰までにやったことを、共有のグループの回答から匿名で集計。まだケガをしていない人の予防に役立てます。":
    "How injuries happened and what people did to recover, aggregated anonymously from sharing-group answers. Helps people who haven't been injured prevent injuries.",
  "購入すると、紹介コードが発行されます。友達が初回購入でそのコードを使うと友達は20%OFF、あなたには友達1人ごとに20%OFFクーポン1枚がプレゼントされます。クーポンに最低利用額・割引上限はありません。有効期限は、有効化されてから6か月です。":
    "Buy a review and get a referral code. When a friend uses it on their first purchase, they get 20% OFF and you receive one 20% OFF coupon for each friend, with no minimum purchase or discount cap, valid for six months after activation.",
  "TrackTalkの利用条件と、コーチの登録に関する規約。":
    "TrackTalk terms of use and coach registration terms. US residents: see the Terms of Service (United States).",
};

const japaneseText = /[぀-ヿ㐀-鿿]/;

// 英語表示のときに meta タグを英語へ差し替える。対応表に無い日本語の説明文は
// 日本語を残さずサイト説明の英語版に寄せる。もともと英語の説明文（英語の投稿・
// 英語の法務ページなど）は上書きしない（英語化残件）。
export function applyEnglishMetadata(doc: Document, translateTitle: (title: string) => string): void {
  const selectors = [
    'meta[name="description"]',
    'meta[property="og:description"]',
    'meta[name="twitter:description"]',
  ];
  for (const selector of selectors) {
    const el = doc.querySelector(selector);
    const content = el?.getAttribute("content");
    if (el && content && japaneseText.test(content)) {
      el.setAttribute("content", metadataDescriptionEn[content] ?? siteDescriptionEn);
    }
  }
  for (const selector of ['meta[property="og:title"]', 'meta[name="twitter:title"]']) {
    const el = doc.querySelector(selector);
    const content = el?.getAttribute("content");
    if (el && content && japaneseText.test(content)) el.setAttribute("content", translateTitle(content));
  }
  const ogLocale = doc.querySelector('meta[property="og:locale"]');
  if (ogLocale) ogLocale.setAttribute("content", "en_US");
}
