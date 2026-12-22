import { L, type Locale } from "@/lib/i18n";
import type { ConfirmRow } from "@/lib/purchase-confirm";

// 米国開放（US-06）の画面文言・メール文面・告知文面の正本。
// 表示言語はブラウザ自動判定のみ（手動セレクタなし）。画面文言は L() で日英を切り替え、
// メール・告知は受信者の言語を引数で受けて同じ文面を出す。
// 効果・医療効果の保証表現は入れない（下の forbiddenGuaranteePhrases でテストが検出する）。

export const healthInfoNoticeJa =
  "怪我や病歴など医療情報は書かないでください。フォームの相談に絞ってください。";
export const healthInfoNoticeEn =
  "Please do not write medical information such as injuries or medical history. Keep your message focused on your running form.";

export function healthInfoNotice(): string {
  return L(healthInfoNoticeJa);
}

export function medicalDisclaimer(): string {
  return L("医療上の診断ではありません。");
}

export function ageRequirementNotice(): string {
  return L("米国在住の方は、18歳以上（アラバマ州・ネブラスカ州は19歳以上、ミシシッピ州は21歳以上）の方のみ申し込めます。");
}

export function answerWindowNotice(): string {
  return L("48時間の起算は、決済を確認した依頼がコーチの対応中一覧に表示された時刻からです。再提出した場合は、再提出から48時間後が新しい返却期限です。");
}

export function refundConditionNotice(): string {
  return L("コーチが対応を始める前はキャンセルでき、全額を返金します。期限までに回答が返らない場合やコーチが辞退した場合も全額を返金します。着手後の利用者都合によるキャンセルはできません。");
}

// 米国購入の確認画面行。P（価格）・C（クーポン）・税・A（総額）を分け、
// A = P - C + T を表示額＝請求額として出す。税は米国向け表示のみ別途徴収として示す。
export type UsConfirmInput = {
  price: string;
  coupon: string;
  tax: string;
  total: string;
  // 割引 C の種類。紹介コード割引は日本の申込みと同じ「紹介コード割引（20%OFF）」の見出しで出す
  // （本体 #2172）。未指定はクーポン。金額（C）そのものはどちらでも同じ扱い。
  discountKind?: "coupon" | "referral";
  // 割引がないとき（C=0）は割引の行を出さない（本番点検 12/22：「Coupon −$0.00」が常に出ていた）。未指定は出す。
  hasDiscount?: boolean;
};

export function usConfirmRows({ price, coupon, tax, total, discountKind = "coupon", hasDiscount = true }: UsConfirmInput): ConfirmRow[] {
  return [
    { label: L("価格"), value: price },
    ...(hasDiscount ? [{ label: discountKind === "referral" ? L("紹介コード割引（20%OFF）") : L("クーポン"), value: coupon }] : []),
    // 税は価格に上乗せして総額に含める（A = P - C + T）。「別途徴収」は総額と別に払うように読めたので言い換える（本番点検 12/22）。
    { label: L("税"), value: L("{v0}（価格に加算）", { v0: tax }) },
    { label: L("総額"), value: L("{v0}（表示額がそのまま請求額です）", { v0: total }) },
    { label: L("返金条件"), value: refundConditionNotice() },
    { label: L("回答期限"), value: answerWindowNotice() },
    { label: L("年齢要件"), value: ageRequirementNotice() },
    { label: L("医療免責"), value: medicalDisclaimer() },
  ];
}

// sales tax 見積り（US配線 A07）で購入できない場合の確認画面文言。
// 州別の販売停止時には、購入できないことが分かる表示にする。
export function usTaxQuoteErrorMessage(code: string, reasons: readonly string[] = []): string {
  if (code === "sales_tax_state_suspended" && reasons.includes("health_data_state_suspended")) {
    return L("売上税と健康データ保護への対応が完了するまで、この州ではお申し込みいただけません。");
  }
  // 紹介コードが使えないときは税の問題ではないので、紹介コードのことだと分かる文にする（本番点検 12/22）。
  // API のコードは referral_discount_unavailable:<理由>。
  if (code.startsWith("referral_discount_unavailable")) {
    switch (code.slice("referral_discount_unavailable:".length)) {
      case "self":
        return L("自分の紹介コードは使えません。紹介コード欄を空にすると、定価で税額を確認できます。");
      case "not_first_purchase":
        return L("紹介コードの20%割引は初回購入だけ使えます。紹介コード欄を空にすると、定価で税額を確認できます。");
      case "already_counted":
        return L("この紹介コードの紹介者には、あなたの購入がすでに数えられているため、割引は使えません。紹介コード欄を空にすると、定価で税額を確認できます。");
      default:
        return L("この紹介コードは使えません。紹介コード欄を空にすると、定価で税額を確認できます。");
    }
  }
  switch (code) {
    case "discount_stacking_not_allowed":
      return L("紹介コードの20%割引とクーポンは併用できません。どちらか1つを選んでください");
    case "health_data_state_suspended":
      return L("健康データ保護への対応が完了するまで、この州ではお申し込みいただけません。");
    case "sales_tax_state_suspended":
    case "sales_tax_state_undetermined":
    case "sales_tax_registration_required":
    case "state_sale_held":
      return L("この州では現在お申し込みを受け付けていません。購入できません。");
    case "sales_tax_rate_unavailable":
    case "sales_tax_unavailable":
      return L("税額を計算できないため、現在お申し込みいただけません");
    case "coupon_unavailable":
      return L("使えるクーポンがありません。別のお支払い方法を選んでください。");
    case "price_unconfirmed":
      return L("価格未確定のため、このコーチには申し込めません");
    case "billing_address_invalid":
      return L("請求先住所を確認してください");
    default:
      return L("税額を確認できませんでした。入力内容を確認して、もう一度お試しください。");
  }
}

// メール文面。件名・本文とも日英を用意し、保証表現・医療効果表現は入れない。
// 送信配線（R-21）：実際に送るのは注文受付と返金だけ。回答到着・内容確認・
// 開始お知らせは送らない（ベル／プッシュのみ、日本語ユーザーと同条件）。
// 画面で「メールで届く」と案内しないこと。
export type UsEmailKind =
  | "orderConfirmed"
  | "answerReady"
  | "clarificationRequested"
  | "refundIssued"
  | "announcement";

export type UsEmail = { subject: string; body: string };

const emails: Record<UsEmailKind, Record<Locale, UsEmail>> = {
  orderConfirmed: {
    ja: {
      subject: "申込みを受け付けました",
      body: "申込みを受け付けました。48時間の起算は、決済を確認した依頼がコーチの対応中一覧に表示された時刻からです。この申込みは1回分で、自動更新や定期課金はありません。フォーム診断は医療上の診断ではありません。",
    },
    en: {
      subject: "Your request has been received",
      body: "Your request has been received. The 48-hour answer period starts when your paid request appears in the coach's queue. This is a one-time purchase with no automatic renewal or recurring charge. Form diagnosis is not a medical diagnosis.",
    },
  },
  answerReady: {
    ja: {
      subject: "コーチの回答が届きました",
      body: "コーチの回答が届きました。依頼画面から確認してください。回答はフォームと技術に関する助言で、医療上の診断ではありません。",
    },
    en: {
      subject: "Your coach's answer is ready",
      body: "Your coach's answer is ready. Open your request to read it. The answer is advice about form and technique, not a medical diagnosis.",
    },
  },
  clarificationRequested: {
    ja: {
      subject: "コーチから内容確認の質問が届きました",
      body: `コーチから内容確認の質問が届きました。24時間以内に補足を送ると、その内容で添削が進みます。${healthInfoNoticeJa}`,
    },
    en: {
      subject: "Your coach has a clarifying question",
      body: `Your coach has a clarifying question. Send your reply within 24 hours and the review will continue with it. ${healthInfoNoticeEn}`,
    },
  },
  refundIssued: {
    ja: {
      subject: "返金手続きを行いました",
      body: "返金手続きを行いました。カード会社への反映時期はカード会社によって異なります。クーポンを使った申込みでは、条件に応じてクーポンを戻します。",
    },
    en: {
      subject: "Your refund has been issued",
      body: "Your refund has been issued. When it appears depends on your card issuer. If you used a coupon, it is returned where the conditions apply.",
    },
  },
  announcement: {
    ja: {
      subject: "米国在住の方への申込み受付を開始しました",
      body: "TrackTalkは米国在住の方への申込み受付を開始しました。走りの動画を送ると、選んだコーチがフォームの良い点・直す点・おすすめのドリルを48時間以内に返します。価格はコーチごとに異なり、申込みは1回分で自動更新はありません。フォーム診断は医療上の診断ではありません。",
    },
    en: {
      subject: "TrackTalk is now open to athletes in the United States",
      body: "TrackTalk is now open to athletes in the United States. Send a video of your running and the coach you choose will reply within 48 hours with what is working, what to fix, and recommended drills. Prices are set by each coach, each purchase is one-time with no automatic renewal, and form diagnosis is not a medical diagnosis.",
    },
  },
};

export function usEmail(kind: UsEmailKind, locale: Locale): UsEmail {
  return emails[kind][locale];
}

export function allUsCopyText(): string {
  return [
    healthInfoNoticeJa,
    healthInfoNoticeEn,
    ...Object.values(emails).flatMap((byLocale) =>
      Object.values(byLocale).flatMap((mail) => [mail.subject, mail.body]),
    ),
  ].join("\n");
}

// 効果・医療効果の保証と受け取れる表現。文面に混入したらテストで落とす。
export const forbiddenGuaranteePhrases = [
  "必ず速くな",
  "記録が伸びることを保証",
  "効果を保証",
  "治ります",
  "治る",
  "回復します",
  "guaranteed to make you faster",
  "guarantee results",
  "will cure",
  "will heal",
  "medically proven",
] as const;
