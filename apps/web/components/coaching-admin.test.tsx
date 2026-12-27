/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { CoachingContractsAdmin } from "./coaching-admin";

const apiFetch = vi.hoisted(() => vi.fn());
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch }));

it.each([1, 2])("offers manual reconciliation on paid refund_pending contracts (version %i)", async (version) => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const container = document.createElement("div");
  const root = createRoot(container);
  apiFetch.mockResolvedValueOnce({
    contracts: [{
      id: "contract", status: "refunded", payment_status: "paid", payment_required: true,
      fulfillment_state: "refund_pending", fulfillment_version: version,
      price_yen: 9000, created_at: "2026-12-20T00:00:00Z",
    }],
    blocked_accounts: [],
  });
  try {
    await act(async () => root.render(<CoachingContractsAdmin token="test" />));
    const button = Array.from(container.querySelectorAll("button")).find((el) => el.textContent === "全額を返金");
    expect(button?.disabled).toBe(false);
  } finally {
    await act(async () => root.unmount());
    vi.unstubAllGlobals();
  }
});
