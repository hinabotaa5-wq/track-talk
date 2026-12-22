import { describe, expect, it } from "vitest";
import { charLimitState, pasteCutCount } from "./text-length";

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

  it("counts characters cut off by pasting over the limit", () => {
    // ちょうど上限まで入る貼り付けは切れない。
    expect(pasteCutCount("あ".repeat(900), 900, 900, "い".repeat(100), 1000)).toBe(0);
    expect(pasteCutCount("あ".repeat(900), 900, 900, "い".repeat(150), 1000)).toBe(50);
    // 選択範囲を置き換える場合は選択分を差し引く。
    expect(pasteCutCount("あ".repeat(1000), 0, 200, "い".repeat(250), 1000)).toBe(50);
    expect(pasteCutCount("あ".repeat(1000), 0, 200, "い".repeat(200), 1000)).toBe(0);
    // 満杯の欄への貼り付けは全量が切れる。
    expect(pasteCutCount("あ".repeat(300), 300, 300, "い".repeat(10), 300)).toBe(10);
    // カーソル位置が取れない場合は末尾への貼り付けとして数える。
    expect(pasteCutCount("あ".repeat(990), null, null, "い".repeat(20), 1000)).toBe(10);
  });
});
