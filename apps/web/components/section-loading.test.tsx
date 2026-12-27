/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { loadEnglish, setActiveLocale } from "@/lib/i18n";
import { CoachChargebackSection } from "./coach-chargebacks";
import { CoachRewardsSection } from "./coach-rewards";
import { GuardianPersonalSection, GuardianSupportConsultSection } from "./coaching-guardian";

const api = vi.hoisted(() => vi.fn());
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: api }));

let container: HTMLDivElement;
let root: Root;
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  api.mockReset();
  container = document.createElement("div");
  root = createRoot(container);
});
afterEach(async () => {
  await act(async () => root.unmount());
  setActiveLocale("ja");
  vi.unstubAllGlobals();
});

const cases = [
  { Section: CoachChargebackSection, field: "determinations", row: { id: "1", state: "active", reason: "fixture", created_at: "2026-12-01T00:00:00Z", dispute_yen: 100, offset_yen: 50 } },
  { Section: CoachRewardsSection, field: "rewards", row: { id: "1", order_id: "fixture", status: "accrued", base_currency: "USD", base_amount_minor: 100, net_amount_minor: 70, reward_amount_minor: 70, cancellation_minor: 0, offset_minor: 0, rate_bps: 7000 } },
  { Section: GuardianPersonalSection, field: "contracts", row: { id: "1", status: "applied", plan_title: "fixture" } },
  { Section: GuardianSupportConsultSection, field: "consults", row: { id: "1", status: "sent_to_guardian", coach_name: "fixture" } },
];

it.each(cases)("$field: 失敗後の再読み込みで内容が表示される", async ({ Section, field, row }) => {
  api.mockRejectedValueOnce(new Error()).mockResolvedValueOnce({ [field]: [row] });
  await act(async () => root.render(<Section token="test" />));
  expect(container.querySelector('[role="alert"]')?.textContent).toContain("読み込めませんでした");
  expect(container.textContent).not.toContain("まだありません");
  if (field === "contracts") expect(container.textContent).toContain("パーソナル指導");
  const button = container.querySelector("button")!;
  expect(button.textContent).toBe("再読み込み");
  await act(async () => button.click());
  expect(container.textContent).toContain("fixture");
  expect(container.querySelector('[role="alert"]')).toBeNull();
});

it.each(cases)("$field: 読み込み中と空を区別する", async ({ Section, field }) => {
  const pending = Promise.withResolvers<unknown>();
  api.mockReturnValueOnce(pending.promise);
  await act(async () => root.render(<Section token="test" />));
  if (field !== "rewards") expect(container.textContent).toBe("");
  else expect(container.textContent).toContain("読み込み中");
  await act(async () => pending.resolve({ [field]: [] }));
  expect(container.querySelector('[role="alert"]')).toBeNull();
  if (field === "rewards") expect(container.textContent).toContain("合意通貨の報酬明細はまだありません");
  else expect(container.textContent).toBe("");
});

it.each(cases)("$field: 英語のエラー表示", async ({ Section }) => {
  await loadEnglish();
  setActiveLocale("en");
  api.mockRejectedValueOnce(new Error());
  await act(async () => root.render(<Section token="test" />));
  expect(container.textContent).toContain("Couldn't load");
  expect(container.textContent).toContain("Reload");
  expect(container.textContent).not.toMatch(/[ぁ-んァ-ン一-龯]/);
});
