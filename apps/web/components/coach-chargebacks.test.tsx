/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { CoachChargebackSection } from "./coach-chargebacks";

// 本体 #1982：コーチの報酬画面のチャージバック差引きの一覧と異議申立て。
const mocks = vi.hoisted(() => ({ api: vi.fn() }));
vi.mock("@/lib/api", async original => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: (...args: unknown[]) => mocks.api(...args) }));

const item = { id: "det-1", dispute_yen: 1500, offset_yen: 1050, reason: "回答が届いていない", created_at: "2026-12-02T00:00:00Z", hold_until: "2026-12-09T00:00:00Z", objection: null, objected_at: null, resolved_at: null, resolution: null, reversed_at: null, state: "hold" };

let container: HTMLDivElement;
let root: Root;
beforeEach(() => {
 (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
 mocks.api.mockReset();
 container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); });

it("判定の一覧を出し、異議を申し立てる", async () => {
 mocks.api.mockResolvedValueOnce({ determinations: [item] });
 await act(async () => root.render(<CoachChargebackSection token="coach" />));
 expect(container.textContent).toContain("引戻し額 1,500円 · 差引き額 1,050円");
 expect(container.textContent).toContain("猶予中（まだ差し引いていません）");
 expect(container.textContent).toContain("判断理由：回答が届いていない");
 const textarea = container.querySelector("textarea")!;
 await act(async () => {
  Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(textarea, "期限内に返却しています");
  textarea.dispatchEvent(new Event("input", { bubbles: true }));
 });
 mocks.api.mockResolvedValueOnce({ determination: { ...item, objection: "期限内に返却しています", state: "objection" } });
 await act(async () => Array.from(container.querySelectorAll("button")).find(b => b.textContent === "異議を申し立てる")!.click());
 expect(mocks.api).toHaveBeenCalledWith("/v1/coach/chargeback-determinations/det-1/objection", expect.objectContaining({ method: "POST", body: JSON.stringify({ objection: "期限内に返却しています" }) }));
 expect(container.textContent).toContain("あなたの異議：期限内に返却しています");
 expect(container.textContent).toContain("異議の回答待ち（差し引きを止めています）");
 expect(container.querySelector("textarea")).toBeNull();
});

it("判定が無ければ何も出さない", async () => {
 mocks.api.mockResolvedValueOnce({ determinations: [] });
 await act(async () => root.render(<CoachChargebackSection token="coach" />));
 expect(container.textContent).toBe("");
});
