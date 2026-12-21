import { afterEach, beforeEach, expect, it, vi } from "vitest";

const redirect = vi.hoisted(() => vi.fn(() => { throw new Error("NEXT_REDIRECT"); }));
vi.mock("next/navigation", () => ({ redirect }));

beforeEach(() => {
  vi.resetModules();
  redirect.mockClear();
});
afterEach(() => vi.unstubAllEnvs());

it("コミュニティ閉鎖中は商品レビューへ直リンクでも入れず /coaching へ戻す（本体 #2207）", async () => {
  vi.stubEnv("NEXT_PUBLIC_COMMUNITY_ENABLED", "0");
  const { default: Layout } = await import("./layout");
  expect(() => Layout({ children: null })).toThrow("NEXT_REDIRECT");
  expect(redirect).toHaveBeenCalledWith("/coaching");
});

it("コミュニティ開放中は中身をそのまま出す", async () => {
  vi.stubEnv("NEXT_PUBLIC_COMMUNITY_ENABLED", "1");
  const { default: Layout } = await import("./layout");
  expect(Layout({ children: "x" })).toBeTruthy();
  expect(redirect).not.toHaveBeenCalled();
});
