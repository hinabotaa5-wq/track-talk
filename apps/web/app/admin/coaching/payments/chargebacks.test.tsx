/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { AdminChargebackDeterminations } from "./chargebacks";

// 本体 #1982：運営のチャージバック判定（入力・異議への回答・取消）。
const mocks = vi.hoisted(() => ({ api: vi.fn(), confirm: vi.fn() }));
vi.mock("@/components/confirm-dialog", () => ({ useConfirm: () => mocks.confirm }));
vi.mock("@/lib/api", async original => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: (...args: unknown[]) => mocks.api(...args) }));

const lost = { dispute_id: "dp_lost", payment_intent_id: "pi_1", amount_minor: 1500, currency: "JPY", status: "lost", reason: "fraudulent", created_at: "2026-12-01T00:00:00Z" };
const objected = { dispute_id: "dp_obj", payment_intent_id: "pi_2", amount_minor: 700, currency: "JPY", status: "lost", reason: "fraudulent", created_at: "2026-12-01T00:00:00Z" };
const determination = { id: "det-1", dispute_id: "dp_obj", coach_id: "coach-1", responsible: true, reason: "未返却", dispute_yen: 700, offset_yen: 490, created_at: "2026-12-02T00:00:00Z", hold_until: "2026-12-09T00:00:00Z", objection: "返却しています", objected_at: "2026-12-03T00:00:00Z", resolved_at: null, resolution: null, reversed_at: null, reversal_reason: null, state: "objection" };
const data = { disputes: [lost, objected], determinations: [determination] };

let container: HTMLDivElement;
let root: Root;
beforeEach(() => {
 (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
 mocks.api.mockReset(); mocks.confirm.mockReset();
 container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); });

function type(input: Element, value: string) {
 Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, value);
 input.dispatchEvent(new Event("input", { bubbles: true }));
}
const button = (label: string) => Array.from(container.querySelectorAll("button")).find(b => b.textContent === label)!;

it("lost の異議にコーチ起因の判定を記録する", async () => {
 mocks.api.mockResolvedValue(data); mocks.confirm.mockResolvedValue(true);
 await act(async () => root.render(<AdminChargebackDeterminations token="admin" />));
 expect(container.textContent).toContain("異議の回答待ち（差引き停止）");
 expect(container.textContent).toContain("差引き額 490円");
 expect(button("判定を記録する").disabled).toBe(true);
 await act(async () => (container.querySelector('input[name="responsible-dp_lost"]') as HTMLInputElement).click());
 await act(async () => type(container.querySelectorAll('input[data-char-limit="1000"]')[0], "回答が届いていない"));
 expect(button("判定を記録する").disabled).toBe(false);
 mocks.api.mockResolvedValueOnce({ determination: {} }).mockResolvedValueOnce(data);
 await act(async () => button("判定を記録する").click());
 expect(mocks.api).toHaveBeenCalledWith("/v1/admin/coaching/fraud/disputes/dp_lost/determination", expect.objectContaining({ method: "POST", body: JSON.stringify({ responsible: true, reason: "回答が届いていない" }) }));
});

it("異議に維持で回答し、判定を取り消せる", async () => {
 mocks.api.mockResolvedValue(data); mocks.confirm.mockResolvedValue(true);
 await act(async () => root.render(<AdminChargebackDeterminations token="admin" />));
 const inputs = container.querySelectorAll('input[data-char-limit="1000"]');
 await act(async () => type(inputs[1], "提出記録を確認しました"));
 mocks.api.mockResolvedValueOnce({}).mockResolvedValueOnce(data);
 await act(async () => button("判定を維持して差引きを再開").click());
 expect(mocks.api).toHaveBeenCalledWith("/v1/admin/coaching/fraud/disputes/dp_obj/determination/resolve-objection", expect.objectContaining({ body: JSON.stringify({ reason: "提出記録を確認しました" }) }));
 await act(async () => type(container.querySelectorAll('input[data-char-limit="1000"]')[2], "誤判定"));
 mocks.api.mockResolvedValueOnce({}).mockResolvedValueOnce(data);
 await act(async () => button("判定を取り消す").click());
 expect(mocks.api).toHaveBeenCalledWith("/v1/admin/coaching/fraud/disputes/dp_obj/determination/reverse", expect.objectContaining({ body: JSON.stringify({ reason: "誤判定" }) }));
});

it("異議対応の証拠の記録を JSON で保存する（#2186）", async () => {
 mocks.api.mockResolvedValue(data);
 const created = vi.fn(() => "blob:evidence");
 const revoked = vi.fn();
 const clicked = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
 Object.assign(URL, { createObjectURL: created, revokeObjectURL: revoked });
 await act(async () => root.render(<AdminChargebackDeterminations token="admin" />));
 mocks.api.mockResolvedValueOnce({ dispute_id: "dp_lost", reviews: [], delivery_records: [] });
 await act(async () => button("証拠の記録を取り出す（返却・閲覧・支払い）").click());
 expect(mocks.api).toHaveBeenCalledWith("/v1/admin/coaching/fraud/disputes/dp_lost/evidence-pack", { token: "admin" });
 expect(created).toHaveBeenCalled();
 expect(clicked).toHaveBeenCalled();
 expect(revoked).toHaveBeenCalledWith("blob:evidence");
 expect(container.textContent).toContain("証拠の記録を保存しました");
 clicked.mockRestore();
});
