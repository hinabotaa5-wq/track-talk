import { describe, expect, it } from "vitest";
import { charLimitState } from "./text-length";

// 本体 #2287：文字数上限の接近警告と、貼り付け超過で切れる文字数の判定。
describe("text length", () => {
  it("marks near at 90% and full/over at the limit", () => {
    expect(charLimitState("あ".repeat(899), 1000)).toMatchObject({ near: false, full: false, over: false, remaining: 101 });
    expect(charLimitState("あ".repeat(900), 1000)).toMatchObject({ near: true, full: false, over: false, remaining: 100 });
    expect(charLimitState("あ".repeat(999), 1000)).toMatchObject({ near: true, full: false, over: false, remaining: 1 });
    expect(charLimitState("あ".repeat(1000), 1000)).toMatchObject({ near: false, full: true, over: false, remaining: 0, overBy: 0 });
    expect(charLimitState("あ".repeat(1001), 1000)).toMatchObject({ near: false, full: false, over: true, remaining: 0, overBy: 1 });
    // 300文字の欄では270文字から接近。
    expect(charLimitState("あ".repeat(269), 300).near).toBe(false);
    expect(charLimitState("あ".repeat(270), 300).near).toBe(true);
  });

  it("counts trimmed code points without clipping pasted text", () => {
    expect(charLimitState(" 😀".trim().repeat(1000) + " ", 1000).over).toBe(false);
    expect(charLimitState("😀".repeat(1001), 1000).overBy).toBe(1);
    expect(charLimitState("あ".repeat(1925), 1000).overBy).toBe(925);
  });
});
