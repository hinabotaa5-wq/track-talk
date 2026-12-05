/** @vitest-environment jsdom */
import { afterEach, describe, expect, it, vi } from "vitest";
import { rememberPostOnboardingNext, takePostOnboardingNext } from "./post-onboarding-next";

const key = "post-onboarding-next:v1";
const path = "/coaching/new?coach=example&pay=ticket";
const ttlMs = 24 * 60 * 60 * 1000;

afterEach(() => {
  vi.restoreAllMocks();
  localStorage.clear();
});

describe("post-onboarding destination", () => {
  it("stores the full path and an expiry 24 hours from the write", () => {
    const now = 1_000;
    vi.spyOn(Date, "now").mockReturnValue(now);
    rememberPostOnboardingNext(path);
    expect(JSON.parse(localStorage.getItem(key)!)).toEqual({ path, expiresAt: now + ttlMs });
  });

  it.each([path, "/coaching?tab=reviews", "/me/history"])("keeps %s once", (next) => {
    rememberPostOnboardingNext(next);
    expect(takePostOnboardingNext()).toBe(next);
    expect(takePostOnboardingNext()).toBeNull();
  });

  it("expires after 24 hours", () => {
    const now = vi.spyOn(Date, "now").mockReturnValue(0);
    rememberPostOnboardingNext(path);
    now.mockReturnValue(ttlMs);
    expect(takePostOnboardingNext()).toBeNull();
    expect(localStorage.getItem(key)).toBeNull();
  });

  it.each([
    "/", "/coaching", "/login?next=/coaching/new", "/login/help", "/register/sent",
    "/me/profile?onboarding=1", "/consent", "/reset-password", "/auth/callback",
    "/terms", "/privacy", "/contact", "/guidelines", "/guardian", "/me/delete", "/goodbye",
    "https://example.com", "//example.com", "/a/..//example.com", "/\\example.com", "/\texample.com",
  ])("rejects %s on both write and read", (next) => {
    rememberPostOnboardingNext(next);
    expect(localStorage.getItem(key)).toBeNull();
    localStorage.setItem(key, JSON.stringify({ path: next, expiresAt: Date.now() + ttlMs }));
    expect(takePostOnboardingNext()).toBeNull();
    expect(localStorage.getItem(key)).toBeNull();
  });

  it.each(["{", "null", '{"path":null,"expiresAt":9999999999999}', '{"path":"/me","expiresAt":"later"}'])(
    "deletes invalid data %s",
    (data) => {
      localStorage.setItem(key, data);
      expect(takePostOnboardingNext()).toBeNull();
      expect(localStorage.getItem(key)).toBeNull();
    },
  );

  it("tries to delete the key when reading fails and tolerates storage exceptions", () => {
    const fail = () => { throw new Error("storage unavailable"); };
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(fail);
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(fail);
    const removeItem = vi.spyOn(Storage.prototype, "removeItem").mockImplementation(fail);
    expect(() => rememberPostOnboardingNext(path)).not.toThrow();
    expect(takePostOnboardingNext()).toBeNull();
    expect(removeItem).toHaveBeenCalledExactlyOnceWith(key);
  });

  it("falls back when access to localStorage itself throws", () => {
    vi.spyOn(window, "localStorage", "get").mockImplementation(() => { throw new Error("unavailable"); });
    expect(() => rememberPostOnboardingNext(path)).not.toThrow();
    expect(takePostOnboardingNext()).toBeNull();
  });
});
