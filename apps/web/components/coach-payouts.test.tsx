/** @vitest-environment jsdom */
import { act } from "react";
import type { ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { CoachEarningsSection, PayoutsAdmin } from "./coach-payouts";

const apiFetch = vi.hoisted(() => vi.fn());
vi.mock("@/lib/api", () => ({ apiFetch }));
vi.mock("next/link", () => ({ default: ({ href, children, className }: { href: string; children: ReactNode; className?: string }) => <a href={href} className={className}>{children}</a> }));

it("links to the payout guide from the unregistered notice", async () => {
  const container = document.createElement("div");
  document.body.appendChild(container);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  apiFetch.mockResolvedValue({
    payments: true,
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

async function renderEarnings(payouts_enabled: boolean, stripe_linked: boolean, country_code?: string) {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  apiFetch.mockResolvedValue({
    payments: true,
    country_code,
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

it.each([false, true])("shows Wise instead of Stripe for an overseas coach (stripe_linked=%s)", async (stripeLinked) => {
  const { text, buttons, hasGuide } = await renderEarnings(false, stripeLinked, "US");
  expect(text).toContain("● 受け取り方法: Wise（運営から送金）");
  expect(text).toContain("報酬は TrackTalk の運営が Wise で送金します。Stripe の口座登録は不要です。送金先の情報は運営から別途ご案内します。");
  expect(text).toContain("確定した報酬は、返却した月の翌月15日と返却から30日目の早い方までに、運営が Wise で送金します。最低額や繰り越しはありません。");
  expect(text).not.toContain("翌々月15日");
  expect(text).not.toContain("月末で締め");
  expect(text).not.toContain("受け取り口座:");
  expect(text).not.toContain("翌月15日にStripeを通じて");
  expect(buttons).toEqual([]);
  expect(hasGuide).toBe(false);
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
    expect(container.textContent).toContain("プレミアムの報酬も、その依頼の料金（割引前）の70%（税込）です。クーポンが使われた場合も、割引前の料金をもとに計算します。グループごとの回答とまとめを返却した時に報酬が確定します。");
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
  const payout = { id: "po-1", month: "2026-11", amount_yen: 5000, status: "paid", paid_at: "2026-12-15T00:00:00Z", coach_id: "c1", nickname: "合成コーチ", failure: null };
  apiFetch.mockResolvedValue({ payments: true, coaches: [], payouts: [payout] });
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  try {
    await act(async () => root.render(<PayoutsAdmin token="admin" />));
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
      payments: true, payouts_enabled: false, stripe_linked: false, this_month_yen: 0, unpaid_yen: 0,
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
