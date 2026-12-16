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
