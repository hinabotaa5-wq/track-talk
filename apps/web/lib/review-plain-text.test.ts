import { expect, it } from "vitest";
import { reviewPlainText } from "./review-plain-text";
it("removes formatting while leaving links and tags as text", () => {
  expect(reviewPlainText("# **start**\n*finish* <b> https://example.org")).toBe("start\nfinish <b> https://example.org");
});
