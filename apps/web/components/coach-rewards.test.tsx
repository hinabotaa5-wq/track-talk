/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { CoachRewardLines, type CoachRewardLine } from "./coach-rewards";

const line: CoachRewardLine = {
  id: "r1", coach_id: "c1", order_id: "ord-1", unit_id: "unit-1", unit_kind: "single",
  base_currency: "USD", base_amount_minor: 5000, rate_bps: 7000,
  reward_amount_minor: 3500, cancellation_minor: 0, offset_minor: 0,
  net_amount_minor: 3500, status: "accrued", route: "wise",
  closing_date: "2026-12-15", pay_earliest: "2026-12-25", pay_latest: "2027-01-09",
  carried_over: false, remittance_currency: "USD", remittance_amount_minor: 3500,
  remittance_date: null,
};

it("renders every statement item and the not-yet-remitted state", async () => {
  const container = document.createElement("div");
  document.body.appendChild(container);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const root = createRoot(container);
  try {
    await act(async () => root.render(<CoachRewardLines lines={[line]} />));
    const text = container.textContent ?? "";
    expect(text).toContain("ord-1");
    expect(text).toContain("unit-1");
    expect(text).toContain("$50");
    expect(text).toContain("70%");
    expect(text).toContain("$35");
    expect(text).toContain("2026-12-15");
    expect(text).toContain("送金は未実施です");
  } finally {
    await act(async () => root.unmount());
    container.remove();
    vi.unstubAllGlobals();
  }
});

it("renders the empty state", async () => {
  const container = document.createElement("div");
  document.body.appendChild(container);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const root = createRoot(container);
  try {
    await act(async () => root.render(<CoachRewardLines lines={[]} />));
    expect(container.textContent).toContain("まだありません");
  } finally {
    await act(async () => root.unmount());
    container.remove();
    vi.unstubAllGlobals();
  }
});
