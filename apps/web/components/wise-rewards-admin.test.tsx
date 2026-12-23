/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { WiseRewardsAdmin } from "./wise-rewards-admin";

const { apiFetch, confirm } = vi.hoisted(() => ({ apiFetch: vi.fn(), confirm: vi.fn() }));
vi.mock("@/lib/api", async original => ({ ...await original<typeof import("@/lib/api")>(), apiFetch }));
vi.mock("@/components/confirm-dialog", () => ({ useConfirm: () => confirm }));

it.each([null, "pending"])("records only confirmed USD rewards, batch %s", async remittance_id => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const el = document.createElement("div");
  document.body.appendChild(el);
  const root = createRoot(el);
  const row = { coach_id: "a", name: "A", completed_at: "2026-12-20T00:00:00Z", remittance_id };
  apiFetch.mockReset().mockResolvedValueOnce({ rewards: [
    { ...row, id: "1", amount_minor: 125 },
    { ...row, id: "2", amount_minor: 300 },
    { ...row, id: "3", amount_minor: 100, remittance_id: "other" },
    { ...row, id: "4", amount_minor: 250, coach_id: "b", name: "B" },
  ] });
  confirm.mockReset().mockResolvedValueOnce(false).mockResolvedValueOnce(true);
  try {
    await act(async () => root.render(<WiseRewardsAdmin token="test" />));
    await act(async () => el.querySelector("button")!.click());
    const boxes = el.querySelectorAll<HTMLInputElement>('input[type="checkbox"]');
    expect(el.textContent).toContain("USD 5.25");
    expect(el.textContent).toContain("2026-12-20");
    await act(async () => boxes[0].click());
    expect(boxes[1].checked).toBe(Boolean(remittance_id));
    expect(boxes[2].disabled).toBe(true);
    expect(boxes[3].disabled).toBe(true);
    if (!remittance_id) await act(async () => boxes[1].click());
    const button = el.querySelectorAll("button")[1];
    expect(button.disabled).toBe(true);
    const input = el.querySelector("input[required]")!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, " W-1 ");
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await act(async () => button.click());
    expect(confirm.mock.calls[0][0].body).toMatch(/A.*2件.*USD 4\.25.*W-1/);
    expect(apiFetch).toHaveBeenCalledTimes(1);
    await act(async () => button.click());
    expect(apiFetch).toHaveBeenCalledTimes(2);
    const [path, options] = apiFetch.mock.calls[1];
    expect(path).toBe("/v1/admin/coaching/remittances/wise");
    expect(options.method).toBe("POST");
    expect(JSON.parse(options.body)).toEqual({
      coach_id: "a", reward_ids: ["1", "2"], amount_minor: 425, external_reference: "W-1", remittance_id,
    });
    expect(el.querySelector("input")).toBeNull();
  } finally {
    await act(async () => root.unmount());
    el.remove();
    vi.unstubAllGlobals();
  }
});
