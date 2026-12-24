import { describe, expect, it } from "vitest";
import { form1099Text } from "./tax-calendar-text";

// 本体 #2423：税務カレンダーに API の内部向け英文（RejudgmentTriggers() など）を出さない。
describe("form1099Text", () => {
  it("義務なしは日本語の説明だけを出し、内部の英文・関数名を含まない", () => {
    const text = form1099Text(false);
    expect(text.startsWith("なし（")).toBe(true);
    expect(text).not.toMatch(/RejudgmentTriggers|\(\)|[A-Za-z]{3,}/);
  });

  it("義務ありは「あり」", () => {
    expect(form1099Text(true)).toBe("あり");
  });
});
