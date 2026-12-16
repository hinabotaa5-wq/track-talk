import { expect, test } from "@playwright/test";

// 購入前チェック（未成年の方は保護者に許可を取ってください）を、未成年（の可能性がある人）にだけ出す（本体 #1045）。
// 出すかどうかは API の purchase_notice_required で決まる。ログイン・API はこのテストの中で差し替える。
// CI の e2e ジョブで、NEXT_PUBLIC_COACHING_ENABLED=1 の Web と一緒に実行する（#1423 項目2）。
test.skip(process.env.PLAYWRIGHT_COACHING_ENABLED !== "1", "コーチングを開いた Web（NEXT_PUBLIC_COACHING_ENABLED=1）と一緒に実行する");
const userID = "11111111-1111-4111-8111-111111111111";
const couponCoach = { id: "22222222-2222-4222-8222-222222222222", name: "テストコーチ", country_code: "JP", events: ["100m"], price_yen: 8000 };
const cases = [
 { name: "minor", birthYear: 2012, required: true as boolean | undefined, shown: true },
 { name: "adult", birthYear: 1995, required: false as boolean | undefined, shown: false },
 // 判定が来ない（古い API）ときは安全側で出す。
 { name: "unknown", birthYear: 2000, required: undefined as boolean | undefined, shown: true },
];
for (const c of cases) {
 test(`${c.name}: 購入前チェックは未成年（の可能性がある人）だけに出す`, async ({ page, context, baseURL }) => {
  const user = { id: userID, aud: "authenticated", role: "authenticated", email: "preview@example.com", app_metadata: {}, user_metadata: {}, identities: [], created_at: new Date().toISOString() };
  const payload = { sub: userID, aud: "authenticated", role: "authenticated", aal: "aal1", exp: Math.floor(Date.now()/1000)+3600, iat: Math.floor(Date.now()/1000) };
  const access_token = `${Buffer.from('{"alg":"HS256","typ":"JWT"}').toString("base64url")}.${Buffer.from(JSON.stringify(payload)).toString("base64url")}.preview`;
  const session = { access_token, token_type: "bearer", refresh_token: "preview", expires_in: 3600, expires_at: payload.exp, user };
  await context.addCookies([{ name: "sb-127-auth-token", value: `base64-${Buffer.from(JSON.stringify(session)).toString("base64url")}`, url: baseURL! }]);
  await page.route("**/auth/v1/**", route => route.fulfill({ json: user }));
  const minor = c.birthYear >= 2008;
  await page.route("**/api/v1/**", async route => {
   const p = new URL(route.request().url()).pathname;
   let body: unknown = {};
   if (p.endsWith("/me")) body = { id:userID,event:"100m",mfa_required:false,overseas_consent:true,documents_consent:true,birth_year:c.birthYear,birth_year_known:true,...(c.required === undefined ? {} : { purchase_notice_required:c.required }) };
   else if (p.endsWith("/me/coaching")) body = { review_open:true,birth_month:null,is_minor:minor,guardian:null,push_devices:0 };
   else if (p.endsWith("/coupons")) body = { coupons: c.name === "adult" ? {
    available: 1, amount_yen: 1000, next_expires_at: "2027-04-01T00:00:00Z",
    items: [
     { id: "fixed", kind: "fixed", amount_yen: 1000, discount_percent: null, expires_at: "2027-04-01T00:00:00Z" },
     { id: "percentage", kind: "percentage", amount_yen: 0, discount_percent: 25, expires_at: "2027-05-01T00:00:00Z" },
    ],
   } : null };
   else if (p.endsWith("/estimate")) body = { due_at:new Date(Date.now()+86400000).toISOString(),coaches_on_duty:true,payments:true,price_yen:500 };
   else if (p.endsWith("/nominees")) body = { price_yen:500,coaches:c.name === "adult" ? [couponCoach] : [] };
   else if (p.endsWith("/notifications")) body = { notifications:[],unread:0 };
   await route.fulfill({json:body});
  });
  await page.goto(c.name === "adult" ? "/coaching/new?coach=" + couponCoach.id : "/coaching/new");
  const checkbox = page.getByRole("checkbox",{name:"保護者に許可をもらいました"});
  // 申込フォームが出たことを、支払いの手前の動画欄で確かめてから判定する。
  await expect(page.getByText("動画の中でどの選手か").first()).toBeVisible({ timeout: 30_000 });
  if (!c.shown) {
   await expect(checkbox).toHaveCount(0);
   const percentage = page.getByRole("button", { name: /25%OFFクーポン/ });
   const fixed = page.getByRole("button", { name: /¥1,000クーポン/ });
   const breakdown = page.getByLabel("クーポンの内訳");
   await expect(percentage).toHaveAttribute("aria-pressed", "true");
   await expect(breakdown).toContainText("クーポン 2,000円 ＝ お支払い 6,000円");
   await fixed.click();
   await expect(fixed).toHaveAttribute("aria-pressed", "true");
   await expect(breakdown).toContainText("クーポン 1,000円 ＝ お支払い 7,000円");
   await page.getByRole("button", { name: "8,000円／回（税込）" }).click();
   await expect(breakdown).toHaveCount(0);
   return;
  }
  await expect(checkbox).toBeVisible();
  await expect(checkbox).not.toBeChecked();
  await checkbox.check();
  await expect(checkbox).toBeChecked();
  // 宣言は購入のたび。開き直すとチェックなしに戻る。
  await page.reload();
  await expect(checkbox).toBeVisible({ timeout: 30_000 });
  await expect(checkbox).not.toBeChecked();
  // チケット制度は廃止した（本体 #1909）。URL はそのままでクーポン専用画面になり、購入の入口はない。
  await page.goto("/me/coaching/tickets");
  await expect(page.getByRole("button",{name:"購入内容を確認する",exact:true})).toHaveCount(0);
  await expect(page.locator("body")).not.toContainText("チケット");
 });
}
