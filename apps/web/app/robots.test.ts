import { describe, expect, it } from "vitest";
import robots from "./robots";

// 本人だけの画面は載せず、公開の特集・コーチ一覧は巻き込まない（穴調査 6-13、本体 #2059）。
describe("robots", () => {
  it("disallows personal screens without blocking public coaching pages", () => {
    const rules = robots().rules;
    const disallow = (Array.isArray(rules) ? rules[0] : rules).disallow as string[];
    for (const path of ["/coach/", "/guardian/", "/consent", "/player", "/coaching/requests/", "/coaching/support-consults/"]) {
      expect(disallow).toContain(path);
    }
    const blocks = (url: string) => disallow.some((rule) => !rule.includes("*") && url.startsWith(rule));
    for (const url of ["/coaching", "/coaches", "/coaches/abc", "/coaching/new", "/for-coaches"]) {
      expect(blocks(url)).toBe(false);
    }
  });
});
