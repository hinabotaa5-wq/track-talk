/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { AnswerSimilarityList } from "./similarities";

// #2185：運営が回答の類似の記録を一覧で確認できる（本文は出さない）。
const mocks = vi.hoisted(() => ({ api: vi.fn() }));
vi.mock("@/lib/api", async original => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: (...args: unknown[]) => mocks.api(...args) }));

let container: HTMLDivElement;
let root: Root;
beforeEach(() => {
 (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
 mocks.api.mockReset();
 container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); });

it("記録を似ている度合いと依頼の ID つきで出す", async () => {
 mocks.api.mockResolvedValue({ threshold: 0.85, min_chars: 80, window: 50, similarities: [
  { request_id: "req-b", similar_request_id: "req-a", coach_id: "coach-1", coach_name: "山田", plan: "standard", score: 0.97, compared: 3, detected_at: "2026-12-22T00:00:00Z" },
 ] });
 await act(async () => root.render(<AnswerSimilarityList token="admin" />));
 expect(mocks.api).toHaveBeenCalledWith("/v1/admin/coaching/answer-similarities", { token: "admin" });
 expect(container.textContent).toContain("山田 · スタンダード · 似ている度合い 97%（3件と比較）");
 expect(container.textContent).toContain("回答した依頼：req-b");
 expect(container.textContent).toContain("よく似ていた依頼：req-a");
 expect(container.textContent).toContain("返却・報酬は止めていません");
});

it("記録が無いときはその旨を出す", async () => {
 mocks.api.mockResolvedValue({ threshold: 0.85, min_chars: 80, window: 50, similarities: [] });
 await act(async () => root.render(<AnswerSimilarityList token="admin" />));
 expect(container.textContent).toContain("記録はありません");
});
