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
function normalize(raw: string): string {
 return raw.replace(/[,，\s円¥￥$＄£￡]/g, "").replace(/[０-９]/g, (c) => String.fromCharCode(c.charCodeAt(0) - 0xfee0)).replace(/．/g, ".");
}

export function basePriceError(raw: string, currency: BaseCurrency): string {
 const text=normalize(raw);
 if (!(currency === "JPY" ? /^\d{1,10}$/ : /^\d{1,10}(\.\d{1,2})?$/).test(text)) return currency === "JPY" ? L("金額を整数で入力してください") : L("金額を正しく入力してください");
 return currency === "JPY" ? L("価格は500円以上で入力してください") : L("価格は5ドルまたは5ポンド以上で入力してください");
}

export function parseBasePrice(raw: string, currency: BaseCurrency): BasePrice | null {
 const text=normalize(raw);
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

// Country is explicit and independent of the display language. Until the US
// purchase flow supplies declared residence, the domestic flow uses JP.
export function formatQuote(quotes: PriceQuotes, plan: "standard" | "premium", country: "JP" | "US" = "JP"): string {
  const q = quotes[plan]?.[country];
  if (!q?.available) return L("価格未確定・販売不可");
  return formatBasePrice({ currency: q.currency, amount_minor: q.amount_minor });
}

export function formatQuoteNotice(q: PriceQuote | undefined): string | null {
  if (!q?.available || !q.rate_effective_at) return null;
  return L("この価格は{date}から適用されます。成立済みの注文の価格は変わりません。", {date:formatDateTime(q.rate_effective_at)});
}
