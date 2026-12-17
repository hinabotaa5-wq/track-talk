/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { OpsMonitoringView, type OpsMonitoring } from "./admin-ops";

const data: OpsMonitoring = {
  open_orders: 3,
  pending_refunds: 1,
  oldest_refund_wait_days: 15,
  support_awaiting_reply: 0,
  warnings: [
    {
      kind: "refund_execution_backlog",
      target: "order-1",
      age_days: 15,
      message: "approved refund has awaited execution for 15 days (threshold 14)",
    },
  ],
  sales_gate: {
    stopped: true,
    stopped_by: "admin-1",
    reason: "incident",
    stopped_at: "2026-12-14T00:00:00Z",
    can_start_new_sale: false,
    can_fulfill_existing: true,
    can_refund: true,
    resume_checklist: ["cause_resolved"],
  },
};

it("shows counts, warning and stopped gate with fulfillment continuing", async () => {
  const container = document.createElement("div");
  document.body.appendChild(container);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const root = createRoot(container);
  try {
    await act(async () => root.render(<OpsMonitoringView data={data} />));
    const text = container.textContent ?? "";
    expect(text).toContain("進行中注文 3件");
    expect(text).toContain("awaited execution");
    expect(text).toContain("停止中（理由: incident）");
    expect(text).toContain("履行 継続");
    // 本体 #1960: 停止で実際に止まる範囲と、発行済み画面の扱いを表示する。
    expect(text).toContain("日本・米国の新規申込と未払い支払い画面の開き直しが止まります");
    expect(text).toContain("発行済みの支払い画面は期限まで支払える場合があります");
  } finally {
    await act(async () => root.unmount());
    container.remove();
    vi.unstubAllGlobals();
  }
});
