// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { applyThemePreference, parseThemePreference, readThemePreference, saveThemePreference, themeColors, themeStartupScript, themeStorageKey } from "./theme";

function addMeta(media: string, content: string) {
  const meta = document.createElement("meta");
  meta.name = "theme-color";
  meta.setAttribute("media", media);
  meta.content = content;
  document.head.appendChild(meta);
  return meta;
}

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  document.documentElement.style.removeProperty("--startup-splash-background");
  localStorage.clear();
  document.documentElement.removeAttribute("data-theme");
  document.head.innerHTML = "";
});

describe("画面の表示の切り替え", () => {
  it("知らない値は端末の設定に合わせる", () => {
    expect(parseThemePreference("dark")).toBe("dark");
    expect(parseThemePreference("light")).toBe("light");
    expect(parseThemePreference("blue")).toBe("system");
    expect(parseThemePreference(null)).toBe("system");
  });

  it("選んだ表示を保存し、html とステータスバーの色に当てる", () => {
    const light = addMeta("(prefers-color-scheme: light)", themeColors.light);
    const dark = addMeta("(prefers-color-scheme: dark)", themeColors.dark);

    saveThemePreference("dark");
    expect(localStorage.getItem(themeStorageKey)).toBe("dark");
    expect(document.documentElement.dataset.theme).toBe("dark");
    expect(light.content).toBe(themeColors.dark);
    expect(dark.content).toBe(themeColors.dark);
    expect(readThemePreference()).toBe("dark");

    saveThemePreference("system");
    expect(localStorage.getItem(themeStorageKey)).toBeNull();
    expect(document.documentElement.hasAttribute("data-theme")).toBe(false);
    expect(light.content).toBe(themeColors.light);
    expect(dark.content).toBe(themeColors.dark);
  });

});

describe("起動時の背景色", () => {
  const background = () => document.documentElement.style.getPropertyValue("--startup-splash-background");

  it.each(["dark", "light"] as const)("明示した %s を端末設定より優先し、後から届く meta にも適用する", (theme) => {
    localStorage.setItem(themeStorageKey, theme);
    vi.stubGlobal("matchMedia", () => ({ matches: theme !== "dark" }));
    const first = addMeta("screen", "");
    new Function(themeStartupScript)();
    expect(background()).toBe(themeColors[theme]);
    expect(document.documentElement.dataset.theme).toBe(theme);
    expect(first.content).toBe(themeColors[theme]);
    const late = addMeta("screen", "");
    document.dispatchEvent(new Event("DOMContentLoaded"));
    expect(late.content).toBe(themeColors[theme]);
    applyThemePreference(theme === "dark" ? "light" : "dark");
    expect(background()).toBe(themeColors[theme]);
  });

  it.each([
    [null, true, "dark"],
    [null, false, "light"],
    ["system", true, "dark"],
    ["blue", true, "dark"],
  ] as const)("保存値 %s、端末ダーク %s なら背景だけを %s にする", (saved, dark, expected) => {
    if (saved) localStorage.setItem(themeStorageKey, saved);
    vi.stubGlobal("matchMedia", (query: string) => ({ matches: query === "(prefers-color-scheme: dark)" && dark }));
    const meta = addMeta("screen", "original");
    new Function(themeStartupScript)();
    expect(background()).toBe(themeColors[expected]);
    expect(document.documentElement.hasAttribute("data-theme")).toBe(false);
    expect(meta.content).toBe("original");
  });

  it("保存値を読めなくても端末設定を使う", () => {
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => { throw new Error("blocked"); });
    vi.stubGlobal("matchMedia", () => ({ matches: true }));
    new Function(themeStartupScript)();
    expect(background()).toBe(themeColors.dark);
  });

  it("matchMedia がなければライト色を使う", () => {
    vi.stubGlobal("matchMedia", undefined);
    new Function(themeStartupScript)();
    expect(background()).toBe(themeColors.light);
  });
});
