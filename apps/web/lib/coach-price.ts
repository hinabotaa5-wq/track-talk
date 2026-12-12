import type { BasePrice, PriceQuotes } from "@/lib/base-price";
import { displayYenPerUsd } from "@/lib/format";
import { L } from "@/lib/i18n";

// CM-02: 申請・保存の正はbase_price。price_yenは既存国内経路との互換スナップショット。
// 下の固定レート入力関数は旧クライアント互換用。現在の申請画面はbase-price.tsを使う。

export type CoachPricePlan = "standard" | "premium";

type CoachPriceApplication = {
 base_price?: BasePrice;
  id: string;
  plan: CoachPricePlan;
  price_yen: number;
  source: "price" | "coach_apply";
  status: "pending" | "approved" | "applied" | "withdrawn" | "superseded" | "rejected";
  created_at: string;
  updated_at: string;
  approved_at: string | null;
  applied_at: string | null;
  // 却下（本体 #1551）。理由は任意。
  rejected_at?: string | null;
  rejection_reason?: string | null;
};

export type CoachPricePlanState = {
 base_price?: BasePrice | null;
 quotes?: PriceQuotes["standard"];
  plan: CoachPricePlan;
  // いま有効な価格。プレミアムは未設定なら null。
  price_yen: number | null;
  // スタンダードで価格が未設定（共通の価格で受け付けている）か。
  is_default: boolean;
  pending: CoachPriceApplication | null;
  approved: CoachPriceApplication | null;
  // そのプランの最新の却下（本体 #1551）。承認待ちがあるときは画面で出さない。
  rejected?: CoachPriceApplication | null;
};

export type CoachPrices = { plans: CoachPricePlanState[]; min_price_yen: number; default_price_yen: number };

export type AdminCoachPriceApplication = {
 base_price?: BasePrice;
  id: string;
  coach_id: string;
  coach_name: string;
  coach_status: string;
  coach_country_code: string;
  plan: CoachPricePlan;
  price_yen: number;
  current_price_yen: number | null;
  source: "price" | "coach_apply";
  status: "pending" | "approved" | "applied" | "rejected";
  created_at: string;
  updated_at: string;
  approved_at: string | null;
  approved_by_id: string | null;
  applied_at: string | null;
  rejected_at: string | null;
  rejected_by_id: string | null;
  rejection_reason: string | null;
};

export const coachPriceMinYen = 500;

// プレミアム価格が未設定で、本人がまだ何もしていない（承認待ちの申請も、承認済み・切り替え待ちも無い）か（本体 #1233）。
// 取得できていない・プレミアムの行が無いときは false（不明を未設定と断定しない）。
export function premiumPriceUnset(prices: CoachPrices | null | undefined): boolean {
  const premium = prices?.plans?.find((p) => p.plan === "premium");
  return !!premium && premium.price_yen === null && premium.pending === null && premium.approved === null;
}

export const coachPricePlanLabels: Record<CoachPricePlan, string> = {
  get standard() { return L("スタンダード"); },
  get premium() { return L("プレミアム"); },
};

export const coachPricePlanDescriptions: Record<CoachPricePlan, string> = {
  get standard() { return L("動画1本への添削です。良い点・直す点・おすすめのドリル・コーチなら明日から何をするかを、48時間以内に文章で返します。価格は1回分の金額です。"); },
  get premium() { return L("動画を合計6本まで、テーマ（スタートや練習内容など）ごとに分けて送ってもらいます。テーマごとに文章で回答し、最後に全体のまとめを返します。価格は6本分まとめての金額です。"); },
};

// 金額の入力を円の整数に直す。空欄は null、読めない値は NaN。全角数字・カンマ・「円」は許す。
export function parseYenInput(raw: string): number | null {
  const v = raw.replace(/[,，円¥￥\s]/g, "").replace(/[０-９]/g, (c) => String.fromCharCode(c.charCodeAt(0) - 0xfee0));
  if (v === "") return null;
  return /^\d+$/.test(v) ? Number(v) : NaN;
}

// ---- 外貨での入力（本体 #1251、運営者決定 2026-12-05 案B）----
// 外貨で入力できるのは入力画面だけ。送信・保存・承認・課金・報酬は従来どおり円の整数のみで、
// 換算は送信直前に Web 側で行い、換算後の円額を既存の price_yen／desired_*_price_yen に入れて送る。
// 入力中のプレビューと送信額は同じ convertPriceToYen で計算する（不一致を作らない）。

export type PriceCurrency = "JPY" | "USD" | "GBP" | "CAD" | "AUD";

export const priceCurrencies: PriceCurrency[] = ["JPY", "USD", "GBP", "CAD", "AUD"];

// 1単位あたりの円（固定レート）。USD は表示換算（本体 #1085）の displayYenPerUsd を単一の出典として参照する。
// レートの変更はこの定数（USD は format.ts）を直す PR でのみ行い、外部 API からは取らない。
// CAD は補足2（運営者決定 2026-12-05 12:10）で ¥115。
const yenPerGbp = 210;
const yenPerCad = 115;
const yenPerAud = 105;

export const yenPerUnit: Record<PriceCurrency, number> = {
  JPY: 1,
  USD: displayYenPerUsd,
  GBP: yenPerGbp,
  CAD: yenPerCad,
  AUD: yenPerAud,
};

export const priceCurrencyLabels: Record<PriceCurrency, string> = {
  get JPY() { return L("円（JPY）"); },
  get USD() { return L("ドル（USD）"); },
  get GBP() { return L("ポンド（GBP）"); },
  get CAD() { return L("カナダドル（CAD）"); },
  get AUD() { return L("オーストラリアドル（AUD）"); },
};

// ラベルの「（円）」の差し替え用の短い通貨名。
export const priceCurrencyUnits: Record<PriceCurrency, string> = {
  get JPY() { return L("円"); },
  get USD() { return L("ドル"); },
  get GBP() { return L("ポンド"); },
  get CAD() { return L("カナダドル"); },
  get AUD() { return L("オーストラリアドル"); },
};

const currencySymbols: Record<Exclude<PriceCurrency, "JPY">, string> = { USD: "$", GBP: "£", CAD: "C$", AUD: "A$" };

// 外貨額の入力を数値に直す。正規化は parseYenInput に揃え（全角数字・カンマ・空白）、全角の小数点も許す。
// 小数は2桁まで。空欄は null、読めない値・負数・0・小数3桁以上は NaN（呼び出し側で入力エラーを出す）。
export function parseForeignAmountInput(raw: string): number | null {
  const v = raw
    .replace(/[,，\s$＄£￡]/g, "")
    .replace(/[０-９]/g, (c) => String.fromCharCode(c.charCodeAt(0) - 0xfee0))
    .replace(/．/g, ".");
  if (v === "") return null;
  if (!/^\d+(\.\d{1,2})?$/.test(v)) return NaN;
  const amount = Number(v);
  return amount > 0 ? amount : NaN;
}

// 入力値を通貨に応じて読む。JPY は parseYenInput（整数のみ）、外貨は parseForeignAmountInput（小数2桁まで）。
export function parsePriceInput(raw: string, currency: PriceCurrency): number | null {
  return currency === "JPY" ? parseYenInput(raw) : parseForeignAmountInput(raw);
}

// 外貨額を円に換算する。円額 = 外貨額 × レート を1円単位で四捨五入（キリのいい額へのスナップはしない）。
// 浮動小数の誤差を避けるため、セント単位の整数にしてから掛ける（例：2.38 × 210 = 499.8 → 500）。
export function convertPriceToYen(amount: number, currency: PriceCurrency): number {
  if (currency === "JPY") return Math.round(amount);
  const cents = Math.round(amount * 100);
  return Math.round((cents * yenPerUnit[currency]) / 100);
}

// 国コードから通貨セレクタの初期値を決める。対象外・不正値は JPY。
export function currencyForCountry(countryCode: string): PriceCurrency {
  switch ((countryCode ?? "").trim().toUpperCase()) {
    case "US": return "USD";
    case "GB": return "GBP";
    case "CA": return "CAD";
    case "AU": return "AUD";
    default: return "JPY";
  }
}

// 適用レートの注記（例：「換算レート ¥160 = $1（固定）」）。
export function priceRateNote(currency: Exclude<PriceCurrency, "JPY">): string {
  return L("換算レート ¥{v0} = {v1}1（固定）", { v0: yenPerUnit[currency], v1: currencySymbols[currency] });
}

// 入力中のプレビュー用：外貨で読める値なら換算後の円額、そうでなければ null（JPY は常に null＝プレビューを出さない）。
export function previewYen(raw: string, currency: PriceCurrency): number | null {
  if (currency === "JPY") return null;
  const amount = parseForeignAmountInput(raw);
  return amount === null || Number.isNaN(amount) ? null : convertPriceToYen(amount, currency);
}
