/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { HealthReviewList, type HealthReviewItem } from "./health-review";

const item: HealthReviewItem = {
  id: "11111111-1111-4111-8111-111111111111",
  source_kind: "coaching_message",
  source_id: "msg-1",
  author_id: "22222222-2222-4222-8222-222222222222",
  level: "red",
  red_count: 1,
  yellow_count: 0,
  masked_text: "body: [redacted]",
  status: "quarantined",
  refund_state: "none",
  uploaded_at: "2026-12-14T00:00:00Z",
  review_deadline_at: "2026-12-15T00:00:00Z",
  review_expired: false,
  auto_refund_due: false,
};

async function renderText(node: React.ReactNode): Promise<string> {
  const container = document.createElement("div");
  document.body.appendChild(container);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const root = createRoot(container);
  try {
    await act(async () => root.render(node));
    return container.textContent ?? "";
  } finally {
    await act(async () => root.unmount());
    container.remove();
    vi.unstubAllGlobals();
  }
}

it("shows masked text and decision buttons", async () => {
  const text = await renderText(<HealthReviewList items={[item]} onDecide={() => {}} />);
  expect(text).toContain("body: [redacted]");
  expect(text).toContain("マスキング後で共有");
  expect(text).toContain("停止・返金要求");
});

it("shows empty state", async () => {
  const text = await renderText(<HealthReviewList items={[]} />);
  expect(text).toContain("審査待ちはありません。");
});
