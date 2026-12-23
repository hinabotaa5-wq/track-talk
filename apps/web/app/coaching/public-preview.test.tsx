import { renderToStaticMarkup } from "react-dom/server";
import { expect, it, vi } from "vitest";
import { apiFetch } from "@/lib/api";
import Page from "./page";
import EnglishPage from "../en/coaching/page";

vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: vi.fn() }));
vi.mock("@/lib/features", async (original) => ({ ...await original<typeof import("@/lib/features")>(), coachingEnabled: true }));

const coach = {
  id: "sample", name: "テストコーチ", name_en: "Test coach", on_duty: true,
  achievements: "大会優勝", achievements_en: "Event winner",
  prices: { standard: {
    JP: { available: true, amount_minor: 3600, currency: "JPY" },
    US: { available: true, amount_minor: 2499, currency: "USD" },
  } },
};

it("renders public profiles, availability and both currency variants without browser effects", async () => {
  vi.mocked(apiFetch).mockResolvedValue({ coaches: [coach, { ...coach, id: "other", on_duty: false, name: "休止中" }] });
  const ja = renderToStaticMarkup(await Page());
  expect(ja).toContain("テストコーチ");
  expect(ja).toContain("大会優勝");
  expect(ja).toContain("¥3,600（税込）");
  expect(ja).toContain("受付停止中");
  expect(ja).toContain("受付中");
  expect(ja).not.toContain("/coaching/new");
  const en = renderToStaticMarkup(await EnglishPage());
  expect(en).toContain("Test coach");
  expect(en).toContain("Event winner");
  expect(en).toContain("$24.99 + tax");
  expect(en).toContain("Paused");
  expect(en).toContain("What is TrackTalk?");
  expect(en).not.toContain("テストコーチ");
  expect(en).not.toContain("¥3,600");
});

it.each([{ standard_available: false }, { capacity_full: true }])("never advertises a blocked standard plan %j", async (flags) => {
  vi.mocked(apiFetch).mockResolvedValue({ coaches: [{ ...coach, ...flags }] });
  const html = renderToStaticMarkup(await EnglishPage());
  expect(html).not.toContain("· Accepting");
  expect(html).not.toContain("/coaching/new");
});

it("keeps the browser retry path if the public request fails", async () => {
  vi.mocked(apiFetch).mockRejectedValue(new Error("offline"));
  expect(renderToStaticMarkup(await Page())).toContain("page-loading-screen");
});
