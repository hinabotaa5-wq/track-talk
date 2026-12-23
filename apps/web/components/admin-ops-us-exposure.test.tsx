/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { USExposureStatusPanel, type USExposureStatus } from "./admin-ops";

const apiFetch = vi.hoisted(() => vi.fn());
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch }));

// 実行プロンプト A（2026-12-23）: 運用監視に米国露出カウンタの現在値・停止有無・停止理由・解除の条件を出す。

let container: HTMLDivElement;
let root: Root;

const base: USExposureStatus = {
  count: 3,
  limit_count: 10,
  warn_at: 8,
  warned_at: null,
  started_at: "2026-12-20T15:01:45Z",
  window_ends_at: "2026-12-27T15:01:45Z",
  halted: false,
  halt_reason: "",
  aggregation_error_since: null,
  cutoff_active: false,
  cutoff_trigger: "",
  cutoff_reason: "",
  us_purchase_enabled: true,
};

beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  apiFetch.mockReset();
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
});

afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
  vi.unstubAllGlobals();
});

async function render(response: Promise<unknown>) {
  apiFetch.mockReturnValue(response);
  await act(async () => root.render(<USExposureStatusPanel token="admin-token" />));
}

it("shows the current count and that nothing is stopped", async () => {
  await render(Promise.resolve(base));
  expect(apiFetch).toHaveBeenCalledWith("/v1/admin/us-exposure", { token: "admin-token" });
  const text = container.textContent ?? "";
  expect(text).toContain("件数: 3／上限 10件（8件で警告）");
  expect(text).toContain("露出カウンタによる停止はありません。");
  expect(container.querySelector("[data-halt-reason]")).toBeNull();
});

it("shows the 10-order stop with its release condition", async () => {
  await render(Promise.resolve({ ...base, count: 10, warned_at: "2026-12-22T00:00:00Z", halted: true, halt_reason: "limit_reached" }));
  const halt = container.querySelector("[data-halt-reason]");
  expect(halt?.getAttribute("data-halt-reason")).toBe("limit_reached");
  expect(halt?.textContent).toContain("停止理由: 10件到達");
  expect(halt?.textContent).toContain("解除の条件: 支払い画面が失効した未払い分は自動で解放され");
  expect(container.textContent).toContain("8件で警告・送信済み");
});

it("tells a counting failure apart from the 10-order limit", async () => {
  await render(Promise.resolve({
    ...base, halted: true, halt_reason: "aggregation_error", aggregation_error_since: "2026-12-23T12:00:00Z",
  }));
  const halt = container.querySelector("[data-halt-reason]");
  expect(halt?.getAttribute("data-halt-reason")).toBe("aggregation_error");
  expect(halt?.textContent).toContain("集計障害（10件到達ではありません）");
  expect(halt?.textContent).not.toContain("停止理由: 10件到達");
  expect(container.textContent).toContain("集計障害を観測しています");
});

it("shows the window end as not resuming automatically", async () => {
  await render(Promise.resolve({ ...base, halted: true, halt_reason: "window_ended" }));
  expect(container.textContent).toContain("停止理由: 露出期間（168時間）の終了");
  expect(container.textContent).toContain("自動では再開しません");
});

it("says the state cannot be read when the request fails", async () => {
  await render(Promise.reject(new Error("boom")));
  expect(container.querySelector('[role="alert"]')?.textContent).toContain("露出カウンタの状態を読めません");
});
