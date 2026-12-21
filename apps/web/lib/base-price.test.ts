import { afterEach, describe, expect, it } from "vitest";
import { baseCurrencyForCountry, formatQuote, formatQuoteNotice, parseBasePrice, priceDisplayCountry } from "./base-price";
import { installEnglish, setActiveLocale } from "./i18n";
import { en } from "./i18n-en";

afterEach(()=>setActiveLocale("ja"));

it("keeps decimal minor units exactly and applies the unified floor",()=>{
 for(const currency of ["JPY","USD","GBP"] as const) {
  expect(parseBasePrice(currency==="JPY" ? "499" : "4.99",currency)).toBeNull();
  expect(parseBasePrice(currency==="JPY" ? "500" : "5",currency)).toEqual({currency,amount_minor:500});
 }
 expect(parseBasePrice("２０．０１","USD")).toEqual({currency:"USD",amount_minor:2001});
 expect(parseBasePrice("5.001","USD")).toBeNull();
 expect(parseBasePrice("500.0","JPY")).toBeNull();
 expect(parseBasePrice("-5","USD")).toBeNull();
 expect(parseBasePrice("Infinity","USD")).toBeNull();
 expect(baseCurrencyForCountry("AU")).toBe("JPY");
});

it("displays the server quote without another conversion or rounding",()=>{
 const prices={standard:{JP:{currency:"JPY" as const,amount_minor:5250,available:true},US:{currency:"USD" as const,amount_minor:3300,available:true}}};
 expect(formatQuote(prices,"standard","JP")).toBe("5,250円");
 expect(formatQuote(prices,"standard","US")).toBe("$33.00");
 installEnglish(en);setActiveLocale("en");
 expect(formatQuote(prices,"standard","JP")).toContain("5,250");
 expect(formatQuote(prices,"standard","US")).toBe("$33.00");
 expect(formatQuote(prices,"premium","US")).toContain("unavailable for purchase");
});

it("shows the effective date of the adopted rate beside a future price",()=>{
 expect(formatQuoteNotice(undefined)).toBeNull();
 const q={currency:"USD" as const,amount_minor:650,available:true,rate_month:"2026-12",rate_effective_at:"2026-12-01T00:00:00Z"};
 expect(formatQuoteNotice(q)).toContain("2026-12の月次レート");
 expect(formatQuoteNotice(q)).toContain("成立済みの注文の価格は変わりません");
 expect(formatQuote({standard:{US:q}},"standard","US")).toBe("$6.50");
});


// [米国表示] 英語表示のドル表示：価格の表示通貨の国の分岐。
describe("priceDisplayCountry", () => {
  it.each([
    { name: "米国居住申告は表示言語によらず US", residence: { country: "US", loaded: true }, signedIn: true, english: false, want: "US" },
    { name: "日本居住申告は英語表示でも JP", residence: { country: "JP", loaded: true }, signedIn: true, english: true, want: "JP" },
    { name: "ログイン中で居住国の取得前は JP（ドルに切り替えない）", residence: { country: "", loaded: false }, signedIn: true, english: true, want: "JP" },
    { name: "未ログイン＋英語表示は US", residence: { country: "", loaded: false }, signedIn: false, english: true, want: "US" },
    { name: "未ログイン＋日本語表示は JP", residence: { country: "", loaded: false }, signedIn: false, english: false, want: "JP" },
    { name: "ログイン中・未申告（取得済み）＋英語表示は US", residence: { country: "", loaded: true }, signedIn: true, english: true, want: "US" },
    { name: "ログイン中・未申告（取得済み）＋日本語表示は JP", residence: { country: "", loaded: true }, signedIn: true, english: false, want: "JP" },
  ] as const)("$name", ({ residence, signedIn, english, want }) => {
    expect(priceDisplayCountry(residence, signedIn, english)).toBe(want);
  });
});
