import { afterEach, describe, expect, it, vi } from "vitest";
import { flagEnabled, flagEnabledDefaultOn } from "./features";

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

describe("flagEnabledDefaultOn", () => {
  it("shows when unset or empty", () => {
    expect(flagEnabledDefaultOn(undefined)).toBe(true);
    expect(flagEnabledDefaultOn("")).toBe(true);
    expect(flagEnabledDefaultOn("   ")).toBe(true);
  });

  it("shows for other values", () => {
    expect(flagEnabledDefaultOn("1")).toBe(true);
    expect(flagEnabledDefaultOn(" TRUE ")).toBe(true);
    expect(flagEnabledDefaultOn("yes")).toBe(true);
  });

  it("hides only on explicit off", () => {
    expect(flagEnabledDefaultOn("0")).toBe(false);
    expect(flagEnabledDefaultOn("false")).toBe(false);
    expect(flagEnabledDefaultOn(" FALSE ")).toBe(false);
    expect(flagEnabledDefaultOn("no")).toBe(false);
    expect(flagEnabledDefaultOn("NO")).toBe(false);
    expect(flagEnabledDefaultOn("off")).toBe(false);
    expect(flagEnabledDefaultOn(" OFF ")).toBe(false);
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
