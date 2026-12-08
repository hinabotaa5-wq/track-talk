/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";
import type { PublicCoach } from "@/lib/types";
import { CoachList } from "./coach-list";
import { SupportPlanList } from "./support-plan-list";

const apiFetch = vi.fn();
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: (...args: unknown[]) => apiFetch(...args) }));
vi.mock("@/lib/features", async (original) => ({ ...await original<typeof import("@/lib/features")>(), supportPlanListEnabled: true }));

const coach: PublicCoach = {
  id: "coach-1", nickname: "テストコーチ", nickname_en: "Test Coach", photo_url: "", tier: "coach", events: ["100m"],
  best_record: "100m 10秒95", best_record_en: "100m 10.95", achievements: "成績1行目\n成績2行目", achievements_en: "Result one\nResult two",
  years: 10, sns_urls: [], hitokoto: "よろしく", hitokoto_en: "Happy to help", rating_count: 0, rating_average: 0, service_types: [], plans: [], on_duty: true, country_code: "JP",
};

let root: Root;
let container: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
  apiFetch.mockReset();
  installEnglish(en);
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); setActiveLocale("ja"); });

// 項目12: 一覧 en+訳あり→英語、en+訳なし→日本語、ja+訳あり→日本語。
it("一覧の名前とひとこと", async () => {
  setActiveLocale("en");
  apiFetch.mockResolvedValue({ coaches: [coach] });
  await act(async () => root.render(<CoachList />));
  expect(container.textContent).toContain("Test Coach");
  // 一覧カードにはひとことを出さない（本体 #932）。訳文も出ない。
  expect(container.textContent).not.toContain("Happy to help");
  await act(async () => root.unmount()); root = createRoot(container);
  apiFetch.mockResolvedValue({ coaches: [{ ...coach, nickname_en: null, hitokoto_en: null }] });
  await act(async () => root.render(<CoachList />));
  expect(container.textContent).toContain("テストコーチ");
  await act(async () => root.unmount()); root = createRoot(container);
  setActiveLocale("ja");
  apiFetch.mockResolvedValue({ coaches: [coach] });
  await act(async () => root.render(<CoachList />));
  expect(container.textContent).toContain("テストコーチ");
  expect(container.textContent).not.toContain("Test Coach");
});

// 項目14: サポート一覧の名前。
it("サポート一覧の翻訳済みの名前を表示する", async () => {
  setActiveLocale("en");
  const support = { id: "coach-1", nickname: "テストコーチ", nickname_en: "Test Coach", photo_url: "", events: ["100m"], kinds: ["competition_support"], competition_support: { events: ["100m"], description: "", price_min_yen: 5000, price_max_yen: 12000, reception: { status: "open", resume_on: null } } };
  apiFetch.mockResolvedValue({ coaches: [support] });
  await act(async () => root.render(<SupportPlanList />));
  expect(container.textContent).toContain("Test Coach");
  expect(container.querySelectorAll("li a")).toHaveLength(0);
});
