/** @vitest-environment jsdom */
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { renderToStaticMarkup } from "react-dom/server";
import { expect, it } from "vitest";
import { HealthInfoNotice } from "@/components/health-info-notice";
import { usQuoteDiscountKind } from "./us-tax-quote";
import {
  allUsCopyText,
  forbiddenGuaranteePhrases,
  healthInfoNoticeEn,
  healthInfoNoticeJa,
  usConfirmRows,
  usEmail,
} from "./us-copy";

const webRoot = join(__dirname, "..");
const read = (path: string) => readFileSync(join(webRoot, path), "utf8");

it("抑止表示が相談内容欄（スタンダードは重複解消で1件）と選手情報欄・補足返信欄に置かれる", () => {
  const html = renderToStaticMarkup(<HealthInfoNotice />);
  expect(html).toContain('data-testid="health-info-notice"');
  expect(html).toContain(healthInfoNoticeJa);
  expect(healthInfoNoticeEn).toContain("do not write medical information");

  const standard = read("app/coaching/new/page.tsx");
  // スタンダードは相談内容側の1件のみ（選手情報欄との重複は解消済み）。
  expect(standard.match(/<HealthInfoNotice \/>/g)).toHaveLength(1);
  expect(standard.indexOf('htmlFor="review-question"')).toBeLessThan(
    standard.indexOf("<HealthInfoNotice />"),
  );

  const premium = read("app/coaching/new/premium-form.tsx");
  expect(premium).toContain("<HealthInfoNotice />");

  const supplement = read("components/review-info-request.tsx");
  expect(supplement).toContain("<HealthInfoNotice />");
  expect(supplement.indexOf("相談内容を直して再提出する")).toBeLessThan(
    supplement.indexOf("<HealthInfoNotice />"),
  );
});

it("確認画面にP・C・税・A・返金条件・48時間起算・年齢要件・医療免責が表示される", () => {
  const rows = usConfirmRows({
    price: "$50.00",
    coupon: "-$6.50",
    tax: "$2.61",
    total: "$46.11",
  });
  const text = rows.map((row) => `${row.label}: ${row.value}`).join("\n");
  expect(text).toContain("価格: $50.00");
  expect(text).toContain("クーポン: -$6.50");
  expect(text).toContain("税: $2.61（別途徴収）");
  expect(text).toContain("総額: $46.11（表示額がそのまま請求額です）");
  expect(text).toContain("返金条件:");
  expect(text).toContain("全額を返金します");
  expect(text).toContain("48時間の起算は");
  expect(text).toContain("年齢要件:");
  expect(text).toContain("ミシシッピ州は21歳以上");
  expect(text).toContain("医療免責:");
  expect(text).toContain("医療上の診断ではありません");
});

it("効果・医療効果の保証表示がない", () => {
  const text = allUsCopyText().toLowerCase();
  for (const phrase of forbiddenGuaranteePhrases) {
    expect(text).not.toContain(phrase.toLowerCase());
  }
  // 告知・メールにも医療免責と自動更新なしを入れる。
  expect(usEmail("announcement", "en").body).toContain("not a medical diagnosis");
  expect(usEmail("announcement", "ja").body).toContain("自動更新はありません");
  expect(usEmail("clarificationRequested", "en").body).toContain(healthInfoNoticeEn);
});

it("自動更新の文は購入画面・プレミアムフォーム・米国確認行のいずれにも出ない（運営者決定2026-12-17）", () => {
  // 特集ページの説明段落は置かない（#1868、運営者決定2026-12-15）。開示はFAQ・規約・メール側に残る。
  const product = read("app/coaching/featured-coach-view.tsx");
  expect(product).not.toContain("noAutoRenewalNotice()");
  expect(product).not.toContain("medicalDisclaimer()");

  const purchase = read("app/coaching/new/page.tsx");
  expect(purchase).not.toContain("noAutoRenewalNotice()");
  const premiumPurchase = read("app/coaching/new/premium-form.tsx");
  expect(premiumPurchase).not.toContain("noAutoRenewalNotice()");

  const rows = usConfirmRows({ price: "$20", coupon: "$0", tax: "$0", total: "$20" });
  expect(rows.some((row) => row.label === "自動更新")).toBe(false);
  expect(rows.map((row) => row.value).join("\n")).not.toContain("自動更新はありません");
});

it("#2172: 割引の見出しは紹介コード割引なら「紹介コード割引（20%OFF）」、それ以外は「クーポン」", () => {
  const input = { price: "$50.00", coupon: "−$10.00", tax: "$2.40", total: "$42.40" };
  const referral = usConfirmRows({ ...input, discountKind: "referral" });
  expect(referral[1]).toEqual({ label: "紹介コード割引（20%OFF）", value: "−$10.00" });
  expect(referral.some((row) => row.label === "クーポン")).toBe(false);
  expect(usConfirmRows({ ...input, discountKind: "coupon" })[1].label).toBe("クーポン");
  expect(usConfirmRows(input)[1].label).toBe("クーポン");
  // 金額の行は見出しの種類で変わらない。
  expect(referral.map((row) => row.value)).toEqual(usConfirmRows(input).map((row) => row.value));
});

it("#2172: 見積りの割引の種類は coupon_id の有無で決まる（紹介コード割引は coupon_id なし）", () => {
  expect(usQuoteDiscountKind({ coupon_cents: 1000 })).toBe("referral");
  expect(usQuoteDiscountKind({ coupon_cents: 1000, coupon_id: "c1" })).toBe("coupon");
  expect(usQuoteDiscountKind({ coupon_cents: 0 })).toBe("coupon");
  expect(usQuoteDiscountKind(null)).toBe("coupon");
  expect(usQuoteDiscountKind(undefined)).toBe("coupon");
});
