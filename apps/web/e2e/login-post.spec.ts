import { expect, test } from "@playwright/test";

test("login then publish a text post", async ({ page }) => {
  test.skip(!process.env.CI, "CI の API と一緒に実行する");
  test.setTimeout(90_000);

  await page.goto("/login?next=/posts/new");
  // 未ログイン時の言語選択プロンプトは米国からのアクセス時だけ出る（本体 #565）。国の判定がない CI では出ない。
  await page.getByPlaceholder("メール").fill("runner@example.com");
  await page.getByPlaceholder("パスワード").fill("password1");
  await page.getByRole("button", { name: "ログイン", exact: true }).click();
  // 登録画面を通らずにログインした人も、規約などと海外への提供に1回で同意する。
  await expect(page.getByRole("heading", { name: "利用にあたっての同意" })).toBeVisible({ timeout: 20_000 });
  await expect(page.getByRole("checkbox")).toHaveCount(1);
  await expect(page.getByRole("checkbox")).toHaveAccessibleName("利用規約・コミュニティガイドライン・プライバシーポリシーに同意する");
  await expect(page.getByRole("button", { name: "同意して続ける" })).toBeDisabled();
  await page.getByRole("checkbox").check();
  await page.getByRole("button", { name: "同意して続ける" }).click();
  // はじめてのログインは、ニックネーム・生まれた年を決めるまで先に進めない。
  for (const width of [360, 390]) {
    await page.setViewportSize({ width, height: 844 });
    await expect(page.getByRole("heading", { name: "ニックネームを決めよう" })).toBeVisible({ timeout: 20_000 });
    await expect(page.getByRole("textbox", { name: "ニックネーム" })).toBeVisible();
    await expect(page.getByRole("combobox", { name: "生まれた年" })).toBeVisible();
    await expect(page.getByRole("combobox")).toHaveCount(1);
    await expect(page.getByRole("button", { name: "保存" })).toBeVisible();
    await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
  }
  await page.getByPlaceholder("ニックネーム").fill("あされん");
  // 生まれた年は選択形式（本体 #1205）。
  await page.getByLabel("生まれた年").selectOption("2000");
  await page.getByRole("button", { name: "保存" }).click();
  // 初回設定のあと、ログイン前に開こうとしていた投稿フォームへ戻る（#1261）。
  await expect(page).toHaveURL("/posts/new", { timeout: 20_000 });
  await expect(page.getByRole("heading", { name: "文章・写真" })).toBeVisible({ timeout: 20_000 });

  const body = `朝練の話 ${Date.now()}\n今日のスタートを共有します`;
  await page.getByLabel("詳細").fill(body);
  await page.getByRole("button", { name: "投稿する" }).click();
  // フィードを当面閉じたため、投稿後は /?sort=new からリダイレクトで /coaching?sort=new に着地する（#1008）。
  // フィード復帰時に投稿の見え方確認（投稿本文のリンクが見えること）へ戻す。
  await expect.poll(() => {
    const url = new URL(page.url());
    return `${url.pathname}?${url.searchParams.toString()}`;
  }, { timeout: 20_000 }).toBe("/coaching?sort=new");

  await page.goto("/me/profile");
  for (const width of [360, 390]) {
    await page.setViewportSize({ width, height: 844 });
    await expect(page.getByRole("heading", { name: "ニックネームの変更" })).toBeVisible({ timeout: 20_000 });
    await expect(page.getByRole("textbox", { name: "ニックネーム" })).toHaveValue("あされん");
    await expect(page.getByRole("combobox")).toHaveCount(0);
    await expect(page.getByRole("button", { name: "保存" })).toBeVisible();
    await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
  }
});
