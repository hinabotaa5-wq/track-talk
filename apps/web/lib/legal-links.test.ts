import { expect, it } from "vitest";
import { commerceHrefForResidence, privacyHrefForResidence, termsHrefForResidence } from "./legal-links";

// 本番点検 12/22：確認画面の規約類のリンクは居住国で決め、表示言語では変えない。
it("日本居住は英語表示でも日本語の規約・プライバシー・特商法を開く", () => {
  expect(termsHrefForResidence("JP", "en")).toBe("/terms?document=ja");
  expect(privacyHrefForResidence("JP", "en")).toBe("/privacy?document=ja");
  expect(commerceHrefForResidence("JP", "en")).toBe("/legal/commerce?document=ja");
  expect(commerceHrefForResidence("JP", "ja")).toBe("/legal/commerce?document=ja");
});

it("米国居住は特商法を出さない（米国向け文書で案内する）", () => {
  expect(commerceHrefForResidence("US", "en")).toBeNull();
  expect(commerceHrefForResidence("US", "ja")).toBeNull();
});

it("居住国が分からない画面は表示言語で決める", () => {
  expect(commerceHrefForResidence("", "ja")).toBe("/legal/commerce");
  expect(commerceHrefForResidence("", "en")).toBeNull();
});
