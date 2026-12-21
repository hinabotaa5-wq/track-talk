import { afterEach, expect, it } from "vitest";
import { en } from "./i18n-en";
import { installEnglish, setActiveLocale, videoCountLabel } from "./i18n";
import { premiumConfirmRows } from "./premium-confirm";

afterEach(() => setActiveLocale("ja"));

function contentValue(total: number, coachName?: string): string {
  const rows = premiumConfirmRows({
    priceYen: 5000,
    eventLabel: "100m",
    coachName,
    pb: "",
    goalTime: "",
    groups: [{ title: "Race overall", count: total }],
  });
  return rows[0].value;
}

it("videoCountLabel switches singular/plural in English and stays 本 in Japanese", () => {
  installEnglish(en);
  setActiveLocale("en");
  expect(videoCountLabel(1)).toBe("1 video");
  expect(videoCountLabel(2)).toBe("2 videos");
  expect(videoCountLabel(6)).toBe("6 videos");
  setActiveLocale("ja");
  expect(videoCountLabel(1)).toBe("1本");
  expect(videoCountLabel(2)).toBe("2本");
});

it("premium confirmation summary uses 1 video / 2 videos in English", () => {
  installEnglish(en);
  setActiveLocale("en");
  expect(contentValue(1, "Demo Coach")).toBe("Premium (1 video, coach Demo Coach)");
  expect(contentValue(2, "Demo Coach")).toBe("Premium (2 videos, coach Demo Coach)");
  expect(contentValue(1)).toBe("Premium (1 video)");
});

it("premium confirmation summary is unchanged in Japanese", () => {
  setActiveLocale("ja");
  expect(contentValue(1, "Demo Coach")).toBe("プレミアム（動画1本・担当 Demo Coach）");
  expect(contentValue(2, "Demo Coach")).toBe("プレミアム（動画2本・担当 Demo Coach）");
  expect(contentValue(1)).toBe("プレミアム（動画1本）");
});

// 本体 #2089：確認画面にグループ説明文を出し、同名グループを番号と説明文で区別できる。
it("premium confirmation shows group descriptions and numbers same-name groups", () => {
  const rows = premiumConfirmRows({
    priceYen: 5000, eventLabel: "100m", pb: "", goalTime: "",
    groups: [
      { title: "レース", count: 1, focusNote: "前半の加速を見てほしい", subjects: ["3レーン"], fileNames: ["a.mp4"] },
      { title: "レース", count: 1, focusNote: "後半の失速を見てほしい", subjects: ["3レーン"], fileNames: ["a.mp4"] },
    ],
  });
  const byLabel = new Map(rows.map((row) => [row.label, row.value]));
  expect(byLabel.get("グループごとの動画")).toBe("グループ1 レース 1本、グループ2 レース 1本");
  expect(byLabel.get("グループ1 レースの説明")).toBe("前半の加速を見てほしい");
  expect(byLabel.get("グループ2 レースの説明")).toBe("後半の失速を見てほしい");
  expect(byLabel.get("グループ1 レース 動画1")).toContain("a.mp4");
  expect(byLabel.get("グループ2 レース 動画1")).toContain("a.mp4");
  // 行ラベルが重複しない（PurchaseConfirm の key になる）。
  expect(new Set(rows.map((row) => row.label)).size).toBe(rows.length);
});

// 本体 #2172：プレミアムの米国確認でも、紹介コード割引は「紹介コード割引（20%OFF）」の行に出す（日英）。
it("US premium confirm labels the referral-code discount, not Coupon", () => {
  const input = {
    priceYen: 5000, eventLabel: "100m", pb: "", goalTime: "",
    groups: [{ title: "Race overall", count: 1 }],
    usAmounts: { priceCents: 8000, couponCents: 1600, taxCents: 0, totalCents: 6400 },
  };
  setActiveLocale("ja");
  let labels = premiumConfirmRows({ ...input, discountKind: "referral" }).map((r) => r.label);
  expect(labels).toContain("紹介コード割引（20%OFF）");
  expect(labels).not.toContain("クーポン");
  labels = premiumConfirmRows({ ...input, discountKind: "coupon" }).map((r) => r.label);
  expect(labels).toContain("クーポン");
  expect(labels).not.toContain("紹介コード割引（20%OFF）");

  installEnglish(en);
  setActiveLocale("en");
  const rows = premiumConfirmRows({ ...input, discountKind: "referral" });
  expect(rows.find((r) => r.label === "Referral code discount (20% OFF)")?.value).toBe("−$16.00");
  expect(rows.map((r) => r.label)).not.toContain("Coupon");
});
