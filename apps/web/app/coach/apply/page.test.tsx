/** @vitest-environment jsdom */
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import CoachApplyPage from "./page";
const apiFetch = vi.fn();
const session = {};
vi.mock("@/components/auth-provider", () => ({ useAuth: () => ({ session, profile: {}, token: "test", loading: false }) }));
vi.mock("next/navigation", () => ({ useRouter: () => ({ replace: vi.fn() }) }));
vi.mock("next/link", () => ({ default: ({ href, children, replace, ...props }: { href: string; children: ReactNode; replace?: boolean }) => <a href={href} data-replace={replace} {...props}>{children}</a> }));
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: (...args: unknown[]) => apiFetch(...args) }));
const application = { name: "コーチの名前", tier: "coach", events: ["100m"], best_record: "10秒95", achievements: "全国大会", sns_urls: ["@tracktalk.office", "https://example-club.jp/"], hitokoto: "よろしくお願いします", status: "pending", applied_at: "2026-10-24T00:00:00Z", photo_url: "photo", years: 8 };
let root: Root;
let container: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  apiFetch.mockReset();
  container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); });
// 本体 #1202：コーチ登録は招待コードだけ。応募画面は「登録状況の確認＋招待コード入力」の画面で、
// どの状態でもプロフィールの入力欄は出さない。
const statuses = ["pending", "approved", "rejected", "suspended", "withdrawn", "ended"] as const;
const inviteInput = () => container.querySelector('input[aria-label="招待コード"]');

it.each([null, ...statuses])("状態 %s でもプロフィールの入力欄・応募ボタンを出さない（#1202 T6）", async (status) => {
  apiFetch.mockResolvedValue({ application: status ? { ...application, status } : null });
  await act(async () => root.render(<CoachApplyPage />));
  expect(container.querySelector('input[autocomplete="name"]')).toBeNull();
  expect(container.querySelector("textarea")).toBeNull();
  expect(container.querySelector('input[type="file"]')).toBeNull();
  expect(container.querySelector("fieldset")).toBeNull();
  expect(container.querySelectorAll("input")).toHaveLength(inviteInput() ? 2 : 0);
  const buttons = [...container.querySelectorAll("button")].map((b) => b.textContent);
  expect(buttons.filter((b) => b !== "招待コードで登録する")).toEqual([]);
  for (const text of ["応募する", "応募内容を更新する", "希望価格（任意）", "担当種目(複数可)", "顔写真", "コーチに応募する"]) {
    expect([...container.querySelectorAll("button, legend, label span, h1")].some((el) => el.textContent === text), text).toBe(false);
  }
  expect(apiFetch.mock.calls.some(([path]) => path === "/v1/coach/applications")).toBe(false);
});

it.each([null, "pending", "rejected", "withdrawn"])("状態 %s では招待フォームを出す（#1202 T7）", async (status) => {
  apiFetch.mockResolvedValue({ application: status ? { ...application, status } : null });
  await act(async () => root.render(<CoachApplyPage />));
  expect(container.textContent).toContain("招待コードでコーチ登録");
  expect(inviteInput()).not.toBeNull();
});

it.each(["approved", "suspended", "ended"])("状態 %s では招待フォームを出さない（#1202 T7）", async (status) => {
  apiFetch.mockResolvedValue({ application: { ...application, status } });
  await act(async () => root.render(<CoachApplyPage />));
  expect(container.textContent).not.toContain("招待コードでコーチ登録");
  expect(inviteInput()).toBeNull();
});

it("見出しと導入文は登録状況の確認と招待コード入力の画面であることを示す（#1202）", async () => {
  apiFetch.mockResolvedValue({ application: null });
  await act(async () => root.render(<CoachApplyPage />));
  expect(container.querySelector("h1")?.textContent).toBe("コーチ登録");
  expect(container.textContent).toContain("コーチの登録状況を確認できます。招待コードをお持ちの方は、下の欄から登録できます。");
  expect(container.textContent).not.toContain("運営が内容を確認して、結果をこの画面でお知らせします。");
  // 応募がなければ状態バナーと読み取り専用の内容は出ない。
  expect(container.querySelector("dl")).toBeNull();
});

it("pending は状態バナー・読み取り専用の内容・取り下げリンクを出し、書き直しに触れない（#1202 T8）", async () => {
  apiFetch.mockResolvedValue({ application });
  await act(async () => root.render(<CoachApplyPage />));
  expect(container.textContent).toContain("運営が内容を確認しています。");
  expect(container.textContent).not.toContain("書き直せます");
  expect(container.querySelector('a[href="/coach/withdraw"]')?.textContent).toBe("登録を取り下げる");
  const dl = container.querySelector("dl")!;
  expect(dl.textContent).toContain("コーチの名前");
  expect(dl.textContent).toContain("全国大会");
  expect(dl.textContent).toContain("よろしくお願いします");
});

it.each([
  ["rejected", "今回は見送りになりました。", "もう一度応募"],
  ["withdrawn", "コーチをやめました。", "もう一度応募"],
])("%s の状態文言は再応募に触れない（#1202 T8）", async (status, note, stale) => {
  apiFetch.mockResolvedValue({ application: { ...application, status } });
  await act(async () => root.render(<CoachApplyPage />));
  expect(container.textContent).toContain(note);
  expect(container.textContent).not.toContain(stale);
  expect(container.textContent).not.toContain("内容を見直して");
  expect(container.querySelector("dl")).not.toBeNull();
});

it("承認済みの読み取り表示は「ひとこと」を行で分け、SNSの見出しを戻す", async () => {
  apiFetch.mockResolvedValue({ application: { ...application, status: "approved" } });
  await act(async () => root.render(<CoachApplyPage />));
  expect(container.querySelector("form")).toBeNull();
  expect(container.textContent).toContain("よろしくお願いします");
  expect(container.textContent).toContain("SNS・ホームページ");
  expect(container.textContent).not.toContain("SNS・ホームページ・ひとこと");
  expect(container.querySelector('a[href="/coach"]')?.textContent).toBe("コーチ画面へ");
});

// 本体 #1191：読み取り表示の記録ピルの表示モード。
it("読み取り表示では active_coach のとき記録の代わりにタグが出る（本体 #1191）", async () => {
  apiFetch.mockResolvedValue({ application: { ...application, status: "approved", best_record_display: "active_coach" } });
  await act(async () => root.render(<CoachApplyPage />));
  expect(container.querySelector("dl")?.textContent).toContain("現役コーチ");
  expect(container.querySelector("dl")?.textContent).not.toContain("10秒95");
});

it("招待コードの受け取りに成功すると、承認済みの表示に切り替わる（本体 #1188）", async () => {
  apiFetch.mockImplementation((path: string) => {
    if (path === "/v1/coach/me") return Promise.resolve({ application: null });
    if (path === "/v1/coach/invite") return Promise.resolve({ application: { ...application, status: "approved" } });
    return Promise.reject(new Error(`unexpected ${path}`));
  });
  await act(async () => root.render(<CoachApplyPage />));
  const input = container.querySelector<HTMLInputElement>('input[aria-label="招待コード"]')!;
  const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
  await act(async () => { setter.call(input, "ABCD2345"); input.dispatchEvent(new Event("input", { bubbles: true })); });
  await act(async () => container.querySelector<HTMLInputElement>('input[type="checkbox"]')!.click());
  await act(async () => input.form!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));
  expect(container.textContent).toContain("コーチ登録が完了しました");
  expect(inviteInput()).toBeNull();
  expect(container.querySelector("dl")).not.toBeNull();
});
