// OSS ライセンス表記の生成物が package-lock.json・go.mod と一致することの留め金（本体 #2317）。
// ずれたら apps/web で node scripts/generate-oss-licenses.mjs を実行して生成物を更新する。
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";
import { apiEntriesFromGoMod, defaultPaths, generate, goModules, webEntriesFromLock } from "../scripts/generate-oss-licenses.mjs";
import { apiOssLicenses, webOssLicenses } from "./oss-licenses.generated";

const webRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const lock = JSON.parse(fs.readFileSync(path.join(webRoot, "package-lock.json"), "utf8")) as {
  packages: Record<string, { dev?: boolean; version?: string; license?: string; link?: boolean }>;
};
const goMod = fs.readFileSync(path.join(webRoot, "..", "api", "go.mod"), "utf8");
const key = (e: { name: string; version: string }) => `${e.name}@${e.version}`;

describe("OSS ライセンス一覧の生成物", () => {
  it("生成物は、いまの package-lock.json と go.mod から作り直したものと同じ", () => {
    expect(fs.readFileSync(defaultPaths.output, "utf8")).toBe(generate());
  });

  it("Web 分は package-lock.json の本番依存（dev でないもの）と同じ集合で、開発依存を含まない", () => {
    const prod = new Set<string>();
    const devOnly = new Set<string>();
    for (const [p, info] of Object.entries(lock.packages)) {
      if (!p) continue;
      const name = p.slice(p.lastIndexOf("node_modules/") + "node_modules/".length);
      (info.dev ? devOnly : prod).add(`${name}@${info.version}`);
    }
    const generated = new Set(webOssLicenses.map(key));
    expect([...generated].sort()).toEqual([...prod].sort());
    for (const id of devOnly) if (!prod.has(id)) expect(generated.has(id)).toBe(false);
  });

  it("API 分は go.mod の全モジュール（直接・間接）と同じ集合", () => {
    const modules = goModules(goMod).map(key).sort();
    expect(modules.length).toBe(38);
    expect(apiOssLicenses.map(key).sort()).toEqual(modules);
    expect(apiOssLicenses.every((e) => e.license.length > 0)).toBe(true);
  });

  it("並びは名前順で決定的", () => {
    for (const list of [webOssLicenses, apiOssLicenses]) {
      const names = list.map((e) => e.name);
      expect(names).toEqual([...names].sort((a, b) => (a < b ? -1 : a > b ? 1 : 0)));
    }
  });

  it("license の無い npm 本番依存があればエラーで止める（dev は対象外）", () => {
    const broken = { packages: { "": {}, "node_modules/a": { version: "1.0.0" }, "node_modules/b": { version: "1.0.0", dev: true } } };
    expect(() => webEntriesFromLock(broken)).toThrow(/node_modules\/a/);
    const ok = { packages: { "": {}, "node_modules/a": { version: "1.0.0", license: "MIT" }, "node_modules/x/node_modules/a": { version: "1.0.0", license: "MIT" } } };
    expect(webEntriesFromLock(ok)).toEqual([{ name: "a", version: "1.0.0", license: "MIT" }]);
  });

  it("対応表に無い Go モジュールがあればエラーで止める", () => {
    const extra = `${goMod}\nrequire example.com/unknown v1.0.0\n`;
    expect(() => apiEntriesFromGoMod(extra)).toThrow(/example\.com\/unknown/);
  });
});
