import { expect, test } from "@playwright/test";

// A25: 英語画面文言の再確認と a11y（自動＋キーボード範囲）。
// 表示言語はブラウザ自動判定のみ（手動セレクタは追加しない）。
// 実機・スクリーンリーダーでの確認は未実施（docs/us-us11-launch.md）。
test.describe("US English wording and keyboard a11y", () => {
  test.use({ locale: "en-US", viewport: { width: 1280, height: 720 } });

  test("coaching page renders English navigation without a language selector", async ({ page }) => {
    await page.goto("/coaching");
    const nav = page.locator("header nav[data-main-nav]");
    await expect(nav).toBeVisible();
    await expect(nav.getByRole("link")).toHaveText(["Coach", "Notes", "Meets"]);
    // 手動の言語セレクタは置かない（ブラウザ自動判定のみ）。
    await expect(page.getByRole("combobox", { name: /language|言語/i })).toHaveCount(0);
    await expect(page.getByRole("button", { name: /language|言語/i })).toHaveCount(0);
  });

  test("keyboard Tab reaches navigation links with a visible focus target", async ({ page }) => {
    await page.goto("/coaching");
    await expect(page.locator("header nav[data-main-nav]")).toBeVisible();
    const focused: string[] = [];
    for (let i = 0; i < 12; i += 1) {
      await page.keyboard.press("Tab");
      const label = await page.evaluate(() => {
        const el = document.activeElement as HTMLElement | null;
        if (!el || el === document.body) return "";
        return (el.getAttribute("aria-label") || el.textContent || "").trim();
      });
      if (label) focused.push(label);
    }
    // キーボードだけで主要リンクへ到達できること。
    expect(focused.length).toBeGreaterThan(0);
    expect(focused.some((label) => /Coach|Notes|Meets|TrackTalk/.test(label))).toBe(true);
  });

  test("images and interactive elements expose accessible names", async ({ page }) => {
    await page.goto("/coaching");
    await expect(page.locator("header nav[data-main-nav]")).toBeVisible();
    const unnamed = await page.evaluate(() => {
      const bad: string[] = [];
      document.querySelectorAll("a, button").forEach((el) => {
        const name = (el.getAttribute("aria-label") || el.textContent || "").trim();
        const imgAlt = el.querySelector("img")?.getAttribute("alt")?.trim();
        if (!name && !imgAlt) bad.push(el.tagName);
      });
      return bad;
    });
    expect(unnamed).toEqual([]);
  });
});
