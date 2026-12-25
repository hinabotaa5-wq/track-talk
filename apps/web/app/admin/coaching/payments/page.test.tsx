/** @vitest-environment jsdom */
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import Page from "./page";

const mocks = vi.hoisted(() => ({ api: vi.fn(), confirm: vi.fn() }));
vi.mock("next/link", () => ({ default: ({ href, children }: { href: string; children: ReactNode }) => <a href={href}>{children}</a> }));
vi.mock("@/components/auth-provider", () => ({ useAuth: () => ({ token: "admin" }) }));
vi.mock("@/components/coaching-gate", () => ({ CoachingGate: ({ children }: { children: ReactNode }) => children }));
// チャージバック判定（本体 #1982）は chargebacks.test.tsx で見る。
vi.mock("./chargebacks", () => ({ AdminChargebackDeterminations: () => null }));
vi.mock("@/components/confirm-dialog", () => ({ useConfirm: () => mocks.confirm }));
vi.mock("@/lib/api", async original => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: (...args: unknown[]) => mocks.api(...args) }));
const data = {
 payments: [{ id: "payment-1", source: "review", amount_yen: 1500, status: "captured", created_at: "2026-10-31T00:00:00Z" }],
 refunds: [{ id: "refund-1", payment_id: "older-payment", source: "review", amount_yen: 1500, reason: "確認済み", admin_id: "admin-id", origin: "admin", status: "succeeded", created_at: "2026-10-31T00:00:00Z" }],
 adjustments: [{ id: "adj-1", coach_id: "coach-1", refund_id: "refund-1", amount_yen: 1050, applied_yen: 400, remaining_yen: 650 }],
};
let container: HTMLDivElement;
let root: Root;
beforeEach(() => {
 (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
 mocks.api.mockReset(); mocks.confirm.mockReset();
 container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); });

it("返金理由が必要で、確認後に支払い単位の全額返金を送信する", async () => {
 mocks.api.mockResolvedValue(data); mocks.confirm.mockResolvedValue(true);
 await act(async () => root.render(<Page />));
 const button = Array.from(container.querySelectorAll("button")).find(b => b.textContent === "全額返金する")!;
 expect(button.disabled).toBe(true);
 const input = container.querySelector('input[data-char-limit="1000"]')!;
 await act(async () => {
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, "提供内容を確認して返金");
  input.dispatchEvent(new Event("input", { bubbles: true }));
 });
 // 理由区分が未選択の間は返金できない（本体 #1594）
 expect(button.disabled).toBe(true);
 const radio = container.querySelector('input[type="radio"][value="other"]')! as HTMLInputElement;
 await act(async () => radio.click());
 expect(button.disabled).toBe(false);
 mocks.api.mockResolvedValueOnce({ message: "受け付けました" }).mockResolvedValueOnce(data);
 await act(async () => button.click());
 expect(mocks.confirm).toHaveBeenCalledWith(expect.objectContaining({ title: "全額返金しますか？", body: expect.stringContaining("それ以外") }));
 expect(mocks.api).toHaveBeenCalledWith("/v1/admin/coaching/payments/payment-1/refund", expect.objectContaining({ method: "POST", token: "admin", body: JSON.stringify({ source: "review", reason: "提供内容を確認して返金", reason_category: "other" }) }));
 expect(container.textContent).toContain("区分なし（従来扱い・報酬を差し引く）");
 expect(container.querySelector('[role="status"]')?.textContent).toContain("受け付けました");
 expect(container.textContent).toContain("未適用 650円");
 expect(container.textContent).toContain("発生元の返金：refund-1");
});

it("一部返金の支払いは「一部返金」と返金済みの累計を表示し、残額の返金を確認してから送る", async () => {
 const partial = { ...data, payments: [{ id: "payment-2", source: "consultation", amount_yen: 500, refunded_yen: 200, status: "partially_refunded", created_at: "2026-11-01T00:00:00Z" }] };
 mocks.api.mockResolvedValue(partial); mocks.confirm.mockResolvedValue(true);
 await act(async () => root.render(<Page />));
 expect(container.textContent).toContain("追加質問 · 500円 · 一部返金 · 返金済み 200円");
 const button = Array.from(container.querySelectorAll("button")).find(b => b.textContent === "残額を返金する")!;
 const input = container.querySelector('input[data-char-limit="1000"]')!;
 await act(async () => {
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, "残りも返金");
  input.dispatchEvent(new Event("input", { bubbles: true }));
 });
 const radio = container.querySelector('input[type="radio"][value="coach_or_undelivered"]')! as HTMLInputElement;
 await act(async () => radio.click());
 mocks.api.mockResolvedValueOnce({ message: "受け付けました" }).mockResolvedValueOnce(partial);
 await act(async () => button.click());
 expect(mocks.confirm).toHaveBeenCalledWith(expect.objectContaining({ title: "残額を返金しますか？", body: expect.stringContaining("残り300円") }));
 expect(mocks.api).toHaveBeenCalledWith("/v1/admin/coaching/payments/payment-2/refund", expect.objectContaining({ method: "POST", body: JSON.stringify({ source: "consultation", reason: "残りも返金", reason_category: "coach_or_undelivered" }) }));
});

it("権限エラーの場合は監査記録や返金ボタンを表示しない", async () => {
 mocks.api.mockRejectedValue(new Error("forbidden"));
 await act(async () => root.render(<Page />));
 expect(container.querySelector('[role="alert"]')).not.toBeNull();
 expect(container.querySelector('input[data-char-limit="1000"]')).toBeNull();
 expect(container.textContent).not.toContain("admin-id");
});

it("古いページと発生元返金の監査へ移動できる", async () => {
 mocks.api.mockResolvedValueOnce({ ...data, page: 1, has_more: true });
 await act(async () => root.render(<Page />));
 mocks.api.mockResolvedValueOnce({ ...data, page: 2, has_more: false });
 const next = Array.from(container.querySelectorAll("button")).find(b => b.textContent === "次のページ")!;
 await act(async () => next.click());
 expect(mocks.api).toHaveBeenCalledWith("/v1/admin/coaching/payments?page=2", expect.objectContaining({ token: "admin" }));
 expect(container.textContent).toContain("2ページ");
 mocks.api.mockResolvedValueOnce({ ...data, page: 1, has_more: false });
 const origin = Array.from(container.querySelectorAll("button")).find(b => b.textContent === "発生元の返金・監査を確認")!;
 await act(async () => origin.click());
 expect(mocks.api).toHaveBeenCalledWith("/v1/admin/coaching/payments?refund_id=refund-1", expect.objectContaining({ token: "admin" }));
 expect(container.textContent).toContain("実行者：admin-id");
});

it("未適用の相殺だけを絞り込む", async () => {
 mocks.api.mockResolvedValue(data);
 await act(async () => root.render(<Page />));
 await act(async () => container.querySelector<HTMLInputElement>('input[type="checkbox"]')!.click());
 await act(async () => container.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));
 expect(mocks.api).toHaveBeenCalledWith("/v1/admin/coaching/payments?unapplied=true", expect.objectContaining({ token: "admin" }));
});

it("未成年の購入に印を付け、未成年の購入の返金の件数と金額を今月と累計で出す", async () => {
 const counts = { review_count: 2, review_amount_yen: 3000, consultation_count: 1, consultation_amount_yen: 500, admin_count: 1, admin_amount_yen: 1500 };
 mocks.api.mockResolvedValue({ ...data, payments: [{ ...data.payments[0], minor: true }], minor_refunds: { month: counts, total: { ...counts, review_count: 5 } } });
 await act(async () => root.render(<Page />));
 expect(container.textContent).toContain("未成年の購入の返金");
 expect(container.textContent).toContain("今月：スタンダード 2件 3,000円 · 追加質問 1件 500円（うち管理画面から 1件 1,500円）");
 expect(container.textContent).toContain("累計：スタンダード 5件");
 expect(container.textContent).toContain("· 未成年の購入");
});

// 本体 #1278 T2: 見た目を表の共通デザインにそろえる。
it("見出しは text-2xl、絞り込みは Input、支払い・監査の行は glass カードで状態はピル", async () => {
 mocks.api.mockResolvedValue(data);
 await act(async () => root.render(<Page />));
 expect(container.querySelector("h1")!.className).toContain("text-2xl");
 const form = container.querySelector("form")!;
 expect(form.className).toContain("glass");
 const filterInputs = Array.from(form.querySelectorAll("input")).filter(i => i.type !== "checkbox");
 expect(filterInputs.length).toBe(2);
 for (const input of filterInputs) {
  expect(input.className).toContain("rounded-md");
  expect(input.className).toContain("px-3");
  expect(input.className).not.toContain("bg-transparent");
 }
 const reason = container.querySelector('input[data-char-limit="1000"]')!;
 expect(reason.className).toContain("rounded-md");
 const items = Array.from(container.querySelectorAll("li"));
 const paymentRow = items.find(li => li.textContent?.includes("payment-1"))!;
 const auditRow = items.find(li => li.textContent?.includes("支払い：older-payment"))!;
 const adjustmentRow = items.find(li => li.textContent?.includes("相殺額"))!;
 for (const row of [paymentRow, auditRow, adjustmentRow]) expect(row.className).toContain("glass");
 for (const row of [paymentRow, auditRow]) {
  const pill = Array.from(row.querySelectorAll("span")).find(s => s.className.includes("rounded-full"))!;
  expect(pill).toBeDefined();
  expect(pill.className).toContain("inline-flex");
  expect(pill.textContent).not.toBe("");
 }
});

it("依頼IDで保護者を照会し、未送信の場合だけ支払いIDで再送できる", async () => {
 const contact = { request_id: "req", payment_id: "pay", email: "guardian@example.org", sent: false };
 mocks.api.mockResolvedValueOnce(data).mockResolvedValueOnce(contact).mockResolvedValueOnce({ ...contact, sent: true });
 await act(async () => root.render(<Page />));
 expect(container.textContent).not.toContain(contact.email);
 const form = container.querySelector("details form")!;
 const input = form.querySelector("input")!;
 await act(async () => {
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, "req");
  input.dispatchEvent(new Event("input", { bubbles: true }));
 });
 await act(async () => { form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })); });
 expect(mocks.api).toHaveBeenCalledWith("/v1/admin/coaching/payments/req/guardian", { method: "GET", token: "admin" });
 expect(container.textContent).toContain(contact.email);
 const retry = [...container.querySelectorAll("button")].find(b => b.textContent?.includes("再送する"))!;
 await act(async () => retry.click());
 expect(mocks.api).toHaveBeenCalledWith("/v1/admin/coaching/payments/pay/guardian", { method: "POST", token: "admin" });
 expect(container.textContent).toContain("購入通知送信済み");
 expect(container.textContent).not.toContain("再送する");
});
