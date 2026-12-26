import { describe, expect, it } from "vitest";
import { shouldCorrectHashScroll } from "./hash-anchor-scroll";

describe("shouldCorrectHashScroll（#2551 修正7）", () => {
  it("規約系ページのアンカーは補正する", () => {
    expect(shouldCorrectHashScroll("/privacy", "#article-7")).toBe(true);
    expect(shouldCorrectHashScroll("/terms", "#article-8")).toBe(true);
    expect(shouldCorrectHashScroll("/contact", "#coach")).toBe(true);
    expect(shouldCorrectHashScroll("/legal/us-terms", "#section-1")).toBe(true);
  });
  it("アンカーが無い・対象外ページは補正しない", () => {
    expect(shouldCorrectHashScroll("/privacy", "")).toBe(false);
    expect(shouldCorrectHashScroll("/privacy", "#")).toBe(false);
    expect(shouldCorrectHashScroll("/coaching", "#coaching-faq")).toBe(false);
    expect(shouldCorrectHashScroll("/posts/1", "#message-1")).toBe(false);
  });
});
