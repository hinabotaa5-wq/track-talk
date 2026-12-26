/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { HealthReviewAdmin } from "./health-review";

const api = vi.hoisted(() => vi.fn());
const confirm = vi.hoisted(() => vi.fn());
vi.mock("@/lib/api", () => ({ apiFetch: api, ApiRequestError: class extends Error {} }));
vi.mock("@/components/confirm-dialog", () => ({ useConfirm: () => confirm }));

it("checks a request without rendering text and confirms irreversible masking", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const id = "11111111-1111-4111-8111-111111111111";
  const box = document.createElement("div");
  document.body.appendChild(box);
  const root = createRoot(box);
  const state = { request_id: id, status: "returned", plan: "premium", assigned: true, question: "fixture2330" };
  const held = { ...state, held: true, held_at: "2026-12-01T00:00:00Z", reason_code: "detection_leak" };
  const click = async (text: string) => {
    const button = Array.from(box.querySelectorAll("button")).find((b) => b.textContent === text)!;
    await act(async () => button.click());
  };
  try {
    api.mockResolvedValueOnce({ items: [], unchecked: 0 }).mockResolvedValueOnce(state).mockResolvedValueOnce(held)
      .mockResolvedValueOnce({ ...held, masked: true }).mockResolvedValueOnce({ ...state, masked: true });
    await act(async () => root.render(<HealthReviewAdmin token="admin" />));
    expect(box.textContent).not.toMatch(/停止・返金要求|自動返金対象|そのまま共有/);
    const input = box.querySelector("input")!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, id);
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await click("状態を取得");
    expect(box.textContent).toContain("premium");
    expect(box.textContent).not.toContain("fixture2330");
    await click("表示を停止");
    expect(box.textContent).toContain("detection_leak");
    confirm.mockResolvedValueOnce(false).mockResolvedValueOnce(true);
    await click("マスキングする");
    expect(confirm.mock.calls[0][0].body).toContain(id);
    expect(confirm.mock.calls[0][0].body).toContain("元に戻せません");
    expect(api).toHaveBeenCalledTimes(3);
    await click("マスキングする");
    expect(box.textContent).toContain("マスキング済み");
    await click("表示停止を解除");
    expect(box.textContent).toContain("表示停止なし");
    expect(api.mock.calls.slice(2).map(([, opts]) => JSON.parse(opts.body).action)).toEqual(["hold", "mask", "release"]);
    api.mockRejectedValueOnce(new Error());
    await click("状態を取得");
    expect(box.querySelector('[role="alert"]')).toBeTruthy();
  } finally {
    await act(async () => root.unmount());
    box.remove();
    vi.unstubAllGlobals();
  }
});
