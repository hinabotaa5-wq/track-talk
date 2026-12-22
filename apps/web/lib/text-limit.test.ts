import { afterEach, expect, it } from "vitest";
import { setActiveLocale } from "@/lib/i18n";
import { charCount, charLimitLevel, formatCount, isOverCharLimit } from "@/lib/text-limit";

afterEach(() => setActiveLocale("ja"));

// 本体 #2289：API（Go の utf8.RuneCountInString）と同じくコードポイントで数える。
it("絵文字は1文字と数え、String.length とは違う", () => {
  expect("🏃".length).toBe(2);
  expect(charCount("🏃")).toBe(1);
  expect(charCount("走る🏃‍♂️")).toBe(6); // 走・る・🏃・ZWJ・♂・VS16
});

it("上限の90%以上で near、超過で over", () => {
  expect(charLimitLevel(899, 1000)).toBe("ok");
  expect(charLimitLevel(900, 1000)).toBe("near");
  expect(charLimitLevel(1000, 1000)).toBe("near");
  expect(charLimitLevel(1001, 1000)).toBe("over");
});

it("trim を指定すると前後の空白を数えない（相談内容は API が trim してから数える）", () => {
  const text = `  ${"あ".repeat(1000)}\n`;
  expect(isOverCharLimit(text, 1000)).toBe(true);
  expect(isOverCharLimit(text, 1000, { trim: true })).toBe(false);
});

it("英語表示だけ3桁区切りにする", () => {
  expect(formatCount(1000)).toBe("1000");
  setActiveLocale("en");
  expect(formatCount(1000)).toBe("1,000");
});
