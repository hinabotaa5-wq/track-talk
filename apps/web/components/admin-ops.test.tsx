/** @vitest-environment jsdom */
import { ConfirmProvider } from "./confirm-dialog";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { AdminOps, OpsMonitoringView, type OpsMonitoring } from "./admin-ops";

const data: OpsMonitoring = {
  open_orders: 3,
  open_orders_breakdown: { us: 1, jpy_review: 1, contracts: 1 },
  pending_refunds_breakdown: [{ source: "review", label: "円建て添削", count: 1, oldest_days: 15 }],
  failed_refunds: 0, failed_refunds_breakdown: [], support_oldest_days: 2,
  pending_refunds: 1,
  oldest_refund_wait_days: 15,
  support_awaiting_reply: 2,
  warnings: [
    {
      source: "review", kind: "refund_execution_backlog",
      target: "order-1",
      age_days: 15,
      message: "円建て添削 order-1：15日間滞留",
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
    expect(text).toContain("円建て添削 order-1：15日間滞留");
    expect(text).toContain("米国 1注文／円建て添削 1件／契約 1件");
    expect(text).toContain("未返信サポート 2件（最長 2日）");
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

vi.mock("@/lib/api", async (original) => ({
  ...await original<typeof import("@/lib/api")>(),
  apiFetch: async (path: string) => path === "/v1/admin/ops/monitoring"
    ? { ...data, sales_gate: { ...data.sales_gate, resume_checklist: ["refunds_reviewed"] } }
    : null,
}));

it("日米の返金確認欄の近くに監視値と警告を表示する", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const container = document.createElement("div");
  const root = createRoot(container);
  try {
    await act(async () => root.render(<ConfirmProvider><AdminOps token="test" /></ConfirmProvider>));
    const section = container.querySelector("input[name=resume_refunds_reviewed]")?.closest("div");
    expect(section?.textContent).toContain("日本円・米ドルの返金待ちと滞留を確認した");
    expect(section?.textContent).toContain("未返信サポート 2件");
    expect(section?.textContent).toContain("円建て添削 order-1：15日間滞留");
  } finally {
    await act(async () => root.unmount());
    vi.unstubAllGlobals();
  }
});
