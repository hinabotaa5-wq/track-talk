import { readFileSync } from "node:fs";
import path from "node:path";
import { afterEach, expect, it } from "vitest";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";
import { availableReviewPayMethods, requestEventsLine, reviewPayNotice, tooLong } from "./review";

afterEach(() => setActiveLocale("ja"));

// 購入画面に出す支払い方法を、API が受け付ける方法（reviewPaymentMethods）と揃える。
it("フォーム添削・追加相談の支払い方法を API の定義と一致させる", () => {
  const source = readFileSync(path.resolve(process.cwd(), "../api/internal/httpx/coaching_payment.go"), "utf8");
  const match = source.match(/var reviewPaymentMethods = \[\]string\{([^}]*)\}/);
  expect(match).not.toBeNull();
  const api = [...match![1].matchAll(/"([a-z_]+)"/g)].map((m) => m[1]);
  expect(availableReviewPayMethods).toEqual(api);
});

it("PayPay が使えない間は、購入画面にカードのみの案内を出す", () => {
  expect(availableReviewPayMethods).toEqual(["card"]);
  expect(reviewPayNotice).toBe("現在、お支払いはクレジットカードのみとなります。PayPayでのお支払いにも対応予定です（時期は未定です）。対応が整い次第、この画面でご案内します。");
});

// 動画の長さ上限は60秒で、誤差はサーバーと同じ0.5秒まで許す（本体 #1882）。
// スタンダード・プレミアム・見本動画・追加質問・メッセージ等は全て tooLong を使う。
it("60.5秒までは通り、60.5秒超は長すぎる", () => {
  expect(tooLong(60)).toBe(false);
  expect(tooLong(60.5)).toBe(false);
  expect(tooLong(60.6)).toBe(true);
  expect(tooLong(61)).toBe(true);
  expect(tooLong(null)).toBe(false);
});

// 種目は1つだけ選ぶ形（本体 #2271）。英語は1つなら単数、旧データの複数だけ複数形（動画分析 2026-12-22 レーンF）。
it("依頼詳細の種目行は1種目なら単数、複数種目の旧データだけ複数形にする", () => {
  expect(requestEventsLine({ event: "100m", events: ["100m"] })).toBe("種目: 100m");
  expect(requestEventsLine({ event: "100m", events: ["100m", "200m"] })).toBe("種目: 100m、200m");
  installEnglish(en);
  setActiveLocale("en");
  expect(requestEventsLine({ event: "100m", events: ["100m"] })).toBe("Event: 100m");
  expect(requestEventsLine({ event: "100m", events: [] })).toBe("Event: 100m");
  expect(requestEventsLine({ event: "100m", events: ["100m", "200m"] })).toBe("Events: 100m, 200m");
});

// 英語表示の期限の言葉はコーチ画面の "Due" にそろえる（動画分析 2026-12-22 レーンF）。
it("英語表示の期限の見出しを Due にそろえ、JST の二重表記をしない", () => {
  expect(en["回答期限"]).toBe("Due");
  expect(en["返却期限"]).toBe("Due");
  expect(en["返却期限:"]).toBe("Due:");
  expect(en["返却期限: {v0}"]).toBe("Due: {v0}");
  expect(en["契約・相談の文章の再同意期限は {date}（日本時間）です。"]).not.toContain("Japan time");
});
