import fs from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { appRoutes, isKnownAppRoute } from "./app-routes";

function pageRoutes(dir: string, segments: string[] = []): string[] {
  const out: string[] = [];
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    if (entry.isDirectory()) {
      if (entry.name.startsWith("_") || entry.name.startsWith("@")) continue;
      const next = /^\(.*\)$/.test(entry.name) ? segments : [...segments, entry.name];
      out.push(...pageRoutes(path.join(dir, entry.name), next));
    } else if (/^page\.(tsx|ts|jsx|js)$/.test(entry.name)) {
      out.push("/" + segments.join("/"));
    }
  }
  return out;
}

describe("appRoutes", () => {
  it("app/ 配下のページと一覧が一致する（ページを増減したら lib/app-routes.ts を直す）", () => {
    const actual = [...new Set(pageRoutes(path.resolve(__dirname, "../app")))].sort();
    expect([...appRoutes].sort()).toEqual(actual);
  });

  it("存在する経路・動的な経路には当たり、存在しない経路には当たらない", () => {
    expect(isKnownAppRoute("/admin")).toBe(true);
    expect(isKnownAppRoute("/admin/")).toBe(true);
    expect(isKnownAppRoute("/admin/coaching/abc")).toBe(true);
    expect(isKnownAppRoute("/coach/requests/x-1")).toBe(true);
    expect(isKnownAppRoute("/admin/zzz")).toBe(false);
    expect(isKnownAppRoute("/admin/coaching/abc/zzz")).toBe(false);
    expect(isKnownAppRoute("/legal/platform-unavailable")).toBe(false);
  });
});
