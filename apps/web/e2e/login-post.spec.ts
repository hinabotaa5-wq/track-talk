import { expect, test } from "@playwright/test";

test("login then post page redirects to coaching while community is closed", async ({ page }) => {
  test.skip(!process.env.CI, "CI の API と一緒に実行する");
  test.setTimeout(90_000);

  await page.goto("/login?next=/posts/new");
  // 未ログイン時の言語選択プロンプトは米国からのアクセス時だけ出る（本体 #565）。国の判定がない CI では出ない。
  await page.getByLabel("メール", { exact: true }).fill("runner@example.com");
  await page.getByLabel("パスワード", { exact: true }).fill("password1");
  await page.getByRole("button", { name: "ログイン", exact: true }).click();
  // 登録画面を通らずにログインした人も、規約などと国外への提供に同意する（国外提供は別のチェック、#2316 1H-04）。
  await expect(page.getByRole("heading", { name: "利用にあたっての同意" })).toBeVisible({ timeout: 20_000 });
  await expect(page.getByRole("checkbox")).toHaveCount(2);
  await expect(page.getByRole("checkbox", { name: "利用規約・コミュニティガイドライン・プライバシーポリシーに同意する。" })).toBeVisible();
  await expect(page.getByRole("checkbox", { name: "国外への個人情報の提供に同意する", exact: true })).toBeVisible();
  await expect(page.getByRole("checkbox", { name: "保護者も同意しています" })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "同意して続ける" })).toBeDisabled();
  await page.getByRole("checkbox", { name: "利用規約・コミュニティガイドライン・プライバシーポリシーに同意する。" }).check();
  // 規約などだけでは続けられない。国外提供の同意も要る。
  await expect(page.getByRole("button", { name: "同意して続ける" })).toBeDisabled();
  await page.getByRole("checkbox", { name: "国外への個人情報の提供に同意する", exact: true }).check();
  await page.getByRole("button", { name: "同意して続ける" }).click();
  // はじめてのログインは、種目・生まれた年を決めるまで先に進めない。
  await expect(page.getByRole("heading", { name: "種目を決めよう" })).toBeVisible({ timeout: 20_000 });
  // 種目は複数選択のチップになった（本体 #1362）。100m のチップを押して選ぶ。
  await page.getByRole("button", { name: "100m", exact: true }).click();
  await expect(page.getByRole("button", { name: "100m", exact: true })).toHaveAttribute("aria-pressed", "true");
  // 生まれた年も登録するまで先に進めない（本体 #1045）。欄は種目の下に出る。
  // 生まれた年は選択形式（本体 #1205）。
  await page.getByLabel("生まれた年").selectOption("2000");
  await page.getByRole("button", { name: "保存" }).click();
  // 無料コミュニティは未提供のため、初回設定のあと投稿フォームへ戻っても
  // /coaching へリダイレクトされる（本体 #1962）。提供開始時は投稿フォームの
  // 確認（見出し「文章・写真」・投稿して /coaching?sort=new に着地）へ戻す。
  await expect(page).toHaveURL("/coaching", { timeout: 20_000 });
});
