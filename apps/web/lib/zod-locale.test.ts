import { afterEach, describe, expect, it, vi } from "vitest";

// 全画面に置く LocaleProvider は zod 本体を読まず、言語だけを lib/zod-locale.ts に渡す（本体 #1165）。
describe("zod-locale", () => {
  afterEach(() => vi.resetModules());

  it("validators を読む前に選ばれた言語を、読み込んだ時点で zod に当てる", async () => {
    vi.resetModules();
    const { setZodLocale } = await import("./zod-locale");
    setZodLocale("en");
    const { z } = await import("zod");
    await import("./validators");
    expect(z.string().safeParse(1).error?.issues[0].message).toMatch(/expected string/i);
  });

  it("読み込んだあとの切り替えも zod に当て、既定は日本語", async () => {
    vi.resetModules();
    const { setZodLocale } = await import("./zod-locale");
    const { z } = await import("zod");
    await import("./validators");
    const message = () => z.string().safeParse(1).error?.issues[0].message ?? "";
    expect(message()).not.toMatch(/expected string/i);
    setZodLocale("en");
    expect(message()).toMatch(/expected string/i);
    setZodLocale("ja");
    expect(message()).not.toMatch(/expected string/i);
  });

  it("LocaleProvider は zod 本体と validators を直接読み込まない", async () => {
    const { readFileSync } = await import("node:fs");
    const source = readFileSync(new URL("../components/locale-provider.tsx", import.meta.url), "utf8");
    expect(source).not.toMatch(/from "zod"|@\/lib\/validators/);
  });
});
