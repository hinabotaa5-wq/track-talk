/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { CoachingContractsAdmin } from "./coaching-admin";

const apiFetch = vi.hoisted(() => vi.fn());
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch }));

it.each([[1, "refund_pending"], [2, "refund_pending"], [1, "refund_failed"], [2, "open"]])("返金操作 %i %s", async (version, state) => {
  const confirm = vi.fn(() => state !== "open");
  vi.stubGlobal("confirm", confirm);
  apiFetch.mockClear();
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const container = document.createElement("div");
  const root = createRoot(container);
  apiFetch.mockResolvedValueOnce({
    contracts: [{
      id: "contract", status: state === "open" ? "active" : "refunded", payment_status: "paid", payment_required: true,
      fulfillment_state: state, refund_amount_yen: 3500, fulfillment_version: version,
      price_yen: 9000, created_at: "2026-12-20T00:00:00Z",
    }],
    blocked_accounts: [],
  });
  try {
    await act(async () => root.render(<CoachingContractsAdmin token="test" />));
    const buttons = Array.from(container.querySelectorAll("button")).filter(b => b.textContent?.includes("返金"));
    if (state === "open") {
      expect(buttons.map(b => b.textContent)).toEqual(["全額を返金", "残りの日数分を返金"]);
      buttons.forEach(b => b.click());
      expect(confirm).toHaveBeenCalledWith(expect.stringContaining("全額返金しますか"));
      expect(confirm).toHaveBeenCalledWith(expect.stringContaining("残りの日数分"));
    } else {
      expect(buttons.map(b => b.textContent)).toEqual(["返金を照合・再試行"]);
      apiFetch.mockResolvedValueOnce({ contract: { status: "refunded", fulfillment_state: state, refund_amount_yen: 2000 }, payment: { status: "paid" } });
      await act(async () => buttons[0].click());
      expect(confirm).toHaveBeenCalledWith(expect.stringMatching(/3,500/));
      expect(confirm).not.toHaveBeenCalledWith(expect.stringContaining("全額返金しますか"));
      expect(JSON.parse(apiFetch.mock.calls[1][1].body)).toEqual({ kind: "full" });
      expect(container.textContent).toContain("2,000");
    }
  } finally {
    await act(async () => root.unmount());
    vi.unstubAllGlobals();
  }
});
