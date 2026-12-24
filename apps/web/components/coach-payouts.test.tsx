/** @vitest-environment jsdom */
import { act } from "react";
import type { ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { ConfirmProvider } from "@/components/confirm-dialog";
import { ApiRequestError } from "@/lib/api";
import { CoachEarningsSection, PayoutsAdmin } from "./coach-payouts";

const apiFetch = vi.hoisted(() => vi.fn());
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch }));
vi.mock("next/link", () => ({ default: ({ href, children, className }: { href: string; children: ReactNode; className?: string }) => <a href={href} className={className}>{children}</a> }));

it("links to the payout guide from the unregistered notice", async () => {
  const container = document.createElement("div");
  document.body.appendChild(container);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  apiFetch.mockResolvedValue({
    payments: true,
    status: "approved",
    onboarding_allowed: true,
    payouts_enabled: false,
    stripe_linked: false,
    this_month_yen: 0,
    unpaid_yen: 0,
    review_share: 70,
    personal_fee: 25,
    min_payout_yen: 3000,
    payouts: [],
    next_payout_date: null,
    next_payout_yen: null,
  });
  const root = createRoot(container);
  try {
    await act(async () => root.render(<CoachEarningsSection token="test" onReady={() => {}} />));
    expect(container.querySelector('a[href="/coach/payout-guide"]')?.textContent).toBe("登録の手順を見る（模式図付き・10分ほど）");
  } finally {
    await act(async () => root.unmount());
    container.remove();
    vi.unstubAllGlobals();
  }
});

async function renderEarnings(payouts_enabled: boolean, stripe_linked: boolean, country_code: string, status = "approved", onboarding_allowed = country_code === "JP" || stripe_linked) {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  apiFetch.mockResolvedValue({
    payments: true,
    country_code,
    status,
    onboarding_allowed,
    payouts_enabled,
    stripe_linked,
    this_month_yen: 0,
    unpaid_yen: 0,
    review_share: 70,
    personal_fee: 25,
    min_payout_yen: 3000,
    payouts: [],
    next_payout_date: null,
    next_payout_yen: null,
  });

  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  try {
    await act(async () => root.render(<CoachEarningsSection token="test" onReady={() => {}} />));
    return {
      text: container.textContent ?? "",
      buttons: [...container.querySelectorAll("button")].map((button) => button.textContent),
      hasGuide: container.querySelector('a[href="/coach/payout-guide"]') !== null,
    };
  } finally {
    await act(async () => root.unmount());
    container.remove();
    vi.unstubAllGlobals();
  }
}

it.each([
  { payouts_enabled: false, stripe_linked: false, label: "受け取り口座: 未登録", button: "受け取り口座を登録する" },
  { payouts_enabled: false, stripe_linked: true, label: "受け取り口座: 登録の途中・確認中", button: "登録を続ける" },
  { payouts_enabled: true, stripe_linked: true, label: "受け取り口座: 登録済み", button: null },
])("shows the payout account status clearly ($label)", async ({ payouts_enabled, stripe_linked, label, button }) => {
  const { text } = await renderEarnings(payouts_enabled, stripe_linked, "JP");
  expect(text).toContain(label);
  if (button) {
    expect(text).toContain(button);
  } else {
    expect(text).not.toContain("受け取り口座を登録する");
    expect(text).not.toContain("登録を続ける");
  }
});

it.each([false, true])("shows Wise payment guidance for an overseas coach (stripe_linked=%s)", async (stripeLinked) => {
  const { text, buttons, hasGuide } = await renderEarnings(false, stripeLinked, "US");
  expect(text).toContain("● 受け取り方法: Wise（運営から送金）");
  expect(text).toContain("報酬は TrackTalk の運営が Wise で送金します。Stripe の口座登録は不要です。送金先の情報は運営から別途ご案内します。");
  expect(text).toContain("確定した報酬は、返却した月の翌月15日と返却から30日目の早い方までに、運営が Wise で送金します。最低額や繰り越しはありません。");
  expect(text).not.toContain("翌々月15日");
  expect(text).not.toContain("月末で締め");
  expect(text).not.toContain("受け取り口座:");
  expect(text).not.toContain("翌月15日にStripeを通じて");
  // Wise コーチには Stripe 登録ボタンを出さない（R-17）。
  expect(buttons).toEqual([]);
  expect(hasGuide).toBe(false);
});

it.each(["withdrawn", "ended", "suspended"])("shows settlement onboarding copy for a %s coach", async (status) => {
  const domestic = await renderEarnings(false, false, "JP", status, true);
  expect(domestic.text).toContain("残りの報酬を受け取るには、Stripe で本人確認と受け取り口座の登録を済ませてください。");
  expect(domestic.text).not.toContain("受付を始めたり");
  expect(domestic.buttons).toEqual(["受け取り口座を登録する"]);
  const overseas = await renderEarnings(false, false, "US", status, false);
  expect(overseas.text).toContain("受け取り方法: Wise");
  expect(overseas.buttons).toEqual([]);
});

it("does not offer onboarding when the API disallows it", async () => {
  const earnings = await renderEarnings(false, false, "JP", "withdrawn", false);
  expect(earnings.buttons).toEqual([]);
  expect(earnings.hasGuide).toBe(false);
});

it.each([
  { date: "2026-12-15", yen: 1050 },
  { date: null, yen: null },
])("shows the approved payout copy only when a schedule is available ($date)", async ({ date, yen }) => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  apiFetch.mockResolvedValue({
    payments: true,
    payouts_enabled: true,
    this_month_yen: 0,
    unpaid_yen: 1050,
    review_share: 70,
    personal_fee: 25,
    min_payout_yen: 3000,
    payouts: [],
    next_payout_date: date,
    next_payout_yen: yen,
  });

  const container = document.createElement("div");
  const root = createRoot(container);
  try {
    await act(async () => root.render(<CoachEarningsSection token="test" onReady={() => {}} />));
    expect(container.textContent).toContain("スタンダードの報酬は、その依頼の料金（割引前）の70%（税込）です。クーポンが使われた場合も、割引前の料金をもとに計算します。返却した時に報酬が確定します。");
    expect(container.textContent).toContain("プレミアムの報酬も、その依頼の料金（割引前）の70%（税込）です。");
    expect(container.textContent).not.toContain("継続プランの受取額");
    expect(container.textContent).not.toContain("チケットで申し込んだスタンダードは1件700円");
    expect(container.textContent).not.toContain("スタンダードの報酬は1件700円");
    expect(container.textContent).toContain("プレミアムの報酬も、その依頼の料金（割引前）の70%（税込）です。クーポンが使われた場合も、割引前の料金をもとに計算します。動画ごとの回答を返却した時に報酬が確定します。");
    expect(container.textContent?.match(/クーポンが使われた場合も、割引前の料金をもとに計算します。/g)).toHaveLength(2);
    expect(container.textContent).toContain("翌月15日にStripeを通じて登録済みの銀行口座へ振り込みます。");
    // 本体 #1501：繰り越しは1回まで（累積型から戻した）。
    expect(container.textContent).toContain("確定した報酬は月末で締め、翌月15日にStripeを通じて登録済みの銀行口座へ振り込みます。繰り越し分を含む支払対象額が3,000円未満の場合は1回だけ繰り越し、翌々月15日に金額にかかわらず支払います。");
    expect(container.textContent).not.toContain("累積");
    expect(container.textContent).not.toContain("チケットのまとめ買い割引");
    if (date) {
      expect(container.textContent).toContain("次回のお支払い予定日：2026年12月15日");
      expect(container.textContent).toContain("お支払い予定額：1,050円");
      expect(container.textContent).toContain("金額と日付は予定です。返金の精算や口座の状態によって変わることがあります。");
    } else {
      expect(container.textContent).not.toContain("次回のお支払い予定日");
      expect(container.textContent).not.toContain("お支払い予定額");
    }
  } finally {
    await act(async () => root.unmount());
    vi.unstubAllGlobals();
  }
});

// 本体 #1278 T11: 送金の管理画面だけ表の共通デザインにそろえ、コーチ本人側は変えない。
it("PayoutsAdmin の送金ボタンは Button、送金記録は glass カード。コーチ本人側は現行のまま", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const payout = { id: "po-1", month: "2026-11", amount_yen: 5000, status: "paid", paid_at: "2026-12-15T00:00:00Z", coach_id: "c1", name: "合成コーチ", failure: null };
  apiFetch.mockResolvedValue({ payments: true, coaches: [], payouts: [payout] });
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  try {
    await act(async () => root.render(<ConfirmProvider><PayoutsAdmin token="admin" /></ConfirmProvider>));
    // 本体 #1501：送金画面の説明も繰り越し1回までに戻す。
    expect(container.textContent).toContain("毎月1日から14日のあいだに押してください。コーチの銀行口座への入金は毎月15日です。前の月までの分が3,000円に届かないコーチは翌月に1回だけ繰り越します（繰り越した翌月と、承認済みでなくなったコーチには、届かなくても送ります）。");
    expect(container.textContent).not.toContain("累積");
    const run = [...container.querySelectorAll("button")].find((b) => b.textContent === "前の月までの報酬を送金する")!;
    expect(run.className).toContain("rounded-full");
    expect(run.className).toContain("min-h-11");
    expect(run.className).toContain("w-full");
    expect(run.getAttribute("type")).toBe("button");
    const li = [...container.querySelectorAll("li")].find((el) => el.textContent?.includes("合成コーチ"))!;
    expect(li.className).toContain("glass");
    expect(li.className).not.toContain("border-t");

    apiFetch.mockResolvedValue({
      payments: true, status: "approved", onboarding_allowed: true, payouts_enabled: false, stripe_linked: false, this_month_yen: 0, unpaid_yen: 0,
      review_share: 70, personal_fee: 25, min_payout_yen: 3000, payouts: [{ id: "po-2", month: "2026-11", amount_yen: 5000, status: "paid", paid_at: null }],
      next_payout_date: null, next_payout_yen: null,
    });
    await act(async () => root.render(<CoachEarningsSection token="test" onReady={() => {}} />));
    const onboard = [...container.querySelectorAll("button")].find((b) => b.textContent === "受け取り口座を登録する")!;
    expect(onboard.className).toContain("rounded-md");
    expect(onboard.className).not.toContain("rounded-full");
    const coachLi = container.querySelector("li")!;
    expect(coachLi.className).toContain("border-t");
    expect(coachLi.className).not.toContain("glass");
  } finally {
    await act(async () => root.unmount());
    container.remove();
    vi.unstubAllGlobals();
  }
});

it.each([false, true, "blocked"])("confirms the Wise amount and refreshes the list (conflict=%s)", async (conflict) => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  apiFetch.mockReset();
  const suspended = { profile_id: "overseas", name: "海外コーチ", status: "suspended", country_code: "GB", is_test: false, unpaid_yen: 1900, settleable_yen: 1200 };
  const domestic = { profile_id: "domestic", name: "国内コーチ", status: "ended", country_code: "JP", is_test: false, unpaid_yen: 1500, settleable_yen: 1500 };
  const first = { payments: true, coaches: [suspended, domestic], payouts: [] };
  const latest = {
    ...first,
    coaches: [{ ...suspended, payout_blockers: conflict === "blocked" ? ["tax_status_unconfirmed"] : [], settleable_yen: conflict ? 1500 : 0 }, domestic],
    payouts: conflict ? [] : [{ id: "wise-1", name: "海外コーチ", method: "wise", month: "2026-12", amount_yen: 1200, status: "paid" }],
  };
  const conflictMessage = "精算できる金額が変わりました。";
  apiFetch.mockResolvedValueOnce(first);
  if (conflict === "blocked") apiFetch.mockRejectedValueOnce(new ApiRequestError(409, { error: {
    code: "payout_confirmation_required", message: "確認が必要です", reasons: ["wise_identity_unverified"],
  } }));
  else if (conflict) apiFetch.mockRejectedValueOnce(new ApiRequestError(409, conflictMessage));
  else apiFetch.mockResolvedValueOnce({ id: "wise-1" });
  apiFetch.mockResolvedValueOnce(latest);
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  try {
    await act(async () => root.render(<ConfirmProvider><PayoutsAdmin token="admin" /></ConfirmProvider>));
    const findRow = (name: string) => [...container.querySelectorAll("li")].find((row) => row.textContent?.includes(name));
    const overseasRow = findRow("海外コーチ");
    expect(overseasRow?.textContent).toContain("停止中 · Wise");
    expect(findRow("国内コーチ")?.textContent).toContain("登録終了");
    expect(findRow("国内コーチ")?.querySelector("button")?.textContent).toBe("テスト用にする");
    const open = overseasRow?.querySelector("button");
    expect(open?.textContent).toBe("Wiseで送金済みにする");
    // 送金番号を入れるまでは押せない（穴調査 4-7）。
    expect((open as HTMLButtonElement).disabled).toBe(true);
    const ref = overseasRow!.querySelector<HTMLInputElement>('[data-testid="wise-reference-overseas"]')!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(ref, " W-123456 ");
      ref.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect((open as HTMLButtonElement).disabled).toBe(false);
    await act(async () => open?.click());
    const dialog = container.querySelector('[role="alertdialog"]');
    expect(dialog?.textContent).toContain("Wise で送金済みの 1,200円 を記録します。");
    expect(dialog?.textContent).toContain("一覧の未払い額は 1,900円 です。");
    expect(dialog?.textContent).toContain("送金番号：W-123456");
    expect(apiFetch).toHaveBeenCalledTimes(1);
    await act(async () => dialog?.querySelector("button")?.click());
    expect(apiFetch.mock.calls).toEqual([
      ["/v1/admin/coaching/payouts", { token: "admin" }],
      ["/v1/admin/coaching/payouts/manual", { method: "POST", token: "admin", body: '{"coach_id":"overseas","expected_unpaid_yen":1200,"external_reference":"W-123456"}' }],
      ["/v1/admin/coaching/payouts", { token: "admin" }],
    ]);
    if (conflict === "blocked") {
      expect(container.querySelector('[role="status"]')?.textContent).toBe("確認が必要です Wiseの本人確認が未完了");
      expect(findRow("海外コーチ")?.textContent).toContain("税務身分が未確認");
      expect(findRow("海外コーチ")?.textContent).not.toContain("Wiseで送金済みにする");
    } else if (conflict) {
      expect(container.querySelector('[role="status"]')?.textContent).toBe(conflictMessage);
      expect(findRow("海外コーチ")?.querySelector("button")).not.toBeNull();
    } else {
      expect(findRow("海外コーチ")?.querySelector("button")?.textContent).toBe("テスト用にする");
      expect(container.textContent).toContain("送金済み · Wise");
    }
  } finally {
    await act(async () => root.unmount());
    container.remove();
    vi.unstubAllGlobals();
  }
});

it("marks test coaches as excluded from payouts and can remove the flag (#1814)", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  apiFetch.mockReset();
  const testCoach = { profile_id: "test-coach", name: "テストコーチ", status: "ended", country_code: "GB", is_test: true, unpaid_yen: 2100, settleable_yen: 2100 };
  apiFetch.mockResolvedValueOnce({ payments: true, coaches: [testCoach], payouts: [] });
  apiFetch.mockResolvedValueOnce({ application: { is_test: false } });
  apiFetch.mockResolvedValueOnce({ payments: true, coaches: [{ ...testCoach, is_test: false }], payouts: [] });
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  try {
    await act(async () => root.render(<ConfirmProvider><PayoutsAdmin token="admin" /></ConfirmProvider>));
    const row = [...container.querySelectorAll("li")].find((li) => li.textContent?.includes("テストコーチ"));
    expect(row?.textContent).toContain("テスト（送金対象外）");
    const buttons = [...(row?.querySelectorAll("button") ?? [])];
    expect(buttons.map((b) => b.textContent)).toEqual(["テスト用を外す"]);
    await act(async () => buttons[0]?.click());
    expect(apiFetch.mock.calls[1]).toEqual([
      "/v1/admin/coaching/coaches/test-coach/test-flag",
      { method: "POST", token: "admin", body: '{"is_test":false}' },
    ]);
  } finally {
    await act(async () => root.unmount());
    container.remove();
    vi.unstubAllGlobals();
  }
});

// 本体 #2406：退会済みコーチの未送金は人ごとの行で出し、行ごとに参照番号を付けて精算を記録する。
// 帰属未特定の行は人別には分けず、unattributed を明示してまとめて精算する。
it("records a withdrawn coach payout per coach and settles the unattributed bucket only as a whole", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  apiFetch.mockReset();
  const rows = [
    { former_coach_id: "coach-a", name: "退会コーチA", country_code: "JP", earnings: 2, unpaid_yen: 1900, settleable_yen: 1500, open_payout_yen: 600, oldest: "2026-11-01" },
    { former_coach_id: "coach-b", name: "退会コーチB", country_code: "GB", earnings: 1, unpaid_yen: 2000, settleable_yen: 2000, open_payout_yen: 0, oldest: "2026-11-10" },
    { former_coach_id: null, name: null, country_code: null, earnings: 1, unpaid_yen: 3000, settleable_yen: 3000, open_payout_yen: 900, oldest: "2026-10-01" },
  ];
  apiFetch.mockResolvedValue({ payments: true, coaches: [], payouts: [], withdrawn_unpaid_by_coach: rows });
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  try {
    await act(async () => root.render(<ConfirmProvider><PayoutsAdmin token="admin" /></ConfirmProvider>));
    const items = [...container.querySelectorAll('[data-testid="withdrawn-coach"]')];
    expect(items).toHaveLength(3);
    expect(items[0].textContent).toContain("退会コーチA");
    expect(items[0].textContent).toContain("未送金 2件");
    expect(items[1].textContent).toContain("退会コーチB");
    expect(items[2].textContent).toContain("帰属未特定");
    expect(items[2].textContent).toContain("まとめて精算済みにします");

    const input = items[0].querySelector<HTMLInputElement>('[data-testid="withdrawn-reference"]')!;
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
    await act(async () => {
      setter.call(input, "bank-a-1");
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    // B の入力欄は A の入力で埋まらない（人ごとの参照番号）。
    expect(items[1].querySelector<HTMLInputElement>('[data-testid="withdrawn-reference"]')!.value).toBe("");
    await act(async () => items[0].querySelector("button")!.click());
    expect(document.body.textContent).toContain("退会コーチA さんに外部で送金済みの");
    const confirm = [...document.querySelectorAll("button")].find((b) => b.textContent === "送金済みにする")!;
    await act(async () => confirm.click());
    const post = apiFetch.mock.calls.find(([path]) => path === "/v1/admin/coaching/payouts/withdrawn-manual");
    expect(post).toBeTruthy();
    expect(JSON.parse(post![1].body)).toEqual({ former_coach_id: "coach-a", expected_unpaid_yen: 2100, external_reference: "bank-a-1" });

    apiFetch.mockClear();
    const after = [...container.querySelectorAll('[data-testid="withdrawn-coach"]')];
    const uInput = after[2].querySelector<HTMLInputElement>('[data-testid="withdrawn-reference"]')!;
    await act(async () => {
      setter.call(uInput, "bank-u-1");
      uInput.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await act(async () => after[2].querySelector("button")!.click());
    expect(document.body.textContent).toContain("元のコーチが分からない分の");
    const confirmU = [...document.querySelectorAll("button")].find((b) => b.textContent === "送金済みにする")!;
    await act(async () => confirmU.click());
    const postU = apiFetch.mock.calls.find(([path]) => path === "/v1/admin/coaching/payouts/withdrawn-manual");
    expect(JSON.parse(postU![1].body)).toEqual({ unattributed: true, expected_unpaid_yen: 3900, external_reference: "bank-u-1" });
  } finally {
    await act(async () => root.unmount());
    container.remove();
    vi.unstubAllGlobals();
  }
});
