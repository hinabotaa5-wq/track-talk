import { describe, expect, it } from "vitest";
import { answerCharCount, answerIsJapanese, answerMinState, answerWordCount } from "./answer-min-length";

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
      [{ key: "good_point", value: "あ".repeat(80), minJP: 80, minEN: 45 }],
      500,
      250,
      "ja",
    );
    expect(state.remaining).toEqual([0]);
    expect(state.totalRemaining).toBe(420);
    expect(state.ok).toBe(false);
  });
});
