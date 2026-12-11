import { devices, expect, test, type Page } from "@playwright/test";

// ホーム画面追加バナーを固定 CTA（申し込みボタン）の上に積む（本体 #1614）。
// コーチングを開いた Web（NEXT_PUBLIC_COACHING_ENABLED=1）と一緒に実行し、API はテストの中で差し替える。
test.skip(process.env.PLAYWRIGHT_COACHING_ENABLED !== "1", "コーチングを開いた Web（NEXT_PUBLIC_COACHING_ENABLED=1）と一緒に実行する");

test.use({
  viewport: { width: 390, height: 664 },
  userAgent: devices["iPhone 13"].userAgent,
  isMobile: true,
  hasTouch: true,
});

function coach(id: string, onDuty: boolean) {
  return {
    id,
    name: onDuty ? "受付中コーチ" : "停止中コーチ",
    name_en: null,
    photo_url: "https://img.example/c.jpg",
    tier: "coach",
    events: ["100m", "200m"],
    best_record: "100m 10.76",
    achievements: "全国大会 優勝",
    years: 5,
    sns_urls: [],
    hitokoto: "一緒に速くなりましょう。",
    on_duty: onDuty,
    country_code: "JP",
    review_price_yen: 8000,
    premium_price_yen: 12000,
    plans: [],
    service_types: [],
    rating_count: 0,
    rating_average: 0,
  };
}

const openCoach = coach("2f6d0a8e-1111-4c2b-9a7e-3c332627b25f", true);
const closedCoach = coach("2f6d0a8e-2222-4c2b-9a7e-3c332627b25f", false);

async function setup(page: Page, coaches: ReturnType<typeof coach>[], delayMs = 0) {
  // 2回目訪問の状態にする（初回はバナーを出さない仕様）。
  await page.addInitScript(() => {
    localStorage.setItem("tracktalk:install-guide-visit-count", "1");
  });
  await page.route("https://img.example/**", (route) => route.abort());
  await page.route("**/api/v1/**", async (route) => {
    const path = new URL(route.request().url()).pathname;
    if (delayMs > 0 && (path.endsWith("/coaching/featured-coaches") || path.includes("/coaches/"))) {
      await new Promise((resolve) => setTimeout(resolve, delayMs));
    }
    let body: unknown = {};
    if (path.endsWith("/coaching/featured-coaches")) {
      body = { coach_ids: coaches.map((c) => c.id) };
    } else if (path.includes("/coaches/")) {
      body = coaches.find((c) => path.endsWith(c.id)) ?? {};
    }
    await route.fulfill({ json: body });
  });
}

async function expectStackedAboveCta(page: Page) {
  const banner = page.locator(".install-guide-banner");
  const cta = page.locator('[data-testid="featured-cta"]');
  await expect(banner).toBeVisible();
  await expect(cta).toBeVisible();
  // バナーの下端が CTA の上端から8px上にあり、重なっていないこと。
  await expect.poll(async () => {
    const b = await banner.boundingBox();
    const c = await cta.boundingBox();
    if (!b || !c) return false;
    return Math.abs(c.y - (b.y + b.height) - 8) <= 1;
  }).toBe(true);
}

test("受付中コーチではバナーが申し込みボタンの上に積まれ、ボタンがタップできる", async ({ page }) => {
  await setup(page, [openCoach]);
  await page.goto("/coaching");
  await expectStackedAboveCta(page);
  await page.locator('[data-testid="featured-cta"] a').first().tap({ trial: true });
});

test("受付停止中コーチでは CTA が高くなった分だけバナーが上に積まれる", async ({ page }) => {
  await setup(page, [closedCoach]);
  await page.goto("/coaching");
  await expect(page.getByText("現在は受付を停止しています")).toBeVisible();
  await expectStackedAboveCta(page);
});

test("スライドを切り替えてもバナーが CTA に重ならない", async ({ page }) => {
  await setup(page, [openCoach, closedCoach]);
  await page.goto("/coaching");
  await expectStackedAboveCta(page);
  await page.getByRole("button", { name: "2人目のコーチを表示" }).tap();
  await expectStackedAboveCta(page);
});

test("バナーを閉じると消え、再読み込みしても却下期間中は出ない", async ({ page }) => {
  await setup(page, [openCoach]);
  await page.goto("/coaching");
  await expectStackedAboveCta(page);
  await page.locator(".install-guide-banner").getByRole("button", { name: "閉じる" }).tap();
  await expect(page.locator(".install-guide-banner")).toBeHidden();
  await page.reload();
  await expect(page.locator('[data-testid="featured-cta"]')).toBeVisible();
  await expect(page.locator(".install-guide-banner")).toBeHidden();
});

test("バーの無い画面では従来位置にあり、md 幅では表示されない", async ({ page }) => {
  await setup(page, [openCoach]);
  await page.goto("/terms");
  const banner = page.locator(".install-guide-banner");
  const nav = page.getByRole("navigation", { name: "メイン" });
  await expect(banner).toBeVisible();
  await expect.poll(async () => {
    const b = await banner.boundingBox();
    const n = await nav.boundingBox();
    if (!b || !n) return false;
    return Math.abs(n.y - (b.y + b.height) - 8) <= 1;
  }).toBe(true);
  await page.setViewportSize({ width: 1280, height: 800 });
  await expect(banner).toBeHidden();
});

test("CTA が遅れて出現しても、出現後にバナーがその上に移る", async ({ page }) => {
  await setup(page, [openCoach], 800);
  await page.goto("/coaching");
  await expect(page.locator(".install-guide-banner")).toBeVisible();
  await expectStackedAboveCta(page);
});
