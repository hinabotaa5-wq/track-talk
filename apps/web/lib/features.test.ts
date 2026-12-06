import { afterEach, describe, expect, it, vi } from "vitest";
import { flagEnabled } from "./features";

describe("flagEnabled", () => {
  it("is off unless explicitly turned on", () => {
    expect(flagEnabled(undefined)).toBe(false);
    expect(flagEnabled("")).toBe(false);
    expect(flagEnabled("0")).toBe(false);
    expect(flagEnabled("false")).toBe(false);
  });

  it("accepts the usual truthy spellings", () => {
    expect(flagEnabled("1")).toBe(true);
    expect(flagEnabled("true")).toBe(true);
    expect(flagEnabled(" TRUE ")).toBe(true);
  });
});

// 本人確認表示の公開フラグ（本体 #1199）。既定（未設定）は全員分を出さない。"1" で一斉公開。
describe("identityVerifiedDisplayEnabled", () => {
  afterEach(() => { vi.unstubAllEnvs(); vi.resetModules(); });
  const load = async (value: string | undefined) => {
    vi.resetModules();
    if (value === undefined) vi.stubEnv("NEXT_PUBLIC_IDENTITY_VERIFIED_DISPLAY_ENABLED", undefined);
    else vi.stubEnv("NEXT_PUBLIC_IDENTITY_VERIFIED_DISPLAY_ENABLED", value);
    return (await import("./features")).identityVerifiedDisplayEnabled;
  };

  it("is off when unset, empty or \"0\"", async () => {
    expect(await load(undefined)).toBe(false);
    expect(await load("")).toBe(false);
    expect(await load("0")).toBe(false);
  });

  it("is on with \"1\"", async () => {
    expect(await load("1")).toBe(true);
  });
});
