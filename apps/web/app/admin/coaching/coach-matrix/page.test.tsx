/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import CoachMatrixAdminPage from "./page";

vi.mock("@/components/auth-provider", () => ({ useAuth: () => ({ token: "test" }) }));
vi.mock("@/lib/api", () => ({
  apiFetch: async () => ({
    coaches: [true, false].map((ready) => ({
      coach_id: String(ready), has_record: true, sellable: true, reasons: [],
      payment_ready: ready,
      payment_reasons: ready ? [] : ["work_location_unconfirmed", "tax_status_unconfirmed", "withholding_setup_incomplete"],
      record: { Work: {}, Judgments: {}, FinalConsentAt: "" },
    })),
  }),
}));

it("支払い準備状態と未完了の理由を日本語で表示する", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const container = document.createElement("div");
  const root = createRoot(container);
  try {
    await act(async () => root.render(<CoachMatrixAdminPage />));
    const [ready, pending] = container.querySelectorAll("section");
    expect(ready.textContent).toContain("支払い準備完了");
    expect(ready.textContent).not.toContain("支払い未準備理由");
    expect(pending.textContent).toContain("支払い準備未完了");
    expect(pending.textContent).toContain("支払い未準備理由: 勤務地が未確認、税務身分が未確認、源泉徴収体制が未構築");
  } finally {
    await act(async () => root.unmount());
    vi.unstubAllGlobals();
  }
});
