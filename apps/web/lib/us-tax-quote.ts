import { formatBasePrice } from "@/lib/base-price";

// 米国購入の sales tax 見積り（US配線 A07、US-02/US-06）。
// P・C・T・A（A = P - C + T）はサーバ（POST /v1/coaching/us-tax-quote）が
// 判定表と本人の USD クーポン残高から計算し、画面はその結果を表示するだけ。
// 分類・販売可否を画面側で推測しない（判定表はサーバ側で差し替え可能）。

export type UsBillingAddress = {
  name: string;
  line1: string;
  city: string;
  state: string;
  zip: string;
};

export type UsTaxQuote = {
  currency: "USD";
  state: string;
  classification: string;
  price_cents: number;
  coupon_cents: number;
  tax_cents: number;
  total_cents: number;
  rate_bps: number;
  coupon_id?: string;
  purchasable: boolean;
};

export type UsConfirmedTaxQuote = UsTaxQuote & { billing_address: UsBillingAddress };

type CheckoutRequest = {
  billing_address: UsBillingAddress;
  price_cents: number;
  coupon_cents: number;
  tax_cents: number;
  total_cents: number;
  coupon_id?: string;
};

export function usdCheckoutRequest(quote: UsConfirmedTaxQuote): CheckoutRequest {
  const { billing_address, price_cents, coupon_cents, tax_cents, total_cents, coupon_id } = quote;
  return { billing_address, price_cents, coupon_cents, tax_cents, total_cents, coupon_id };
}

export function usBillingAddressComplete(address: UsBillingAddress): boolean {
  return (
    address.name.trim() !== "" &&
    address.line1.trim() !== "" &&
    address.city.trim() !== "" &&
    address.state.trim() !== "" &&
    /^\d{5}(-\d{4})?$/.test(address.zip.trim())
  );
}

export function formatUsdCents(cents: number): string {
  return formatBasePrice({ currency: "USD", amount_minor: cents });
}

// usQuoteDiscountKind は、確定した見積りの割引 C が紹介コード割引かクーポンかを返す（確認画面の見出し用、本体 #2172）。
// サーバはクーポンを使ったときだけ coupon_id を返し、紹介コード割引では coupon_id なしで coupon_cents に20%の額を入れる。
export function usQuoteDiscountKind(quote: Pick<UsConfirmedTaxQuote, "coupon_cents" | "coupon_id"> | null | undefined): "coupon" | "referral" {
  return quote && quote.coupon_cents > 0 && !quote.coupon_id ? "referral" : "coupon";
}
