import { formatDateTime } from "@/lib/format";
import { L } from "@/lib/i18n";

export type BaseCurrency = "JPY" | "USD" | "GBP";
export type BasePrice = { currency: BaseCurrency; amount_minor: number };
export type PriceQuote = { currency: "JPY" | "USD"; amount_minor: number; available: boolean; reason?: string; rate_month?: string; rate_effective_at?: string };
export type PriceQuotes = Partial<Record<"standard" | "premium", Partial<Record<"JP" | "US", PriceQuote>>>>;
export const baseCurrencies: BaseCurrency[] = ["JPY", "USD", "GBP"];

export function baseCurrencyForCountry(country: string): BaseCurrency {
  return country === "US" ? "USD" : country === "GB" ? "GBP" : "JPY";
}

// Parse decimal text into minor units; never multiply a floating point amount.
function normalize(raw: string, currency: BaseCurrency): string {
 const text = raw.trim().replace(/[０-９，．￥＄￡]/g, (c) => c.normalize("NFKC"));
 const symbol = currency === "JPY" ? "¥" : currency === "USD" ? "$" : "£";
 const amount = text.startsWith(symbol) ? text.slice(1).trimStart()
   : currency === "JPY" && text.endsWith("円") ? text.slice(0, -1).trimEnd() : text;
 // コンマは3桁区切りだけを許可。小数コンマや途中の空白・通貨記号を連結しない。
 if (!/^(?:[0-9]+|[1-9][0-9]{0,2}(?:,[0-9]{3})+)(?:\.[0-9]{1,2})?$/.test(amount)) return "";
 return amount.replaceAll(",", "");
}

export function basePriceError(raw: string, currency: BaseCurrency): string {
 const text=normalize(raw, currency);
 if (!(currency === "JPY" ? /^\d{1,10}$/ : /^\d{1,10}(\.\d{1,2})?$/).test(text)) return currency === "JPY" ? L("金額を整数で入力してください") : L("金額を正しく入力してください");
 return currency === "JPY" ? L("価格は500円以上で入力してください") : L("価格は5ドルまたは5ポンド以上で入力してください");
}

export function parseBasePrice(raw: string, currency: BaseCurrency): BasePrice | null {
 const text=normalize(raw, currency);
 if (!(currency === "JPY" ? /^\d{1,10}$/ : /^\d{1,10}(\.\d{1,2})?$/).test(text)) return null;
  const [whole, fraction = ""] = text.split(".");
  const minor = currency === "JPY" ? BigInt(whole) : BigInt(whole) * BigInt(100) + BigInt(fraction.padEnd(2, "0"));
  if (minor < BigInt(500) || minor > BigInt(200_000_000_000)) return null;
  return { currency, amount_minor: Number(minor) };
}

export function baseAmountText(p: BasePrice): string {
  if (p.currency === "JPY") return String(p.amount_minor);
  const minor=BigInt(p.amount_minor);
  return `${minor / BigInt(100)}.${String(minor % BigInt(100)).padStart(2,"0")}`;
}

export function formatBasePrice(p: BasePrice): string {
  if (p.currency === "JPY") return L("{v0}円", { v0: p.amount_minor.toLocaleString("ja-JP") });
  return `${p.currency === "USD" ? "$" : "£"}${baseAmountText(p)}`;
}

// Choose the currency from declared residence, independently of the display language.
export function formatQuote(quotes: PriceQuotes, plan: "standard" | "premium", country: "JP" | "US" = "JP"): string {
  const q = quotes[plan]?.[country];
  if (!q?.available) return L("価格未確定・販売不可");
  return formatBasePrice({ currency: q.currency, amount_minor: q.amount_minor });
}

export function formatQuoteNotice(q: PriceQuote | undefined): string | null {
  if (!q?.available || !q.rate_effective_at) return null;
  const date = formatDateTime(q.rate_effective_at);
  if (q.currency === "USD" && q.rate_month) {
    return L("{month}の月次レートを{date}から適用しています。成立済みの注文の価格は変わりません。", { month: q.rate_month, date });
  }
  return L("この価格は{date}から適用されます。成立済みの注文の価格は変わりません。", { date });
}

// US display quotes are pre-tax. The checkout amount is supplied by the payment flow.
export function formatUSDisplayPrice(q: PriceQuote | undefined): string | null {
  if (!q?.available || q.currency !== "USD") return null;
  return L("{price}（税別）", { price: formatBasePrice(q) });
}

// 価格を見せる通貨の国（表示だけ。申込み・請求の国は申告居住国のまま変えない）。運営者決定 2026-12-22：
// - 未ログイン：英語表示ならドル（API の米国見積もり・税別）、日本語表示なら円
// - ログイン後：申告居住国が米国ならドル、それ以外（日本居住・未申告・取得前）は円。表示言語は見ない
// 米国 Instagram 広告から来た未ログインの人が、申込み前にドル価格を読めるようにする（本体 [米国表示] 英語表示のドル表示）。
export function priceDisplayCountry(residenceCountry: string, signedIn: boolean, english: boolean): "JP" | "US" {
  if (signedIn) return residenceCountry === "US" ? "US" : "JP";
  return english ? "US" : "JP";
}

// 一覧で1件の見積もりを出すときの表示（本体 #2199）。米国居住、または未ログイン・未申告の英語表示（priceCountry が US）で
// 米国見積もりがあるときは、米国見積もりのドル（税別）と月次レートの注記。それ以外は従来どおり日本の見積もり（円）。
// 未ログイン英語で米国見積もりが無い（旧 API・見積もり不可）ときは円に倒す。米国居住で米国見積もりが無いときは「価格未確定・販売不可」。
export function listQuoteDisplay(
  quotes: PriceQuotes,
  plan: "standard" | "premium",
  country: "JP" | "US",
  priceCountry: "JP" | "US",
): { label: string; notice: string | null } {
  const us = quotes[plan]?.US;
  const usLabel = formatUSDisplayPrice(us);
  if (country === "US" || (priceCountry === "US" && usLabel !== null)) {
    return { label: usLabel ?? formatQuote(quotes, plan, "US"), notice: formatQuoteNotice(us) };
  }
  return { label: formatQuote(quotes, plan), notice: formatQuoteNotice(quotes[plan]?.JP) };
}
