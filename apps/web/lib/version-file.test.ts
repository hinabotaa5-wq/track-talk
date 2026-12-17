import { execFileSync } from "node:child_process";
import { mkdtempSync, mkdirSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { expect, it } from "vitest";

it.each(["", "abc123"])("writes the public build commit %s", (commit) => {
  const cwd = mkdtempSync(join(tmpdir(), "tt-version-"));
  try {
    mkdirSync(join(cwd, "public"));
    execFileSync(process.execPath, [resolve("scripts/write-version.mjs")], { cwd, env: { NODE_ENV: "test", COMMIT_REF: commit } });
    expect(JSON.parse(readFileSync(join(cwd, "public/version.json"), "utf8"))).toEqual({ commit: commit || "unknown" });
  } finally {
    rmSync(cwd, { recursive: true });
  }
});
