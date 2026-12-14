import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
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

describe("HealthReviewList", () => {
  it("shows masked text and decision buttons", () => {
    render(<HealthReviewList items={[item]} onDecide={() => {}} />);
    expect(screen.getByText(/body: \[redacted\]/)).toBeTruthy();
    expect(screen.getByText("マスキング後で共有")).toBeTruthy();
    expect(screen.getByText("停止・返金要求")).toBeTruthy();
  });

  it("shows empty state", () => {
    render(<HealthReviewList items={[]} />);
    expect(screen.getByText("審査待ちはありません。")).toBeTruthy();
  });
});
