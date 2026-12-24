/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { HealthDetectionsAdmin, healthDetectionFieldLabel } from "./health-detections";

const api = vi.hoisted(() => vi.fn());
vi.mock("@/lib/api", () => ({ apiFetch: api, ApiRequestError: class extends Error {} }));

const item = {
  id: "22222222-2222-4222-8222-222222222222",
  request_id: "11111111-1111-4111-8111-111111111111",
  kind: "answer",
  source: "standard_response",
  fields: ["drill", "fix_points.0"],
  level: "yellow",
  red_count: 0,
  yellow_count: 1,
  detected_at: "2026-12-24T00:00:00Z",
  checked: false,
  plan: "standard",
  request_status: "returned",
  held: false,
  masked: false,
};

it("lists detections without text, shows text on demand, hands the request to the hold panel and marks checked", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const box = document.createElement("div");
  document.body.appendChild(box);
  const root = createRoot(box);
  const onHold = vi.fn();
  const click = async (text: string) => {
    const button = Array.from(box.querySelectorAll("button")).find((b) => b.textContent === text)!;
    await act(async () => button.click());
  };
  try {
    api
      .mockResolvedValueOnce({ items: [item], unchecked: 1 })
      .mockResolvedValueOnce({ texts: [{ field: "drill", text: "fixture-detection-text", detected: true }] })
      .mockResolvedValueOnce({ ...item, checked: true })
      .mockResolvedValueOnce({ items: [], unchecked: 0 });
    await act(async () => root.render(<HealthDetectionsAdmin token="admin" onHold={onHold} />));
    expect(box.textContent).toContain("コーチの回答（スタンダード）");
    expect(box.textContent).toContain("ドリル、改善点1");
    expect(box.textContent).not.toContain("fixture-detection-text");
    await click("本文を表示");
    expect(api.mock.calls[1][0]).toBe(`/v1/admin/coaching/health-detections/${item.id}`);
    expect(box.querySelector('[data-testid="health-detection-texts"]')?.textContent).toContain("fixture-detection-text");
    await click("表示停止の欄へ");
    expect(onHold).toHaveBeenCalledWith(item.request_id);
    await click("確認済みにする");
    expect(api.mock.calls[2][0]).toBe(`/v1/admin/coaching/health-detections/${item.id}/check`);
    expect(api.mock.calls[2][1].method).toBe("POST");
    expect(box.textContent).toContain("未確認の検知はありません。");
    // 表示停止の API は一度も呼ばない（自動で止めない）。
    expect(api.mock.calls.some(([path]) => String(path).includes("health-hold"))).toBe(false);
  } finally {
    await act(async () => root.unmount());
    box.remove();
    vi.unstubAllGlobals();
  }
});

it("labels indexed fields", () => {
  expect(healthDetectionFieldLabel("sections.2")).toBe("動画・グループ2");
  expect(healthDetectionFieldLabel("offer_items.0")).toBe("追加項目1");
  expect(healthDetectionFieldLabel("unknown")).toBe("unknown");
});
