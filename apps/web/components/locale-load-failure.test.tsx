// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { LocaleProvider } from "./locale-provider";
import { localePendingClass } from "@/lib/i18n";

vi.mock("next/navigation", () => ({ usePathname: () => "/en" }));
vi.mock("@/lib/i18n", async (original) => ({
  ...await original<typeof import("@/lib/i18n")>(),
  englishLoaded: () => false,
  loadEnglish: async () => { throw new Error("offline"); },
}));

it("辞書取得に失敗しても3秒のタイマーを待たずに画面を表示する", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const root = createRoot(document.createElement("div"));
  document.documentElement.classList.add(localePendingClass);
  try {
    await act(async () => root.render(<LocaleProvider><span /></LocaleProvider>));
    expect(document.documentElement.classList.contains(localePendingClass)).toBe(false);
    expect(document.documentElement.lang).toBe("ja");
  } finally {
    await act(async () => root.unmount());
    vi.unstubAllGlobals();
  }
});
