import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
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

describe("OpsMonitoringView", () => {
  it("shows counts, warning and stopped gate with fulfillment continuing", () => {
    render(<OpsMonitoringView data={data} />);
    expect(screen.getByText(/進行中注文 3件/)).toBeTruthy();
    expect(screen.getByText(/awaited execution/)).toBeTruthy();
    expect(screen.getByText(/停止中（理由: incident）/)).toBeTruthy();
    expect(screen.getByText(/履行 継続/)).toBeTruthy();
  });
});
