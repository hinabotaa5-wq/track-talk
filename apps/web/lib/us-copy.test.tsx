/** @vitest-environment jsdom */
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { renderToStaticMarkup } from "react-dom/server";
import { expect, it } from "vitest";
import { HealthInfoNotice } from "@/components/health-info-notice";
import {
  allUsCopyText,
  forbiddenGuaranteePhrases,
  healthInfoNoticeEn,
  healthInfoNoticeJa,
  usConfirmRows,
  usEmail,
  usTaxQuoteErrorMessage,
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
  expect(text).toContain("税: $2.61（価格に加算）");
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

// 本体 #2172：割引の行の見出しは割引の種類で分ける。未指定はクーポン。
it("usConfirmRows labels the discount row by kind", () => {
  const input = { price: "$50.00", coupon: "−$10.00", tax: "$3.20", total: "$43.20" };
  expect(usConfirmRows(input)[1]).toEqual({ label: "クーポン", value: "−$10.00" });
  expect(usConfirmRows({ ...input, discountKind: "coupon" })[1].label).toBe("クーポン");
  expect(usConfirmRows({ ...input, discountKind: "referral" })[1]).toEqual({ label: "紹介コード割引（20%OFF）", value: "−$10.00" });
});

// 本番点検 12/22：米国で無効な紹介コードを入れると「税額を確認できませんでした」と出ていた。
it("紹介コードが使えないときは、税ではなく紹介コードの問題だと分かる文を出す", () => {
  expect(usTaxQuoteErrorMessage("referral_discount_unavailable:invalid")).toBe("この紹介コードは使えません。紹介コード欄を空にすると、定価で税額を確認できます。");
  expect(usTaxQuoteErrorMessage("referral_discount_unavailable:self")).toBe("自分の紹介コードは使えません。紹介コード欄を空にすると、定価で税額を確認できます。");
  expect(usTaxQuoteErrorMessage("referral_discount_unavailable:not_first_purchase")).toContain("初回購入だけ");
  expect(usTaxQuoteErrorMessage("referral_discount_unavailable:already_counted")).toContain("すでに数えられている");
  expect(usTaxQuoteErrorMessage("discount_stacking_not_allowed")).toBe("紹介コードの20%割引とクーポンは併用できません。どちらか1つを選んでください");
  expect(usTaxQuoteErrorMessage("unknown")).toBe("税額を確認できませんでした。入力内容を確認して、もう一度お試しください。");
});
