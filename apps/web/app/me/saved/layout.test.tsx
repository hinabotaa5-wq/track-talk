import { afterEach, expect, it, vi } from "vitest";

const redirect = vi.hoisted(() => vi.fn(() => { throw new Error("NEXT_REDIRECT"); }));
vi.mock("next/navigation", () => ({ redirect }));

afterEach(() => { vi.resetModules(); vi.doUnmock("@/lib/features"); redirect.mockClear(); });

it("コミュニティが閉じている間は /coaching へ送る（点検 L2）", async () => {
  vi.doMock("@/lib/features", () => ({ communityEnabled: false }));
  const { default: Layout } = await import("./layout");
  expect(() => Layout({ children: null })).toThrow("NEXT_REDIRECT");
  expect(redirect).toHaveBeenCalledWith("/coaching");
});

it("コミュニティが開いていればそのまま出す", async () => {
  vi.doMock("@/lib/features", () => ({ communityEnabled: true }));
  const { default: Layout } = await import("./layout");
  expect(Layout({ children: "x" })).toBeTruthy();
  expect(redirect).not.toHaveBeenCalled();
});
