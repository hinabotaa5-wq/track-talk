import { describe, expect, it } from "vitest";
import {
  answerCharCount,
  answerIsJapanese,
  answerMinState,
  answerWordCount,
  premiumSectionMinEN,
  premiumSectionMinJP,
  premiumSummaryMinEN,
  premiumSummaryMinJP,
  standardFieldMins,
  standardTotalMinEN,
  standardTotalMinJP,
} from "./answer-min-length";

describe("answer min length", () => {
  it("counts Japanese chars without whitespace or URLs", () => {
    expect(answerCharCount("あ い\nう https://example.com/x え")).toBe(4);
  });
  it("counts English words without URLs", () => {
    expect(answerWordCount("keep your hips tall https://example.com/x — 170cm")).toBe(5);
  });
  it("detects language from the body", () => {
    expect(answerIsJapanese(["ミニハードルを170cm間隔で並べて、接地を短くしましょう"], "en")).toBe(true);
    expect(answerIsJapanese(["Keep your hips tall and strike under your body every step"], "ja")).toBe(false);
    expect(answerIsJapanese([""], "ja")).toBe(true);
    expect(answerIsJapanese([""], "en")).toBe(false);
  });
  it("reports per-field and total remaining", () => {
    const state = answerMinState(
      [{ key: "good_point", value: "あ".repeat(50), ...standardFieldMins[0] }],
      standardTotalMinJP,
      standardTotalMinEN,
      "ja",
    );
    expect(state.remaining).toEqual([0]);
    expect(state.totalRemaining).toBe(280);
    expect(state.ok).toBe(false);
  });
  // 本体 #2093：新しい下限の境界（プレミアム各グループ200文字／100 words、まとめ100文字／50 words、
  // スタンダード合計330文字／170 words・各項目50/100/50/50文字／30/55/30/30 words）。
  it("uses the lowered minimums at their boundaries", () => {
    const section = (value: string) =>
      answerMinState([{ key: "section", value, minJP: premiumSectionMinJP, minEN: premiumSectionMinEN }], 0, 0, "ja");
    expect(section("あ".repeat(199)).ok).toBe(false);
    expect(section("あ".repeat(200)).ok).toBe(true);
    expect(section("word ".repeat(99)).ok).toBe(false);
    expect(section("word ".repeat(100)).ok).toBe(true);
    const summary = (value: string) =>
      answerMinState([{ key: "summary", value, minJP: premiumSummaryMinJP, minEN: premiumSummaryMinEN }], 0, 0, "ja");
    expect(summary("").ok).toBe(false);
    expect(summary("ま".repeat(99)).ok).toBe(false);
    expect(summary("ま".repeat(100)).ok).toBe(true);
    expect(summary("word ".repeat(49)).ok).toBe(false);
    expect(summary("word ".repeat(50)).ok).toBe(true);
    expect(standardFieldMins).toEqual([
      { minJP: 50, minEN: 30 },
      { minJP: 100, minEN: 55 },
      { minJP: 50, minEN: 30 },
      { minJP: 50, minEN: 30 },
    ]);
    expect([standardTotalMinJP, standardTotalMinEN]).toEqual([330, 170]);
  });
});
